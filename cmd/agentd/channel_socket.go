package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channel/slack"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/ticket"
)

// socketModeSweep is how often workers reconcile which Slack Socket Mode
// connections should be open. Short enough that switching a channel from HTTP
// to Socket Mode is live, long enough not to make the vault a metronome.
const socketModeSweep = 30 * time.Second

const socketReadLimit = 128 << 10

/*
socketSilence is how long a Socket Mode connection may say nothing before this
worker stops believing in it.

Slack keeps the connection alive with pings of its own, so silence this long is
not a quiet channel: it is a connection that is gone without having said so —
a laptop that slept, a VPN that flapped, a middlebox that dropped the flow. The
read that waits on it never returns, and because nothing fails, nothing
reconnects: events stop arriving and the worker looks healthy. Socket Mode does
not redeliver, so every event in that window is simply lost.

Long enough to survive a missed ping, short enough that a blackout is a minute
and not an afternoon.
*/
const socketSilence = 90 * time.Second

// socketSettled is how long a connection has to last before it counts as a
// connection rather than an attempt. After it, the backoff starts over: an
// hour of healthy work should not be followed by a minute of waiting because
// of failures that happened before it.
const socketSettled = 2 * time.Minute

type slackSocketConn interface {
	ReadMessage() (messageType int, p []byte, err error)
	WriteMessage(messageType int, data []byte) error
	WriteControl(messageType int, data []byte, deadline time.Time) error
	SetReadLimit(limit int64)
	SetReadDeadline(t time.Time) error
	SetPongHandler(h func(appData string) error)
	SetPingHandler(h func(appData string) error)
	Close() error
}

type slackSocketTarget struct {
	name     string
	key      string
	appToken string
	// scope is where the connection was stored when the session was opened.
	// Every event the session receives is judged by it, not by the row as it
	// stands when the event arrives (NT-019).
	scope domain.Scope
}

type slackSocketCandidate struct {
	name string
	key  string
}

type runningSlackSocket struct {
	key    string
	cancel context.CancelFunc
}

type slackSocketManager struct {
	settings *settings.Store
	inbox    *channel.Inbox
	seen     slack.SeenAccounts
	tickets  channel.TicketRouter
	log      *slog.Logger
	// decisions takes what somebody pressed as the console's decision, and
	// replies answers it where it was pressed. A manager without decisions
	// acknowledges a press and decides nothing.
	decisions slack.SocketDecisions
	replies   slack.Replies

	openURL func(context.Context, string) (string, error)
	dial    func(context.Context, string) (slackSocketConn, error)
	// backoff is the first wait after a failed connection. A field so a test
	// does not have to spend a second of wall clock proving it retries.
	backoff time.Duration

	running map[string]runningSlackSocket
}

func (p *workerParts) receiveSlackSockets(ctx context.Context) {
	manager := &slackSocketManager{
		settings: p.settings,
		inbox:    channel.NewInbox(p.configPool),
		// Notices which accounts have been seen. It cannot configure anything:
		// the type it holds has no method that does.
		seen: admin.NewChannelFacts(p.configPool, p.settings),
		tickets: channel.NewTicketRoutes(
			p.settings, ticket.NewPostgres(p.configPool)),
		decisions: socketDecisions(p.store, p.configPool, p.settings),
		replies:   slack.NewResponseReplier(nil),
		log:       slog.Default(),
		openURL: func(ctx context.Context, appToken string) (string, error) {
			return slack.OpenSocketURL(ctx, appToken, slack.SocketAPI,
				&http.Client{Timeout: 10 * time.Second})
		},
		dial: func(ctx context.Context, url string) (slackSocketConn, error) {
			conn, _, err := websocket.DefaultDialer.DialContext(ctx, url, nil)
			return conn, err
		},
		running: make(map[string]runningSlackSocket),
		backoff: time.Second,
	}
	manager.run(ctx)
}

func (m *slackSocketManager) run(ctx context.Context) {
	m.sync(ctx)

	ticker := time.NewTicker(socketModeSweep)
	defer ticker.Stop()
	defer m.stopAll()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.sync(ctx)
		}
	}
}

func (m *slackSocketManager) sync(ctx context.Context) {
	candidates, err := m.candidates(ctx)
	if err != nil {
		m.log.Error("slack socket configuration could not be read", "err", err)
		return
	}

	desired := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		desired[candidate.name] = struct{}{}
		if running, ok := m.running[candidate.name]; ok && running.key == candidate.key {
			continue
		}
		m.stop(candidate.name)
		target, ok := m.target(ctx, candidate)
		if !ok {
			continue
		}
		m.start(ctx, target)
	}
	for name := range m.running {
		if _, ok := desired[name]; !ok {
			m.stop(name)
		}
	}
}

func (m *slackSocketManager) candidates(ctx context.Context) ([]slackSocketCandidate, error) {
	stored, err := m.settings.List(ctx, channel.KindChannel)
	if err != nil {
		return nil, err
	}

	var out []slackSocketCandidate
	for _, set := range stored {
		if !set.Enabled {
			continue
		}
		var conn channel.Connection
		if err := json.Unmarshal(set.Value, &conn); err != nil {
			m.log.Warn("channel configuration is unreadable",
				"channel", set.Name, "err", err)
			continue
		}
		if conn.Kind != "slack" || !channel.DeliversOverSocket(conn.DeliveryMode) {
			continue
		}
		if !set.HasSecret {
			m.log.Warn("slack socket mode has no app-level token",
				"channel", set.Name)
			continue
		}
		out = append(out, slackSocketCandidate{
			name: set.Name,
			key:  set.UpdatedAt.UTC().Format(time.RFC3339Nano),
		})
	}
	return out, nil
}

func (m *slackSocketManager) target(
	ctx context.Context, candidate slackSocketCandidate,
) (slackSocketTarget, bool) {
	// Wherever the connection is stored, under its own scope; one of no known
	// scope is never opened (NT-019).
	held, err := m.settings.RevealNamedIf(ctx,
		channel.KindChannel, candidate.name, channel.RefuseUnknownConnectionScope)
	if err != nil {
		m.log.Error("slack socket token could not be read",
			"channel", candidate.name, "err", err)
		return slackSocketTarget{}, false
	}
	creds := channel.ReadCredentials(held.Secret)
	if strings.TrimSpace(creds.AppToken) == "" {
		m.log.Warn("slack socket mode has no app-level token",
			"channel", candidate.name)
		return slackSocketTarget{}, false
	}
	// Known: the read above refused any other.
	scope, _ := channel.ConnectionScope(held.ScopeKind, held.Scope)
	return slackSocketTarget{
		name: candidate.name, key: candidate.key, appToken: creds.AppToken, scope: scope,
	}, true
}

func (m *slackSocketManager) start(ctx context.Context, target slackSocketTarget) {
	child, cancel := context.WithCancel(ctx)
	m.running[target.name] = runningSlackSocket{key: target.key, cancel: cancel}
	go m.runOne(child, target)
}

func (m *slackSocketManager) stop(name string) {
	running, ok := m.running[name]
	if !ok {
		return
	}
	running.cancel()
	delete(m.running, name)
}

func (m *slackSocketManager) stopAll() {
	for name := range m.running {
		m.stop(name)
	}
}

func (m *slackSocketManager) runOne(ctx context.Context, target slackSocketTarget) {
	first := m.backoff
	if first <= 0 {
		first = time.Second
	}
	backoff := first
	for ctx.Err() == nil {
		started := time.Now()
		err := m.connectOnce(ctx, target)
		if ctx.Err() != nil {
			return
		}
		m.log.Warn("slack socket disconnected",
			"channel", target.name, "err", err, "held", time.Since(started).Round(time.Second))
		// A connection that worked is not evidence about the next failure.
		if time.Since(started) >= socketSettled {
			backoff = first
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > time.Minute {
			backoff = time.Minute
		}
	}
}

/*
keepAlive makes silence fail.

The deadline is what turns a connection nobody is feeding into a read error,
and Slack's own keepalive is what postpones it: a ping answered with a pong,
and every frame that arrives. Gorilla answers pings by itself only while the
default handler is in place, so replacing it means writing the pong here.
*/
func (m *slackSocketManager) keepAlive(conn slackSocketConn) {
	m.postpone(conn)
	conn.SetPongHandler(func(string) error {
		m.postpone(conn)
		return nil
	})
	conn.SetPingHandler(func(data string) error {
		m.postpone(conn)
		err := conn.WriteControl(websocket.PongMessage, []byte(data),
			time.Now().Add(10*time.Second))
		if errors.Is(err, websocket.ErrCloseSent) {
			return nil
		}
		return err
	})
}

func (m *slackSocketManager) postpone(conn slackSocketConn) {
	_ = conn.SetReadDeadline(time.Now().Add(socketSilence))
}

func (m *slackSocketManager) connectOnce(ctx context.Context, target slackSocketTarget) error {
	url, err := m.openURL(ctx, target.appToken)
	if err != nil {
		return err
	}
	conn, err := m.dial(ctx, url)
	if err != nil {
		return fmt.Errorf("slack: dial socket: %w", err)
	}
	defer func() { _ = conn.Close() }()
	conn.SetReadLimit(socketReadLimit)
	m.keepAlive(conn)
	// Said once per connection, because "connected" and "silently dead" look
	// the same in a log that only speaks when something breaks.
	m.log.Info("slack socket connected", "channel", target.name)

	closed := make(chan struct{})
	defer close(closed)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-closed:
		}
	}()

	receiver := m.receiverFor(target)
	for {
		_, body, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		m.postpone(conn)
		ack, err := receiver.Handle(ctx, body)
		if err != nil {
			return err
		}
		if ack == nil {
			continue
		}
		if err := conn.WriteMessage(websocket.TextMessage, ack); err != nil {
			return fmt.Errorf("slack: acknowledge socket envelope: %w", err)
		}
	}
}

// receiverFor is what one session hands every frame it reads: the scope it was
// opened with travels with each event, so none is judged by a row that changed
// since (NT-019).
func (m *slackSocketManager) receiverFor(target slackSocketTarget) slack.SocketReceiver {
	return slack.SocketReceiver{
		Channel: target.name, Scope: target.scope, Inbox: m.inbox,
		Rules: channel.NewConfigured(m.settings), Tickets: m.tickets, Seen: m.seen,
		Decisions: m.decisions, Replies: m.replies,
		Now: time.Now, Log: m.log,
	}
}

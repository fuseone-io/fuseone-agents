package main

import (
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channel/connect"
	"github.com/fuseone/agents/internal/settings"
)

const (
	// toolChangeSweep reads the whole catalogue, so it is slower than the
	// refusals' sweep. A minute is still well before somebody finds a stopped
	// agent.
	toolChangeSweep = time.Minute
	// toolChangePost bounds one message, and the lease outlasts it with room
	// to record the answer: a live worker never loses a message it is sending,
	// however many are in its pass.
	toolChangePost   = 30 * time.Second
	toolChangeRecord = 10 * time.Second
	toolChangeLease  = 2 * time.Minute
	// toolChangeRetry is how long a conversation that failed is left alone.
	// The usual cause is a bot removed from it, which a minute does not fix.
	toolChangeRetry = 10 * time.Minute
)

// toolChanges tells the people of a server's scope when the server redefined
// tools they had ruled on. The refusal itself is the catalogue's; this only
// says so before an agent does.
type toolChanges struct {
	curator *admin.Curator
	heard   *admin.ToolChangeNotices
	notice  *channel.Notice
	baseURL string
	owner   string
}

func watchToolChanges(
	ctx context.Context, store *settings.Store, pool *pgxpool.Pool, baseURL, owner string,
) {
	watch := toolChanges{
		curator: admin.NewCurator(pool), heard: admin.NewToolChangeNotices(pool),
		notice:  channel.NewNotice(channel.NewConfigured(store), channel.NewRouter(connect.New(store))),
		baseURL: baseURL, owner: owner,
	}
	sweep(ctx, toolChangeSweep, "changed tools announced", func() (int, error) {
		return watch.pass(ctx)
	})
}

// pass tells every conversation what it has not heard, and answers how many
// messages left. One that fails does not keep the others from hearing.
func (w toolChanges) pass(ctx context.Context) (int, error) {
	listed, err := w.curator.Tools(ctx)
	if err != nil {
		return 0, err
	}
	sent := 0
	failures := []error{}
	for _, server := range admin.ChangedTools(listed) {
		rooms, err := w.notice.Rooms(ctx, server.Scope, w.message(server))
		if err != nil {
			failures = append(failures, err)
			continue
		}
		for _, room := range rooms {
			told, err := w.tell(ctx, room, server)
			if told {
				sent++
			}
			if err != nil {
				failures = append(failures, err)
			}
		}
	}
	return sent, errors.Join(failures...)
}

/*
tell sends one conversation what it has not heard of one server's changes.

Recorded after the message leaves, and even while the worker is stopping. What
this cannot rule out is a message Slack took and never confirmed, or a worker
killed between the two: that one is sent again, because a notice repeated costs
less than a stopped agent nobody heard about.
*/
func (w toolChanges) tell(ctx context.Context, place channel.Conversation, server admin.ServerChange) (bool, error) {
	room := admin.Room{Channel: place.Channel, ID: place.ID}
	owed, err := w.heard.Reserve(ctx, room, server.Tools, w.owner, toolChangeLease)
	if err != nil || len(owed) == 0 {
		return false, err
	}
	server.Tools = owed

	posting, cancel := context.WithTimeout(ctx, toolChangePost)
	refused := w.notice.Say(posting, place, w.message(server))
	cancel()

	recording, cancel := context.WithTimeout(context.WithoutCancel(ctx), toolChangeRecord)
	defer cancel()
	if refused != nil {
		return false, errors.Join(refused, w.heard.Retry(recording, room, owed, w.owner, toolChangeRetry))
	}
	return true, w.heard.Sent(recording, room, owed)
}

func (w toolChanges) message(server admin.ServerChange) channel.Message {
	m := channel.Message{Event: channel.EventToolsChanged, Scope: server.Scope, Server: server.Server}
	for _, one := range server.Tools {
		m.Tools = append(m.Tools, string(one.Tool))
	}
	if w.baseURL != "" {
		m.Link = w.baseURL + "/integrations/mcp/" + url.PathEscape(server.Server)
	}
	return m
}

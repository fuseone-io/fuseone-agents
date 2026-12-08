package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/fuseone/agents/internal/channel"
)

/*
A button pressed on a connection that receives over Socket Mode.

With Socket Mode switched on, Slack calls no Request URL at all: the press
arrives down the WebSocket as an "interactive" envelope. What authenticates it
is the session itself — opened with the connection's app-level token — which is
the job the signing secret does on the HTTP door.

This file reads the press and hands it on, and nothing else. Who pressed, what
they may decide and whether the run still waits are the decision's questions,
answered by the same path the console and the HTTP door use: a second approval
path with weaker checks would give the record two grades of approval.
*/

// SocketDecisions takes a press as the decision the console would take,
// declared here by the consumer. via is the connection and the scope the
// session was opened with, which is what the press is judged by (NT-019).
type SocketDecisions interface {
	DecideClick(ctx context.Context, via channel.Via, press Interaction) Answer
}

// Replies says what became of a press, where it was pressed.
type Replies interface {
	Reply(ctx context.Context, responseURL string, answer Answer) error
}

func (r SocketReceiver) handlePress(
	ctx context.Context, envelope SocketEnvelope, log *slog.Logger,
) ([]byte, error) {
	if envelope.EnvelopeID == "" {
		return nil, fmt.Errorf("slack: socket press without an envelope id")
	}
	// Every outcome below is acknowledged. A press is either decided — and
	// sealed, so a retry could only be told "already decided" — or it never
	// will be, because the same payload sent again stays what it is.
	ack := func() ([]byte, error) { return AckSocketEnvelope(envelope.EnvelopeID) }

	press, err := ReadInteractionPayload(envelope.Payload)
	if err != nil {
		log.Warn("a socket press was unreadable", "channel", r.Channel, "err", err)
		return ack()
	}
	r.markSeen(ctx, press.User, "", log)
	if r.Decisions == nil {
		log.Warn("a socket press arrived with nothing to decide it",
			"channel", r.Channel, "run", press.RunID)
		return ack()
	}

	answer := r.Decisions.DecideClick(ctx, channel.Via{Name: r.Channel, Scope: r.Scope}, press)
	log.Info("a decision was pressed over slack socket",
		"channel", r.Channel, "run", press.RunID, "step", press.AtSeq)
	if r.Replies == nil || press.ResponseURL == "" {
		return ack()
	}
	if err := r.Replies.Reply(ctx, press.ResponseURL, answer); err != nil {
		log.Warn("the answer to a socket press could not be posted",
			"channel", r.Channel, "run", press.RunID, "err", err)
	}
	return ack()
}

// responseHost is the one host a press's response_url may name. The URL
// arrives inside a payload, and nothing else is what Slack means by it.
const responseHost = "hooks.slack.com"

// ResponseReplier posts the answer to the response_url Slack put in a press.
type ResponseReplier struct {
	client *http.Client
}

// NewResponseReplier answers through client, or a bounded default when nil.
func NewResponseReplier(client *http.Client) ResponseReplier {
	if client == nil {
		// Short, because the press is acknowledged only after the answer and
		// Slack expects the acknowledgement within three seconds.
		client = &http.Client{Timeout: 2 * time.Second}
	}
	return ResponseReplier{client: client}
}

// Reply replaces the pressed message with the answer, which is how its buttons
// stop being pressable — the same body the HTTP door returns.
func (r ResponseReplier) Reply(ctx context.Context, responseURL string, answer Answer) error {
	target, err := url.Parse(responseURL)
	if err != nil || target.Scheme != "https" || target.Host != responseHost {
		return fmt.Errorf("slack: a response_url outside %s is not answered", responseHost)
	}
	body, err := json.Marshal(map[string]any{"replace_original": true, "text": answer})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("slack: build answer: %w", err)
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")

	resp, err := r.client.Do(req)
	if err != nil {
		return fmt.Errorf("slack: post answer: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("slack: answer refused with status %d", resp.StatusCode)
	}
	return nil
}

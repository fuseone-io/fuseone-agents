package e2e_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi"
)

/*
A decline is told in words that carry nothing from where the agent went (NT-026).

The agent moves to Finance between the judging and the opening, with or without a stop in
Finance, on a mention and on a watched message. CX is refused and its key closed, and the
reply names neither Finance nor the reason Finance was stopped: the trigger's error is for
the operator, not for another area's conversation.
*/
func TestAsk_aDeclineAfterTheAgentMoved_describesNothingOfTheOtherArea(t *testing.T) {
	for _, name := range []string{"mention", "mention_stopped", "watch", "watch_stopped"} {
		t.Run(name, func(t *testing.T) {
			c := aConversation(t)
			ctx := t.Context()
			const otherReason = "incident-only-in-destination"
			if strings.HasSuffix(name, "_stopped") {
				switches := admin.NewStops(c.pool)
				stop := domain.Stop{Level: domain.StopScope, Scope: domain.Scope{Company: "acme", Area: "finance"}, By: "usr_finance", Reason: otherReason}
				if err := switches.Stop(ctx, stop); err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := switches.Start(ctx, stop); err != nil {
						t.Error(err)
					}
				}()
			}
			moved := false
			c.consumer.WithClock(func() time.Time {
				if !moved {
					moveHelperToFinance(t, c)
					moved = true
				}
				return time.Now()
			})
			if strings.HasPrefix(name, "watch") {
				watchedAlertFor(t, c, "EvMove")
			} else if resp := c.mention(t, "EvMove", "<@U0BOT> helper look at the queue"); resp.StatusCode != http.StatusOK {
				t.Fatal(resp.Status)
			}
			if n, err := c.consumer.Sweep(ctx, time.Minute, 10); err != nil || n != 0 || !moved {
				t.Fatalf("sweep n=%d err=%v moved=%t", n, err, moved)
			}
			status, _, detail := c.opened(t, "EvMove")
			var reason string
			var closed int
			if err := c.pool.QueryRow(ctx, "select reason from channel_inbox where event_id='EvMove'").Scan(&reason); err != nil {
				t.Fatal(err)
			}
			if err := c.pool.QueryRow(ctx, "select count(*) from idem_outcomes where outcome='closed'").Scan(&closed); err != nil {
				t.Fatal(err)
			}
			if status != "refused" || reason != "wont_start" || c.runs(t) != 0 || closed != 1 {
				t.Fatalf("status=%s reason=%s runs=%d closed=%d", status, reason, c.runs(t), closed)
			}
			if n, err := c.consumer.Answer(ctx, time.Minute, 10); err != nil || n != 1 || len(c.said.texts) != 1 {
				t.Fatalf("answer n=%d err=%v texts=%v", n, err, c.said.texts)
			}
			text := c.said.texts[0]
			for _, unsafe := range []string{"finance", otherReason} {
				if strings.Contains(text, unsafe) || strings.Contains(detail, unsafe) {
					t.Errorf("refusal disclosed %q to CX", unsafe)
				}
			}
		})
	}
}

func watchedAlertFor(t *testing.T, c *conversing, id string) {
	t.Helper()
	if err := c.channels.PutConversation(t.Context(), "acme", admin.Conversation{
		ID: "C07", Label: "#cx", Enabled: true, Scope: domain.Scope{Company: "acme", Area: "cx"},
		Mode: channel.ConversationWatch, Agent: "helper", RunAs: "usr_opsbot", Sources: []string{"B-alerts"},
	}, "usr_admin"); err != nil {
		t.Fatal(err)
	}
	hooks := httpapi.NewChannelHooks(nil, admin.NewChannelDoor(c.pool, c.store), nil, time.Now, slog.Default()).
		WithArrivals(channel.NewInbox(c.pool)).
		WithWatchRules(channel.NewConfigured(c.store))
	mux := http.NewServeMux()
	hooks.MountEvents(mux)
	c.door = httptest.NewServer(mux)
	t.Cleanup(c.door.Close)
	resp := c.event(t, id, map[string]any{"type": "message", "subtype": "bot_message", "channel": "C07", "bot_id": "B-alerts", "text": "review the alert", "ts": "1786.50"})
	if resp.StatusCode != http.StatusOK {
		t.Fatal(resp.Status)
	}
}

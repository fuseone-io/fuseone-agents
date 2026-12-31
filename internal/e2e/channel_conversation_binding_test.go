package e2e_test

import (
	"context"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
)

/*
A person linked inside one conversation asks there and nowhere else.

The whole path: the Slack event, the inbox, the consumer reading who the
account speaks for in the conversation it wrote in, and the run. The account is
linked only in #cx; the same mention in #ops, a conversation of the same
connection and the same scope, is refused as from an account nobody linked.
*/

func linkedOnlyInCX(t *testing.T) *conversing {
	t.Helper()
	c := aConversation(t)
	ctx := context.Background()
	if err := c.channels.UnbindIdentity(ctx, "acme", "U505", "usr_ana"); err != nil {
		t.Fatalf("unbind on the connection: %v", err)
	}
	if err := c.channels.PutConversation(ctx, "acme", admin.Conversation{
		ID: "C08", Label: "#ops", Enabled: true,
		Scope: domain.Scope{Company: "acme", Area: "cx"},
	}, "usr_ana"); err != nil {
		t.Fatalf("map a second conversation: %v", err)
	}
	if err := c.channels.BindInConversation(ctx, admin.ConversationIdentity{
		Channel: "acme", Conversation: "C07", Account: "U505", Principal: "usr_ana",
	}, "usr_ana", nil); err != nil {
		t.Fatalf("link in #cx: %v", err)
	}
	return c
}

func (c *conversing) askIn(t *testing.T, conversation, event string) string {
	t.Helper()
	c.event(t, event, map[string]any{
		"type": "app_mention", "channel": conversation, "user": "U505",
		"text": "<@U0BOT> helper look at the queue", "ts": "1786.1",
	})
	if _, err := c.consumer.Sweep(context.Background(), time.Minute, 10); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	var status, reason string
	if err := c.pool.QueryRow(context.Background(),
		`select status, reason from channel_inbox where event_id = $1`, event).Scan(&status, &reason); err != nil {
		t.Fatalf("read the inbox: %v", err)
	}
	return status + "/" + reason
}

func TestAsk_anAccountLinkedInOneConversation_startsTheAgentThere(t *testing.T) {
	c := linkedOnlyInCX(t)

	if got := c.askIn(t, "C07", "EvHere"); got != "opened/" {
		t.Fatalf("settled %s, want opened", got)
	}
}

func TestAsk_anAccountLinkedInOneConversation_isRefusedInAnother(t *testing.T) {
	c := linkedOnlyInCX(t)

	if got := c.askIn(t, "C08", "EvThere"); got != "refused/unbound" {
		t.Fatalf("settled %s, want refused/unbound", got)
	}
	if n := c.runs(t); n != 0 {
		t.Fatalf("%d runs started, want none", n)
	}
}

// Linked in a conversation and then removed from it, the account speaks for
// nobody there either.
func TestAsk_anAccountUnlinkedFromTheConversation_isRefused(t *testing.T) {
	c := linkedOnlyInCX(t)
	if err := c.channels.UnbindInConversation(context.Background(),
		"acme", "C07", "U505", "usr_ana", nil); err != nil {
		t.Fatalf("unlink: %v", err)
	}

	if got := c.askIn(t, "C07", "EvGone"); got != "refused/unbound" {
		t.Fatalf("settled %s, want refused/unbound", got)
	}
}

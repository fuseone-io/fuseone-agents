package connect

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

// The run's answer in a thread carries the list of the conversation it is said
// in, and of no other.
func TestReplyOutcome_carriesTheMentionsItsConversationAllows(t *testing.T) {
	store, _ := stored(t)
	configure(t, store, "acme")
	csirt := []channel.AllowedMention{{ID: "S0123ABCDEF", Label: "csirt"}}
	value, err := json.Marshal(map[string]any{
		"channel": "acme", "keyVersion": channel.KeyVersionConnection, "mode": "mentions", "allowedMentions": csirt,
	})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if err := store.Put(context.Background(), settings.Setting{
		ScopeKind: settings.ScopeArea, Scope: domain.Scope{Company: "acme", Area: "ops"},
		Kind: channel.KindConversation, Name: channel.ConversationKey("acme", "C07"),
		Value: value, Enabled: true, UpdatedBy: "test",
	}); err != nil {
		t.Fatalf("configure the conversation: %v", err)
	}

	for conversation, want := range map[string][]channel.AllowedMention{"C07": csirt, "C08": nil} {
		drivers, reached := spies(store)
		if err := drivers.ReplyOutcome(context.Background(), "acme", conversation, "1786.1", "done"); err != nil {
			t.Fatalf("ReplyOutcome: %v", err)
		}
		said := reached["xoxb-acme"]
		if said.conversation != conversation || said.thread != "1786.1" || !slices.Equal(said.mentions, want) {
			t.Errorf("said in %s/%s allowing %+v, want %+v", said.conversation, said.thread, said.mentions, want)
		}
	}
}

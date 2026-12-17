package channel_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
)

var opsArea = domain.Scope{Company: "acme", Area: "ops"}

// putMentioning configures a conversation that may call the CSIRT group.
func putMentioning(t *testing.T, channels *admin.Channels, conv admin.Conversation) {
	t.Helper()
	conv.Enabled, conv.Scope = true, opsArea
	conv.AllowedMentions = []channel.AllowedMention{{ID: " S0123ABCDEF ", Label: " csirt "}}
	if err := channels.PutConversation(t.Context(), "acme-slack", conv, "usr_ana"); err != nil {
		t.Fatalf("PutConversation: %v", err)
	}
}

var csirt = []channel.AllowedMention{{ID: "S0123ABCDEF", Label: "csirt"}}

// An announcement is posted with the list its conversation was given.
func TestFor_theAllowedMentions_reachTheAnnouncement(t *testing.T) {
	store, channels := configuredChannels(t)
	putMentioning(t, channels, admin.Conversation{ID: "C40-announced", Mode: "announce", Wants: []string{"finished"}})

	places, err := store.For(t.Context(), opsArea)
	if err != nil {
		t.Fatalf("For: %v", err)
	}
	for _, place := range places {
		if place.ID == "C40-announced" {
			if !slices.Equal(place.AllowedMentions, csirt) {
				t.Errorf("allowed = %+v, want %+v", place.AllowedMentions, csirt)
			}
			return
		}
	}
	t.Fatalf("places = %+v, want the conversation", places)
}

// An answer said in the thread that asked takes another path, and the same list.
func TestAllowedMentionsIn_aConversationThatAsks_answersItsList(t *testing.T) {
	store, channels := configuredChannels(t)
	putMentioning(t, channels, admin.Conversation{ID: "C41-asked", Mode: "mentions"})

	for _, one := range []struct {
		connection, id string
		want           []channel.AllowedMention
	}{
		{"acme-slack", "C41-asked", csirt},
		{"other-slack", "C41-asked", nil},
		{"acme-slack", "C41-unknown", nil},
	} {
		got, err := store.AllowedMentionsIn(t.Context(), one.connection, one.id)
		if err != nil || !slices.Equal(got, one.want) {
			t.Errorf("%s/%s = %+v, %v; want %+v", one.connection, one.id, got, err, one.want)
		}
	}
}

// Nothing an agent says reaches these conversations, so a list stored here
// would wait for an unrelated edit to take effect.
func TestPutConversation_allowedMentionsWhereNoAnswerArrives_areDropped(t *testing.T) {
	store, channels := configuredChannels(t)
	putMentioning(t, channels, admin.Conversation{ID: "C42-parked", Mode: "announce", Wants: []string{"parked"}})

	places, err := store.For(t.Context(), opsArea)
	if err != nil {
		t.Fatalf("For: %v", err)
	}
	for _, place := range places {
		if place.ID == "C42-parked" && len(place.AllowedMentions) > 0 {
			t.Errorf("allowed = %+v, want none", place.AllowedMentions)
		}
	}
}

func TestPutConversation_anAllowedMentionThatNamesNobody_isRefused(t *testing.T) {
	_, channels := configuredChannels(t)
	many := make([]channel.AllowedMention, channel.MaxAllowedMentions+1)
	for i := range many {
		many[i].ID = "U0000000" + string(rune('A'+i))
	}
	for name, given := range map[string][]channel.AllowedMention{
		"a broadcast":      {{ID: "here"}},
		"a name":           {{ID: "@csirt"}},
		"a channel":        {{ID: "C0AUQGQ5CUT"}},
		"markup":           {{ID: "S0123ABCDEF>"}},
		"nothing":          {{ID: " "}},
		"the same twice":   {{ID: "S0123ABCDEF"}, {ID: "S0123ABCDEF", Label: "again"}},
		"more than fit":    many,
		"a label too long": {{ID: "S0123ABCDEF", Label: string(make([]rune, 81))}},
	} {
		err := channels.PutConversation(t.Context(), "acme-slack", admin.Conversation{
			ID: "C43-refused", Mode: "mentions", Enabled: true, Scope: opsArea, AllowedMentions: given,
		}, "usr_ana")
		if !errors.Is(err, channel.ErrAllowedMention) || !admin.Invalid(err) {
			t.Errorf("%s = %v, want a refusal somebody can act on", name, err)
		}
	}
}

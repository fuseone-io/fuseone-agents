package channel_test

import (
	"slices"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/channel"
)

// A room opts in to agent notices by name (NT-022). It is a choice like the
// others, and never one of the defaults.
func TestKnownEvent_notice_isAChoiceAndNeverADefault(t *testing.T) {
	t.Parallel()
	if !channel.KnownEvent(channel.EventNotice) {
		t.Fatal("notice is not an event a room can choose")
	}
	if channel.Wants(nil, channel.EventNotice) {
		t.Fatal("a room with the default events receives agent notices")
	}
}

// A room that chose only notices hears about no run: no parked card, no
// failure, no finish, no drift, and nothing that rides with failures.
func TestWants_onlyNotices_hearsAboutNoRun(t *testing.T) {
	t.Parallel()
	only := []channel.Event{channel.EventNotice}
	for _, e := range []channel.Event{
		channel.EventParked, channel.EventFailed, channel.EventFinished, channel.EventDrifted,
		channel.EventGateRefusal, channel.EventToolsChanged,
	} {
		if channel.Wants(only, e) {
			t.Errorf("a notices-only room wants %s", e)
		}
	}
	if !channel.Wants(only, channel.EventNotice) {
		t.Fatal("a notices-only room does not want notices")
	}
}

// A notice is something an agent says, so a room that receives notices keeps
// the people it may call, even when it receives nothing else.
func TestPutConversation_onlyNotices_keepsItsMentionList(t *testing.T) {
	store, channels := configuredChannels(t)
	putMentioning(t, channels, admin.Conversation{ID: "C43-notices", Mode: "announce", Wants: []string{"notice"}})

	places, err := store.For(t.Context(), opsArea)
	if err != nil {
		t.Fatalf("For: %v", err)
	}
	for _, place := range places {
		if place.ID == "C43-notices" {
			if !slices.Equal(place.AllowedMentions, csirt) || !slices.Equal(place.Wants, []channel.Event{channel.EventNotice}) {
				t.Errorf("stored allowed %+v wants %v, want %+v and [notice]", place.AllowedMentions, place.Wants, csirt)
			}
			return
		}
	}
	t.Fatalf("places = %+v, want the conversation", places)
}

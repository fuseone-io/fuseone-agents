package channel_test

import (
	"testing"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/settings"
)

func attachmentsConversation(t *testing.T, store *settings.Store, id, mode string, attachments bool) {
	t.Helper()
	value := `{"channel":"cx-slack","keyVersion":2,"mode":"` + mode +
		`","agent":"triagem","runAs":"usr_opsbot","sources":["B-alerts"]`
	if attachments {
		value += `,"attachments":true`
	}
	if err := store.Put(t.Context(), settings.Setting{
		ScopeKind: settings.ScopeArea, Scope: areaCX,
		Kind: channel.KindConversation, Name: channel.ConversationKey("cx-slack", id),
		Value: []byte(value + "}"), Enabled: true, UpdatedBy: "restore",
	}); err != nil {
		t.Fatalf("write the conversation %s: %v", id, err)
	}
}

// A conversation reads attachments only when it chose to, and only where an
// ask can start: a mention or a watched message.
func TestIncludeAttachments_onlyWhereTheConversationChoseIt(t *testing.T) {
	store, _, settingsStore := configuredChannelsWithStore(t)
	connectionAt(t, settingsStore, "cx-slack", settings.ScopeArea, areaCX)
	attachmentsConversation(t, settingsStore, "C1", "mentions", true)
	attachmentsConversation(t, settingsStore, "C2", "watch", true)
	attachmentsConversation(t, settingsStore, "C3", "mentions", false)
	attachmentsConversation(t, settingsStore, "C4", "announce", true)

	for id, want := range map[string]bool{"C1": true, "C2": true, "C3": false, "C4": false} {
		got, err := store.IncludeAttachments(t.Context(), cxVia, id)
		if err != nil || got != want {
			t.Errorf("%s: IncludeAttachments = %v, %v; want %v", id, got, err, want)
		}
	}
}

// The watch rule carries the choice to the door, which admits a watched file
// share only where it is on.
func TestWatchFor_carriesTheAttachmentsChoice(t *testing.T) {
	store, _, settingsStore := configuredChannelsWithStore(t)
	connectionAt(t, settingsStore, "cx-slack", settings.ScopeArea, areaCX)
	attachmentsConversation(t, settingsStore, "C5", "watch", true)
	attachmentsConversation(t, settingsStore, "C6", "watch", false)

	for id, want := range map[string]bool{"C5": true, "C6": false} {
		rule, ok, err := store.WatchFor(t.Context(), cxVia, id, channel.Source{Bot: "B-alerts"})
		if err != nil || !ok || rule.Attachments != want {
			t.Errorf("%s: WatchFor = %+v, %v, %v; want attachments %v", id, rule, ok, err, want)
		}
	}
}

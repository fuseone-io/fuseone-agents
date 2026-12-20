package channel_test

import (
	"slices"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

func putConnection(t *testing.T, channels *admin.Channels, name, kind string, enabled bool) {
	t.Helper()
	if err := channels.PutChannel(t.Context(), admin.ChannelWrite{
		Channel: admin.Channel{Name: name, Kind: kind, Enabled: enabled}, By: "usr_ana", Governs: true,
	}); err != nil {
		t.Fatalf("PutChannel %s: %v", name, err)
	}
}

func putRoom(t *testing.T, channels *admin.Channels, connection string, conv admin.Conversation) {
	t.Helper()
	if conv.Mode == "" {
		conv.Mode = "announce"
	}
	if err := channels.PutConversation(t.Context(), connection, conv, "usr_ana"); err != nil {
		t.Fatalf("PutConversation %s: %v", conv.ID, err)
	}
}

func noticeNames(rooms []domain.NoticeDestination) []string {
	var out []string
	for _, r := range rooms {
		out = append(out, r.Name)
	}
	return out
}

var acme = domain.Scope{Company: "acme"}

// A room is a destination when it asked for notices, its scope contains the
// run's, its connection is an enabled Slack connection that serves it, and any
// agent it is bound to is the run's. Only a room that starts runs keeps an
// agent: an announce-only room is stripped of one when it is saved.
func TestNoticeDestinations_onlyRoomsThatQualify(t *testing.T) {
	store, channels := configuredChannels(t)
	putConnection(t, channels, "acme-slack", "slack", true)
	putConnection(t, channels, "off-slack", "slack", false)
	notices := []string{"notice"}
	putRoom(t, channels, "acme-slack", admin.Conversation{ID: "C50", Label: "ops", Enabled: true, Scope: opsArea, Wants: notices})
	putRoom(t, channels, "acme-slack", admin.Conversation{ID: "C51", Label: "company", Enabled: true, Scope: acme, Wants: notices})
	putRoom(t, channels, "acme-slack", admin.Conversation{ID: "C52", Label: "parked only", Enabled: true, Scope: opsArea, Wants: []string{"parked"}})
	putRoom(t, channels, "acme-slack", admin.Conversation{ID: "C53", Label: "switched off", Scope: opsArea, Wants: notices})
	putRoom(t, channels, "acme-slack", admin.Conversation{ID: "C54", Label: "other agent", Enabled: true, Scope: opsArea, Wants: notices, Agent: "billing", Mode: "mentions"})
	putRoom(t, channels, "acme-slack", admin.Conversation{ID: "C55", Label: "my agent", Enabled: true, Scope: opsArea, Wants: notices, Agent: "triage", Mode: "mentions"})
	putRoom(t, channels, "acme-slack", admin.Conversation{ID: "C56", Label: "finance", Enabled: true, Scope: domain.Scope{Company: "acme", Area: "finance"}, Wants: notices})
	putRoom(t, channels, "off-slack", admin.Conversation{ID: "C57", Label: "dead connection", Enabled: true, Scope: opsArea, Wants: notices})

	got, err := store.NoticeDestinations(t.Context(), opsArea, "triage")
	if err != nil {
		t.Fatalf("NoticeDestinations: %v", err)
	}
	if want := []string{"company", "my agent", "ops"}; !slices.Equal(noticeNames(got), want) {
		t.Fatalf("destinations = %v, want %v", noticeNames(got), want)
	}
	for _, r := range got {
		if r.Channel != "acme-slack" || r.Conversation == "" {
			t.Errorf("%s is bound to %s/%s", r.Name, r.Channel, r.Conversation)
		}
	}
}

// A room that only takes notices starts nothing, yet keeps the agent it is
// bound to: that binding is the one limit on who may post there, and saving
// the room must not lift it.
func TestNoticeDestinations_aNoticeOnlyRoomBoundToAnAgent_staysThatAgents(t *testing.T) {
	store, channels := configuredChannels(t)
	putConnection(t, channels, "acme-slack", "slack", true)
	notices := []string{"notice"}
	putRoom(t, channels, "acme-slack", admin.Conversation{ID: "C70", Label: "billing only", Enabled: true, Scope: opsArea, Wants: notices, Agent: "billing"})
	putRoom(t, channels, "acme-slack", admin.Conversation{ID: "C71", Label: "triage only", Enabled: true, Scope: opsArea, Wants: notices, Agent: "triage"})

	got, err := store.NoticeDestinations(t.Context(), opsArea, "triage")
	if err != nil {
		t.Fatalf("NoticeDestinations: %v", err)
	}
	if want := []string{"triage only"}; !slices.Equal(noticeNames(got), want) {
		t.Fatalf("destinations = %v, want %v", noticeNames(got), want)
	}
}

// A room nobody labelled is named by its conversation, and two rooms that
// share a label are told apart by connection and conversation: the model can
// only pick names, so a name must never mean two rooms.
func TestNoticeDestinations_namesAreUnique(t *testing.T) {
	store, channels := configuredChannels(t)
	putConnection(t, channels, "acme-slack", "slack", true)
	putConnection(t, channels, "acme-two", "slack", true)
	notices := []string{"notice"}
	putRoom(t, channels, "acme-slack", admin.Conversation{ID: "C60", Label: "ops", Enabled: true, Scope: opsArea, Wants: notices})
	putRoom(t, channels, "acme-two", admin.Conversation{ID: "C61", Label: "ops", Enabled: true, Scope: opsArea, Wants: notices})
	putRoom(t, channels, "acme-slack", admin.Conversation{ID: "C62", Enabled: true, Scope: opsArea, Wants: notices})

	got, err := store.NoticeDestinations(t.Context(), opsArea, "triage")
	if err != nil {
		t.Fatalf("NoticeDestinations: %v", err)
	}
	names := noticeNames(got)
	if want := []string{"C62", "ops (acme-slack C60)", "ops (acme-two C61)"}; !slices.Equal(names, want) {
		t.Fatalf("destinations = %v, want %v", names, want)
	}
}

// A label can be written to look like the name another room is given to tell
// it apart. The name stays unique anyway: the room whose label it is gets told
// apart in turn, rather than the model finding one name for two rooms.
func TestNoticeDestinations_aLabelShapedLikeAQualifiedName_staysUnique(t *testing.T) {
	store, channels := configuredChannels(t)
	putConnection(t, channels, "acme-slack", "slack", true)
	putConnection(t, channels, "acme-two", "slack", true)
	notices := []string{"notice"}
	putRoom(t, channels, "acme-slack", admin.Conversation{ID: "C60", Label: "ops", Enabled: true, Scope: opsArea, Wants: notices})
	putRoom(t, channels, "acme-two", admin.Conversation{ID: "C61", Label: "ops", Enabled: true, Scope: opsArea, Wants: notices})
	putRoom(t, channels, "acme-two", admin.Conversation{ID: "C63", Label: "ops (acme-slack C60)", Enabled: true, Scope: opsArea, Wants: notices})

	got, err := store.NoticeDestinations(t.Context(), opsArea, "triage")
	if err != nil {
		t.Fatalf("NoticeDestinations: %v", err)
	}
	want := []string{"ops (acme-slack C60)", "ops (acme-slack C60) (acme-two C63)", "ops (acme-two C61)"}
	if names := noticeNames(got); !slices.Equal(names, want) {
		t.Fatalf("destinations = %v, want %v", names, want)
	}
	if got[0].Conversation != "C60" {
		t.Fatalf("%q names %s, want the room labelled ops on acme-slack", got[0].Name, got[0].Conversation)
	}
}

// Eligibility is asked again before queuing and before every send, against
// the binding: a room that stopped qualifying sends nothing.
func TestNoticeRoom_eligibilityFollowsTheConfiguration(t *testing.T) {
	store, channels := configuredChannels(t)
	putConnection(t, channels, "acme-slack", "slack", true)
	room := admin.Conversation{ID: "C70", Label: "ops", Enabled: true, Scope: opsArea, Wants: []string{"notice"}}
	room.AllowedMentions = []channel.AllowedMention{{ID: "S0123ABCDEF", Label: "csirt"}}
	putRoom(t, channels, "acme-slack", room)
	binding := domain.NoticeDestination{Name: "ops", Channel: "acme-slack", Conversation: "C70"}

	conv, ok, err := store.NoticeRoom(t.Context(), opsArea, "triage", binding)
	if err != nil || !ok || !slices.Equal(conv.AllowedMentions, csirt) {
		t.Fatalf("eligible room = %+v %v %v, want it with its mention list", conv, ok, err)
	}
	if _, ok, _ := store.NoticeRoom(t.Context(), domain.Scope{Company: "acme", Area: "finance"}, "triage", binding); ok {
		t.Fatal("a run outside the room's scope may notify it")
	}

	room.Wants = []string{"parked"}
	putRoom(t, channels, "acme-slack", room)
	if _, ok, _ := store.NoticeRoom(t.Context(), opsArea, "triage", binding); ok {
		t.Fatal("a room that stopped asking for notices is still eligible")
	}
	room.Wants = []string{"notice"}
	putRoom(t, channels, "acme-slack", room)
	putConnection(t, channels, "acme-slack", "slack", false)
	if _, ok, _ := store.NoticeRoom(t.Context(), opsArea, "triage", binding); ok {
		t.Fatal("a room whose connection was switched off is still eligible")
	}
}

// Notices are Slack's for now: a connection of another kind, however it was
// stored, carries none, because the escaping that bounds a notice is per vendor.
func TestNoticeDestinations_aConnectionThatIsNotSlack_carriesNone(t *testing.T) {
	store, channels, settingsStore := configuredChannelsWithStore(t)
	if err := settingsStore.Put(t.Context(), settings.Setting{
		ScopeKind: settings.ScopeInstallation, Kind: channel.KindChannel, Name: "acme-teams",
		Value: []byte(`{"kind":"teams"}`), Enabled: true, UpdatedBy: "restore",
	}); err != nil {
		t.Fatalf("write the connection: %v", err)
	}
	putRoom(t, channels, "acme-teams", admin.Conversation{ID: "C90", Label: "teams", Enabled: true, Scope: opsArea, Wants: []string{"notice"}})

	got, err := store.NoticeDestinations(t.Context(), opsArea, "triage")
	if err != nil || len(got) != 0 {
		t.Fatalf("destinations = %v, %v; want none", noticeNames(got), err)
	}
}

// The same conversation id on two connections is two rooms: a binding names
// the connection too, and the one that did not ask for notices is not eligible.
func TestNoticeRoom_theSameIDOnAnotherConnection_isAnotherRoom(t *testing.T) {
	store, channels := configuredChannels(t)
	putConnection(t, channels, "acme-slack", "slack", true)
	putConnection(t, channels, "acme-two", "slack", true)
	putRoom(t, channels, "acme-slack", admin.Conversation{ID: "C80", Label: "ops", Enabled: true, Scope: opsArea, Wants: []string{"notice"}})
	putRoom(t, channels, "acme-two", admin.Conversation{ID: "C80", Label: "ops", Enabled: true, Scope: opsArea, Wants: []string{"parked"}})

	other := domain.NoticeDestination{Name: "ops", Channel: "acme-two", Conversation: "C80"}
	if _, ok, err := store.NoticeRoom(t.Context(), opsArea, "triage", other); ok || err != nil {
		t.Fatalf("the room on the other connection is eligible (%v)", err)
	}
}

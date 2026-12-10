package admin_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/settings"
)

/*
The attachments choice reaches the reader the worker asks, from the door a
person uses.

A field accepted by the handler and dropped by the administration, or stored
under a name the channel package does not read, passes every test that stops at
one layer. So this enters at the handler, stores through the real
administration in a real database, and asks the same Configured the worker
wires.
*/
func TestPutConversation_attachments_reachTheWorkersPolicy(t *testing.T) {
	pool := freshPool(t)
	store := settings.NewStore(pool, testVault(t))
	slackConnection(t, store, "acme-slack")
	s := httpapi.NewServer(ledger.NewMemory(), "test").
		WithChannels(admin.NewChannels(pool, store, onlySlack{}), nil)
	on := true

	for id, mode := range map[string]openapi.ConversationMode{"C-mentions": openapi.Mentions, "C-announce": openapi.Announce} {
		resp, err := s.PutConversation(curating(), openapi.PutConversationRequestObject{
			Name: "acme-slack", Conversation: id,
			Body: &openapi.PutConversationJSONRequestBody{
				Company: "acme", Area: ptr("ops"), Mode: &mode, Attachments: &on,
			},
		})
		if err != nil {
			t.Fatalf("PutConversation %s: %v", id, err)
		}
		if _, ok := resp.(openapi.PutConversation204Response); !ok {
			t.Fatalf("%s: response = %T, want accepted", id, resp)
		}
	}

	policy := channel.NewConfigured(store)
	via := installationVia
	for id, want := range map[string]bool{"C-mentions": true, "C-announce": false} {
		got, err := policy.IncludeAttachments(context.Background(), via, id)
		if err != nil {
			t.Fatalf("IncludeAttachments %s: %v", id, err)
		}
		if got != want {
			t.Errorf("%s: include = %v, want %v (an announce room starts nothing to read files for)", id, got, want)
		}
	}
}

// A watch rule carries the choice to the door, which admits a file share only
// where it is on.
func TestPutConversation_attachmentsOnAWatch_reachTheWatchRule(t *testing.T) {
	pool := freshPool(t)
	store := settings.NewStore(pool, testVault(t))
	slackConnection(t, store, "acme-slack")
	channels := admin.NewChannels(pool, store, onlySlack{})

	if err := channels.PutConversation(context.Background(), "acme-slack", admin.Conversation{
		ID: "C-alerts", Enabled: true, Scope: domain.Scope{Company: "acme", Area: "ops"},
		Mode: channel.ConversationWatch, Sources: []string{"U-ops"},
		Agent: "triagem", RunAs: "usr_ana", Attachments: true,
	}, "usr_ana"); err != nil {
		t.Fatalf("PutConversation: %v", err)
	}

	rule, ok, err := channel.NewConfigured(store).WatchFor(context.Background(),
		installationVia, "C-alerts", channel.Source{User: "U-ops"})
	if err != nil || !ok || !rule.Attachments {
		t.Fatalf("rule = %+v, ok %v, err %v; want the attachments choice on the rule", rule, ok, err)
	}
	// And the console reads it back, which is what the ticket room's test
	// below relies on to mean anything.
	if !listedAttachments(t, channels, "C-alerts") {
		t.Fatal("the listing does not say the watch reads attachments")
	}
}

// Ticket mode reads its own evidence: the choice is not kept there, like the
// thread context.
func TestPutConversation_attachmentsOnATicketRoom_areNotKept(t *testing.T) {
	pool := freshPool(t)
	store := settings.NewStore(pool, testVault(t))
	slackConnection(t, store, "acme-slack")
	channels := admin.NewChannels(pool, store, onlySlack{})

	if err := channels.PutConversation(context.Background(), "acme-slack", admin.Conversation{
		ID: "C-tickets", Enabled: true, Scope: domain.Scope{Company: "acme", Area: "ops"},
		Mode: channel.ConversationTicket, Agent: "triagem", RunAs: "usr_ana",
		Ticket: &channel.TicketRule{OpenFrom: channel.TicketOpenLinkedUsers, AddressFrom: "bot:B-approvals", Patterns: []string{`(?i)api[ -]?key`}}, Attachments: true,
	}, "usr_ana"); err != nil {
		t.Fatalf("PutConversation: %v", err)
	}

	if listedAttachments(t, channels, "C-tickets") {
		t.Fatal("a ticket room kept the attachments choice")
	}
}

// Turning it on decides how much of a sharer's text reaches a model. The trail
// says it, decoded rather than matched, like the private approvals choice.
func TestPutConversation_turningOnAttachments_isRecordedInTheTrail(t *testing.T) {
	pool := freshPool(t)
	store := settings.NewStore(pool, testVault(t))
	slackConnection(t, store, "acme-slack")
	channels := admin.NewChannels(pool, store, onlySlack{})
	ctx := context.Background()

	if err := channels.PutConversation(ctx, "acme-slack", admin.Conversation{
		ID: "C-files", Enabled: true, Attachments: true,
		Scope: domain.Scope{Company: "acme", Area: "ops"},
	}, "usr_ana"); err != nil {
		t.Fatalf("PutConversation: %v", err)
	}

	var detail string
	if err := pool.QueryRow(ctx, `
		select coalesce(detail::text, '') from admin_events
		where target = $1 and action = 'channel.conversation.configured'
		order by event_id desc limit 1`, "C-files").Scan(&detail); err != nil {
		t.Fatalf("read trail: %v", err)
	}
	var recorded map[string]any
	if err := json.Unmarshal([]byte(detail), &recorded); err != nil {
		t.Fatalf("decode the trail detail: %v", err)
	}
	if on, ok := recorded["attachments"].(bool); !ok || !on {
		t.Errorf("detail = %s, want it to record the attachments choice", detail)
	}
}

func listedAttachments(t *testing.T, channels *admin.Channels, id string) bool {
	t.Helper()
	listed, err := channels.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, one := range listed {
		for _, conv := range one.Conversations {
			if conv.ID == id {
				return conv.Attachments
			}
		}
	}
	t.Fatalf("conversation %s is not listed", id)
	return false
}

// installationVia is how a door names the connection it heard on: the
// connection is stored for the whole installation.
var installationVia = channel.Via{Name: "acme-slack", Scope: domain.Scope{Company: domain.Installation}}

func slackConnection(t *testing.T, store *settings.Store, name string) {
	t.Helper()
	if err := store.Put(context.Background(), settings.Setting{
		ScopeKind: settings.ScopeInstallation, Scope: domain.Scope{},
		Kind: channel.KindChannel, Name: name,
		Value:   []byte(`{"kind":"slack","deliveryMode":"http"}`),
		Enabled: true, UpdatedBy: "usr_ana",
	}); err != nil {
		t.Fatalf("write the connection: %v", err)
	}
}

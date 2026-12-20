package trigger_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/trigger"
)

/*
The rooms a run may notify are sealed on its opening step (NT-022): the list
the model is offered is the one that held when the run started, whatever an
administrator changes while it runs. A simulation reaches no room, and a
governed ticket run is not offered the tool at all, so neither carries a list
nor costs a lookup.
*/

type noticeRooms struct {
	mu    sync.Mutex
	asked []string
	rooms []domain.NoticeDestination
	err   error
}

func (n *noticeRooms) NoticeDestinations(_ context.Context, scope domain.Scope, agent domain.AgentID) ([]domain.NoticeDestination, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.asked = append(n.asked, string(scope.Company)+"/"+string(scope.Area)+"/"+string(agent))
	return n.rooms, n.err
}

func (n *noticeRooms) calls() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.asked...)
}

var opsRoom = domain.NoticeDestination{Name: "#sec-ops", Channel: "slack-main", Conversation: "C0OPS"}

// notifyingOpenerFor is openerFor with an agent whose version declares
// $fuseone.notify, the only kind of agent whose run is sealed with rooms.
func notifyingOpenerFor(t *testing.T) (*trigger.Opener, *ledger.Memory) {
	t.Helper()
	reg := registry{versions: []domain.AgentSummary{{
		ID: "triage", VersionID: "v2", Scope: domain.Scope{Company: "acme", Area: "cx"}, Latest: true,
		Tools: []domain.ToolID{"crm.lookup", domain.ToolNotify},
	}}}
	store := ledger.NewMemory()
	clock := fixedClock{t: time.Date(2026, 8, 11, 9, 0, 0, 0, time.UTC)}
	return trigger.NewOpener(store, reg, clock), store
}

func TestOpen_aRealRun_sealsTheRoomsItsAgentMayNotifyInItsScope(t *testing.T) {
	t.Parallel()
	opener, store := notifyingOpenerFor(t)
	rooms := &noticeRooms{rooms: []domain.NoticeDestination{opsRoom}}
	opener.WithNoticeRooms(rooms)

	got, err := opener.Open(t.Context(), trigger.Request{Agent: "triage", IdemKey: "notice-1", Trigger: "cron"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	steps, err := store.Read(t.Context(), got.RunID, domain.FirstSeq)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	var started domain.RunStartedPayload
	decode(t, steps[0].Payload, &started)

	if len(started.NoticeDestinations) != 1 || started.NoticeDestinations[0] != opsRoom {
		t.Fatalf("notice destinations = %+v, want the one room", started.NoticeDestinations)
	}
	if asked := rooms.calls(); len(asked) != 1 || asked[0] != "acme/cx/triage" {
		t.Fatalf("asked = %v, want the published scope and agent", asked)
	}
}

func TestOpen_aRunThatMayNotNotify_sealsNoRoomsAndAsksForNone(t *testing.T) {
	t.Parallel()
	ticket := domain.TicketContext{
		Ref: domain.TicketRef{Key: "slack-ticket", Revision: 1}, RequestedBy: "requester",
	}
	cases := map[string]trigger.Request{
		"simulation": {Agent: "triage", IdemKey: "sim-1", Trigger: "simulation", Simulation: "batch-1"},
		"ticket":     {Agent: "triage", IdemKey: "ticket-1", Trigger: "channel", Ticket: &ticket},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			opener, store := notifyingOpenerFor(t)
			rooms := &noticeRooms{rooms: []domain.NoticeDestination{opsRoom}}
			opener.WithNoticeRooms(rooms)

			got, err := opener.Open(t.Context(), req)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			steps, err := store.Read(t.Context(), got.RunID, domain.FirstSeq)
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			var started domain.RunStartedPayload
			decode(t, steps[0].Payload, &started)
			if len(started.NoticeDestinations) != 0 || len(rooms.calls()) != 0 {
				t.Fatalf("destinations = %+v, asked = %v; want none", started.NoticeDestinations, rooms.calls())
			}
		})
	}
}

func TestOpen_theRoomsCannotBeRead_opensNoRun(t *testing.T) {
	t.Parallel()
	opener, store := notifyingOpenerFor(t)
	opener.WithNoticeRooms(&noticeRooms{err: errors.New("database is away")})

	_, err := opener.Open(t.Context(), trigger.Request{Agent: "triage", IdemKey: "notice-err", Trigger: "cron"})
	if err == nil {
		t.Fatal("Open succeeded with an unreadable room list")
	}
	if _, lookup := store.RunByIdemKey(t.Context(), "notice-err"); lookup == nil {
		t.Fatal("a run was opened without the list it should carry")
	}
}

// An agent that never declared the tool has no use for the list, so its run
// neither asks for it nor carries it, and a list that cannot be read does not
// keep it from starting.
func TestOpen_anAgentWithoutTheNoticeTool_asksForNoRoomsAndOpens(t *testing.T) {
	t.Parallel()
	opener, store := openerFor(t)
	rooms := &noticeRooms{rooms: []domain.NoticeDestination{opsRoom}, err: errors.New("database is away")}
	opener.WithNoticeRooms(rooms)

	got, err := opener.Open(t.Context(), trigger.Request{Agent: "triage", IdemKey: "no-notices", Trigger: "cron"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	steps, err := store.Read(t.Context(), got.RunID, domain.FirstSeq)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	var started domain.RunStartedPayload
	decode(t, steps[0].Payload, &started)
	if len(started.NoticeDestinations) != 0 || len(rooms.calls()) != 0 {
		t.Fatalf("destinations = %+v, asked = %v; want none", started.NoticeDestinations, rooms.calls())
	}
}

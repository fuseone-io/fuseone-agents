package engine

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/gate"
)

/*
$fuseone.notify is offered to a run only when its agent declared it, the run
was sealed with at least one room to notify, and the run is not a governed
ticket run (NT-022). Declared means the frozen pack, like the work-item claim:
ambient once granted, whatever step the run is at.
*/

var noticeRoom = domain.NoticeDestination{Name: "#sec-ops", Channel: "slack-main", Conversation: "C0OPS"}

func TestEnvelope_notify_offeredOnlyWhenDeclaredWithRoomsOutsideATicket(t *testing.T) {
	t.Parallel()
	steps := []Envelope{{Name: "ler"}, {Name: "agir", Reaches: []domain.ToolID{"crm.lookup"}}}
	declared := Start{Pack: gate.NewPack("crm.lookup", domain.ToolNotify), Steps: steps}
	undeclared := Start{Pack: gate.NewPack("crm.lookup"), Steps: steps}
	withRooms := State{NoticeDestinations: []domain.NoticeDestination{noticeRoom}}
	ticketed := withRooms
	ticketed.Ticket = domain.TicketContext{Ref: domain.TicketRef{Key: "ticket-1", Revision: 1}}

	cases := []struct {
		name  string
		start Start
		state State
		want  bool
	}{
		{"declared with rooms", declared, withRooms, true},
		{"declared without rooms", declared, State{}, false},
		{"rooms without the declaration", undeclared, withRooms, false},
		{"a ticket run", declared, ticketed, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := envelopeForState(tc.start, tc.state).Allows(domain.ToolNotify); got != tc.want {
				t.Fatalf("notify offered = %v, want %v", got, tc.want)
			}
		})
	}
}

// A step that places the tool, or an agent with no steps at all, puts it in
// the run's pack directly; the offer still answers to the same three rules.
func TestEnvelope_notifyPlacedByTheShape_stillNeedsRoomsOutsideATicket(t *testing.T) {
	t.Parallel()
	shapes := map[string][]Envelope{
		"no steps":           nil,
		"a step reaching it": {{Name: "agir", Reaches: []domain.ToolID{domain.ToolNotify}}},
	}
	ticketed := State{NoticeDestinations: []domain.NoticeDestination{noticeRoom}}
	ticketed.Ticket = domain.TicketContext{Ref: domain.TicketRef{Key: "ticket-1", Revision: 1}}
	for name, steps := range shapes {
		start := Start{Pack: gate.NewPack(domain.ToolNotify), Steps: steps}
		for label, state := range map[string]State{"without rooms": {}, "a ticket run": ticketed} {
			if envelopeForState(start, state).Allows(domain.ToolNotify) {
				t.Errorf("%s, %s: notify offered", name, label)
			}
		}
	}
}

func TestFold_runStarted_sealsTheNoticeDestinations(t *testing.T) {
	t.Parallel()
	payload, err := json.Marshal(domain.RunStartedPayload{
		Trigger: "cron", NoticeDestinations: []domain.NoticeDestination{noticeRoom},
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err := Fold([]domain.Step{{
		RunID: "run-1", Seq: domain.FirstSeq, Kind: domain.StepRunStarted,
		At: time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC), Payload: payload,
	}})
	if err != nil {
		t.Fatalf("Fold: %v", err)
	}
	if len(state.NoticeDestinations) != 1 || state.NoticeDestinations[0] != noticeRoom {
		t.Fatalf("destinations = %+v, want the sealed room", state.NoticeDestinations)
	}
}

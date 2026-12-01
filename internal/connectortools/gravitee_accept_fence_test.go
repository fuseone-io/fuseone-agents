package connectortools

import (
	"context"
	"errors"
	"testing"

	"github.com/fuseone/agents/internal/ticket"
)

// What the attempt fence answers reaches the call as the right failure
// (NT-020): a reach that left is out of scope, any other change of authority is
// the snapshot changing, and what the fence could not read is an error. Every
// refusal leaves the ticket awaiting approval and sends nothing upstream.
func TestGraviteeAcceptRuntime_aRefusedFence_failsTheCallAndCreatesNothing(t *testing.T) {
	for name, one := range map[string]struct {
		refuse error
		code   string
		errs   bool
	}{
		"the reach left":        {ErrAttemptOutOfReach, CodeConnectorOutOfScope, false},
		"the authority changed": {ErrAttemptAuthorityChanged, CodeConnectorSnapshotChanged, false},
		"the row is unreadable": {ErrAttemptFenceRead, "", true},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newAcceptanceFixture(t)
			fixture.runtime.fence = refusingFence{err: one.refuse}

			result, err := fixture.runtime.Accept(t.Context(), "apim", fixture.call, fixture.input)
			if one.errs {
				if !errors.Is(err, one.refuse) {
					t.Fatalf("err = %v, want the read error propagated", err)
				}
			} else if err != nil || !result.Failed || result.ErrorCode != one.code {
				t.Fatalf("result = %+v, %v; want failed with %s", result, err, one.code)
			}
			if fixture.remote.acceptCalls != 0 {
				t.Errorf("POST calls = %d, want none", fixture.remote.acceptCalls)
			}
			current, err := fixture.tickets.Current(t.Context(), fixture.call.Ticket.Ref.Key)
			if err != nil || current.Active != nil || current.Current.Phase != ticket.PhaseAwaitingApproval {
				t.Fatalf("ticket = (%+v, %v), want it still awaiting approval", current, err)
			}
		})
	}
}

// The runtime the worker builds carries the fence that locks the row: no
// wiring can leave it out.
func TestNewGraviteeAcceptRuntime_fencesWithTheStoredRow(t *testing.T) {
	runtime := NewGraviteeAcceptRuntime(nil, nil, nil, nil, nil, nil)
	if _, ok := runtime.fence.(GraviteeAttemptFence); !ok {
		t.Fatalf("fence = %T, want GraviteeAttemptFence", runtime.fence)
	}
}

type refusingFence struct{ err error }

func (f refusingFence) Admit(context.Context, ticket.Querier, ticket.ExternalAttemptInput) error {
	return f.err
}

// admittingFence stands in for the row lock where the tickets live in memory.
type admittingFence struct{}

func (admittingFence) Admit(context.Context, ticket.Querier, ticket.ExternalAttemptInput) error {
	return nil
}

package trigger_test

import (
	"errors"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/trigger"
)

/*
A caller that judged a request in one scope opens a run in that scope or none (NT-026).

The version is pinned here, after the caller judged; an agent moved in between would
otherwise open where nobody was asked. The check is on the version actually pinned, the
same one run_started records, so there is no window between the two.
*/
func TestOpen_theVersionPinnedLivesOutsideTheJudgedScope_opensNothing(t *testing.T) {
	t.Parallel()
	opener, store := openerFor(t)
	finance := domain.Scope{Company: "acme", Area: "finance"}

	_, err := opener.Open(t.Context(), trigger.Request{
		Agent: "triage", IdemKey: "intent-1", Trigger: "channel", JudgedIn: &finance,
	})
	if !errors.Is(err, trigger.ErrOutsideJudgedScope) {
		t.Fatalf("err = %v, want ErrOutsideJudgedScope", err)
	}
	if _, err := store.RunByIdemKey(t.Context(), "intent-1"); err == nil {
		t.Error("a run opened outside the scope it was judged in")
	}
}

func TestOpen_theVersionPinnedLivesInTheJudgedScope_opens(t *testing.T) {
	t.Parallel()
	opener, _ := openerFor(t)
	cx := domain.Scope{Company: "acme", Area: "cx"}

	got, err := opener.Open(t.Context(), trigger.Request{
		Agent: "triage", IdemKey: "intent-1", Trigger: "channel", JudgedIn: &cx,
	})
	if err != nil || !got.Created {
		t.Fatalf("Open = %+v, %v; want the run opened", got, err)
	}
}

// A retry finds its run by the key before anything is pinned: an agent that moved after the
// run opened does not unmake it.
func TestOpen_aRetryAfterTheAgentMoved_stillNamesItsRun(t *testing.T) {
	t.Parallel()
	opener, _ := openerFor(t)
	cx := domain.Scope{Company: "acme", Area: "cx"}
	first, err := opener.Open(t.Context(), trigger.Request{
		Agent: "triage", IdemKey: "intent-1", Trigger: "channel", JudgedIn: &cx,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	finance := domain.Scope{Company: "acme", Area: "finance"}
	again, err := opener.Open(t.Context(), trigger.Request{
		Agent: "triage", IdemKey: "intent-1", Trigger: "channel", JudgedIn: &finance,
	})
	if err != nil || again.RunID != first.RunID {
		t.Fatalf("retry = %+v, %v; want %s", again, err, first.RunID)
	}
}

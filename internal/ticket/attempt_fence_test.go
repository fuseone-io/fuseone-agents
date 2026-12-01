package ticket_test

import (
	"context"
	"errors"
	"testing"

	"github.com/fuseone/agents/internal/ticket"
)

/*
The first attempt of an execution is admitted by a fence, asked inside the
transaction that creates it (NT-020, the attempt fence). The fence is required,
it is asked only on the path that creates the attempt, and a refusal leaves the
ticket exactly as it was.
*/

type fenceSpy struct {
	refuse error
	calls  int
	gotTx  bool
}

func (f *fenceSpy) Admit(ctx context.Context, q ticket.Querier, _ ticket.ExternalAttemptInput) error {
	f.calls++
	if q != nil {
		var one int
		if err := q.QueryRow(ctx, `select 1`).Scan(&one); err != nil {
			return err
		}
		f.gotTx = true
	}
	return f.refuse
}

func TestStore_anAttemptWithoutAFence_isRefused(t *testing.T) {
	forEachStore(t, func(t *testing.T, store ticket.Store) {
		awaiting := mustAwaiting(t, store, "fence-none", "run-fence-none", 7)
		input := claimWithAttempt(awaiting.Current.Ref, "run-fence-none", 7, "fence-none-key")
		input.Fence = nil
		if _, _, _, err := store.ClaimExecutionWithAttempt(t.Context(), input); err == nil {
			t.Fatal("an attempt was created with no fence to admit it")
		}
		assertStillAwaiting(t, store, awaiting)
	})
}

func TestStore_aFenceRefusal_createsNothing(t *testing.T) {
	forEachStore(t, func(t *testing.T, store ticket.Store) {
		awaiting := mustAwaiting(t, store, "fence-refused", "run-fence-refused", 7)
		input := claimWithAttempt(awaiting.Current.Ref, "run-fence-refused", 7, "fence-refused-key")
		refusal := errors.New("the instance no longer reaches the call")
		input.Fence = &fenceSpy{refuse: refusal}
		if _, _, _, err := store.ClaimExecutionWithAttempt(t.Context(), input); !errors.Is(err, refusal) {
			t.Fatalf("err = %v, want the fence's refusal", err)
		}
		assertStillAwaiting(t, store, awaiting)

		// Nothing of the refused claim was kept: the same claim, admitted, wins.
		input.Fence = &fenceSpy{}
		if _, _, won, err := store.ClaimExecutionWithAttempt(t.Context(), input); err != nil || !won {
			t.Fatalf("admitted claim = (%v, %v), want it won", won, err)
		}
	})
}

// A retry of an attempt already durable finds it, whatever the fence would say
// now: it is settled through its own scope.
func TestStore_theFenceIsAskedOnlyForTheFirstAttempt(t *testing.T) {
	forEachStore(t, func(t *testing.T, store ticket.Store) {
		awaiting := mustAwaiting(t, store, "fence-first", "run-fence-first", 7)
		input := claimWithAttempt(awaiting.Current.Ref, "run-fence-first", 7, "fence-first-key")
		first := &fenceSpy{}
		input.Fence = first
		_, attempt, won, err := store.ClaimExecutionWithAttempt(t.Context(), input)
		if err != nil || !won || first.calls != 1 {
			t.Fatalf("first claim = (%v, %v), fence asked %d times", won, err, first.calls)
		}
		_, isPostgres := store.(*ticket.Postgres)
		if first.gotTx != isPostgres {
			t.Errorf("fence saw a transaction = %v, want %v", first.gotTx, isPostgres)
		}

		retry := &fenceSpy{refuse: errors.New("would refuse a new one")}
		input.Fence = retry
		_, again, won, err := store.ClaimExecutionWithAttempt(t.Context(), input)
		if err != nil || won || again != attempt {
			t.Fatalf("retry = (%+v, %v, %v), want the stored attempt", again, won, err)
		}
		if retry.calls != 0 {
			t.Errorf("fence asked %d times on a retry", retry.calls)
		}
	})
}

func assertStillAwaiting(t *testing.T, store ticket.Store, was ticket.Ticket) {
	t.Helper()
	current, err := store.Current(t.Context(), was.Key)
	if err != nil || current.Active != nil || current.Current.Phase != ticket.PhaseAwaitingApproval {
		t.Fatalf("ticket = (%+v, %v), want it still awaiting approval", current, err)
	}
}

package ledger_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/ledger"
)

/*
NT-026: an ask ends opened or refused, never both. Opening takes the key and refusing closes
it, and each refuses the other. These hold for both ledgers, because a test that passes
against memory must not fail in production for a fake that was more permissive.
*/

type keyCloser interface {
	CloseKey(ctx context.Context, key string) (ledger.KeyOutcome, error)
}

func closerOf(t *testing.T, s Store) keyCloser {
	t.Helper()
	c, ok := s.(keyCloser)
	if !ok {
		t.Fatalf("%T cannot close a key", s)
	}
	return c
}

func openingUnder(run domain.RunID, key string) domain.Step {
	s := startedAt(run, time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC))
	s.IdemKey = key
	return s
}

func TestCloseKeyContract(t *testing.T) {
	run(t, "a closed key opens no run", func(t *testing.T, s Store) {
		ctx := context.Background()
		if got, err := closerOf(t, s).CloseKey(ctx, "ask-closed"); err != nil || got.State != ledger.KeyClosedNow {
			t.Fatalf("close = %+v, %v; want closed now", got, err)
		}
		if _, err := s.Append(ctx, openingUnder("run-1", "ask-closed")); !errors.Is(err, ledger.ErrKeyClosed) {
			t.Errorf("opening under a closed key = %v, want %v", err, ledger.ErrKeyClosed)
		}
		if run, err := s.RunByIdemKey(ctx, "ask-closed"); err == nil {
			t.Errorf("a closed key names run %s", run)
		}
	})

	run(t, "closing a key a run opened answers that run and closes nothing", func(t *testing.T, s Store) {
		ctx := context.Background()
		mustAppend(t, s, openingUnder("run-1", "ask-opened"))
		got, err := closerOf(t, s).CloseKey(ctx, "ask-opened")
		if err != nil || got.State != ledger.KeyOpened || got.Run != "run-1" {
			t.Fatalf("close = %+v, %v; want opened by run-1", got, err)
		}
		if again, err := closerOf(t, s).CloseKey(ctx, "ask-opened"); err != nil || again.State != ledger.KeyOpened {
			t.Errorf("second close = %+v, %v; the key is still the run's", again, err)
		}
	})

	run(t, "closing a key twice says the second time that it was already closed", func(t *testing.T, s Store) {
		ctx := context.Background()
		c := closerOf(t, s)
		if _, err := c.CloseKey(ctx, "ask-twice"); err != nil {
			t.Fatalf("first close: %v", err)
		}
		if got, err := c.CloseKey(ctx, "ask-twice"); err != nil || got.State != ledger.KeyWasClosed {
			t.Errorf("second close = %+v, %v; want was closed", got, err)
		}
	})

	run(t, "a closed key refuses only an opening", func(t *testing.T, s Store) {
		ctx := context.Background()
		mustAppend(t, s, openingUnder("run-1", "ask-other"))
		if _, err := closerOf(t, s).CloseKey(ctx, "call-key"); err != nil {
			t.Fatalf("close: %v", err)
		}
		call := step("run-1", domain.StepToolCalled)
		call.IdemKey = "call-key"
		if _, err := s.Append(ctx, call); err != nil {
			t.Errorf("a step that opens nothing was refused by a closed key: %v", err)
		}
	})

	run(t, "closing a key a later opening of the run took answers that run", func(t *testing.T, s Store) {
		ctx := context.Background()
		mustAppend(t, s, openingUnder("run-1", "ask-first"))
		mustAppend(t, s, openingUnder("run-1", "ask-second"))
		got, err := closerOf(t, s).CloseKey(ctx, "ask-second")
		if err != nil || got.State != ledger.KeyOpened || got.Run != "run-1" {
			t.Errorf("close = %+v, %v; want opened by run-1, as RunByIdemKey answers", got, err)
		}
	})

	run(t, "an opening under a closed key a step already carries is refused as closed", func(t *testing.T, s Store) {
		ctx := context.Background()
		mustAppend(t, s, openingUnder("run-1", "ask-other"))
		if _, err := closerOf(t, s).CloseKey(ctx, "call-key"); err != nil {
			t.Fatalf("close: %v", err)
		}
		call := step("run-1", domain.StepToolCalled)
		call.IdemKey = "call-key"
		mustAppend(t, s, call)
		if _, err := s.Append(ctx, openingUnder("run-2", "call-key")); !errors.Is(err, ledger.ErrKeyClosed) {
			t.Errorf("opening = %v, want %v", err, ledger.ErrKeyClosed)
		}
	})

	run(t, "an empty key cannot be closed", func(t *testing.T, s Store) {
		if _, err := closerOf(t, s).CloseKey(context.Background(), ""); err == nil {
			t.Error("an empty key was closed, and every keyless opening would answer to it")
		}
	})
}

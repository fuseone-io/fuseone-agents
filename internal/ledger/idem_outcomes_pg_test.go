package ledger_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/testdb"
)

/*
What only Postgres can show about NT-026's outcome key: a refusal closes the key in the
transaction that settles it, and an opening and a refusal of one key never both land, at
either isolation a database may default to.
*/

var errSettle = errors.New("the settle failed")

func scratch(t *testing.T) (*ledger.Postgres, func(string) bool) {
	t.Helper()
	pool := testdb.Isolated(t)
	if _, err := pool.Exec(t.Context(), `create table settled (key text primary key)`); err != nil {
		t.Fatalf("scratch table: %v", err)
	}
	has := func(key string) bool {
		var n int
		if err := pool.QueryRow(t.Context(), `select count(*) from settled where key = $1`, key).Scan(&n); err != nil {
			t.Fatalf("read the scratch table: %v", err)
		}
		return n == 1
	}
	return ledger.NewPostgres(pool), has
}

func settleInto(key string, fail error) func(pgx.Tx) error {
	return func(tx pgx.Tx) error {
		if _, err := tx.Exec(context.Background(), `insert into settled values ($1)`, key); err != nil {
			return err
		}
		return fail
	}
}

func TestPostgresCloseKeyThen_settleSucceeds_closesWithIt(t *testing.T) {
	store, settled := scratch(t)
	got, err := store.CloseKeyThen(t.Context(), "ask-1", settleInto("ask-1", nil))
	if err != nil || got.State != ledger.KeyClosedNow {
		t.Fatalf("close = %+v, %v; want closed now", got, err)
	}
	if !settled("ask-1") {
		t.Error("the key closed and the settle did not land")
	}
}

func TestPostgresCloseKeyThen_settleFails_neitherLands(t *testing.T) {
	store, settled := scratch(t)
	if _, err := store.CloseKeyThen(t.Context(), "ask-1", settleInto("ask-1", errSettle)); !errors.Is(err, errSettle) {
		t.Fatalf("close = %v, want the settle's failure", err)
	}
	if settled("ask-1") {
		t.Error("the settle landed beside a closing that failed")
	}
	if _, err := store.Append(t.Context(), openingUnder("run-1", "ask-1")); err != nil {
		t.Errorf("the key stayed closed after its settle failed: %v", err)
	}
}

func TestPostgresCloseKeyThen_keyOpened_settlesNothing(t *testing.T) {
	store, settled := scratch(t)
	if _, err := store.Append(t.Context(), openingUnder("run-1", "ask-1")); err != nil {
		t.Fatalf("open: %v", err)
	}
	got, err := store.CloseKeyThen(t.Context(), "ask-1", settleInto("ask-1", nil))
	if err != nil || got.State != ledger.KeyOpened || got.Run != "run-1" {
		t.Fatalf("close = %+v, %v; want opened by run-1", got, err)
	}
	if settled("ask-1") {
		t.Error("a refusal was settled for an ask whose run exists")
	}
}

// isolations are the two a database can default to that change what a waiting
// transaction sees: read committed sees the winner, repeatable read does not.
var isolations = []string{"read committed", "repeatable read"}

func contended(t *testing.T, isolation string, writers int) (*testdb.Contention, *ledger.Postgres) {
	t.Helper()
	// The package's database, migrated and emptied of the keys a test writes.
	openPostgres(t, testdb.Required(t))
	c := testdb.NewContentionAt(t, writers, isolation)
	return c, ledger.NewPostgres(c.Pool)
}

func TestPostgresIdemOutcome_refusalCommitsFirst_openingIsRefused(t *testing.T) {
	for _, isolation := range isolations {
		t.Run(isolation, func(t *testing.T) {
			c, store := contended(t, isolation, 1)
			key := "ask-refused-first-" + isolation
			var opened error
			c.OverlapCommitting(t, `insert into idem_outcomes (idem_key, outcome) values ($1, 'closed')`,
				[]any{key}, []func() error{func() error {
					_, opened = store.Append(context.Background(), openingUnder("run-late", key))
					return nil
				}})
			if !errors.Is(opened, ledger.ErrKeyClosed) {
				t.Errorf("opening behind a committed refusal = %v, want %v", opened, ledger.ErrKeyClosed)
			}
			if run, err := store.RunByIdemKey(t.Context(), key); err == nil {
				t.Errorf("run %s opened under a key a refusal closed first", run)
			}
		})
	}
}

func TestPostgresIdemOutcome_openingCommitsFirst_refusalAnswersTheRun(t *testing.T) {
	for _, isolation := range isolations {
		t.Run(isolation, func(t *testing.T) {
			c, store := contended(t, isolation, 1)
			key := "ask-opened-first-" + isolation
			var got ledger.KeyOutcome
			var closeErr error
			c.OverlapCommitting(t, `
				with claimed as (insert into run_openings (idem_key, run_id) values ($1, 'run-held') returning idem_key)
				insert into idem_outcomes (idem_key, outcome) select idem_key, 'opened' from claimed`,
				[]any{key}, []func() error{func() error {
					got, closeErr = store.CloseKey(context.Background(), key)
					return nil
				}})
			if closeErr != nil || got.State != ledger.KeyOpened || got.Run != "run-held" {
				t.Errorf("refusal behind a committed opening = %+v, %v; want opened by run-held", got, closeErr)
			}
		})
	}
}

// Both real paths, released together. Whichever the database lets through first, one
// outcome lands and the other path answers to it.
func TestPostgresIdemOutcome_openingAndRefusalRace_exactlyOneLands(t *testing.T) {
	for _, isolation := range isolations {
		for i := range 5 {
			t.Run(fmt.Sprintf("%s/%d", isolation, i), func(t *testing.T) {
				c, store := contended(t, isolation, 2)
				key := fmt.Sprintf("ask-race-%s-%d", isolation, i)
				var opened error
				var closed ledger.KeyOutcome
				var closeErr error
				c.Overlap(t, `insert into idem_outcomes (idem_key, outcome) values ($1, 'closed')`,
					[]any{key}, []func() error{
						func() error {
							_, opened = store.Append(context.Background(), openingUnder("run-race", key))
							return nil
						},
						func() error { closed, closeErr = store.CloseKey(context.Background(), key); return nil },
					})
				assertOneOutcome(t, store, key, opened, closed, closeErr)
			})
		}
	}
}

func assertOneOutcome(t *testing.T, store *ledger.Postgres, key string, opened error, closed ledger.KeyOutcome, closeErr error) {
	t.Helper()
	if closeErr != nil {
		t.Fatalf("close: %v", closeErr)
	}
	_, lookup := store.RunByIdemKey(t.Context(), key)
	runExists := lookup == nil
	switch closed.State {
	case ledger.KeyClosedNow:
		if opened == nil || runExists {
			t.Errorf("the key was closed and a run opened under it (opening = %v)", opened)
		}
	case ledger.KeyOpened:
		if opened != nil || !runExists || closed.Run != domain.RunID("run-race") {
			t.Errorf("the refusal answered %+v, opening = %v, run exists = %v", closed, opened, runExists)
		}
	default:
		t.Errorf("close = %+v, which neither path produced", closed)
	}
}

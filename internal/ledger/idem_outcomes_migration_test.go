package ledger_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/testdb"
)

/*
0135 gives every key a run already opened the outcome `opened`, so a refusal retried from
before the release cannot close a key whose run exists. The migrator runs a file in one
transaction, so the two passes are only two looks at the database if the transaction reads
at read committed, whatever the database defaults to.
*/

const outcomesMigration = "sql/0135_idem_outcomes.sql"

func outcomesHalves(t *testing.T, cutAt string) (string, string) {
	t.Helper()
	raw, err := os.ReadFile(outcomesMigration)
	if err != nil {
		t.Fatalf("read the migration: %v", err)
	}
	cut := strings.Index(string(raw), cutAt)
	if cut < 0 {
		t.Fatalf("the migration no longer has %q where this test cuts it", cutAt)
	}
	return string(raw[:cut]), string(raw[cut:])
}

func outcomeOf(t *testing.T, pool *pgxpool.Pool, key string) string {
	t.Helper()
	var outcome string
	err := pool.QueryRow(t.Context(), `select outcome from idem_outcomes where idem_key = $1`, key).Scan(&outcome)
	if err != nil && err != pgx.ErrNoRows {
		t.Fatalf("read the outcome of %s: %v", key, err)
	}
	return outcome
}

func TestIdemOutcomes_aRunOpenedBeforeTheMigration_isOpened(t *testing.T) {
	pool := testdb.IsolatedThrough(t, "0134_withheld_tools")
	store := ledger.NewPostgres(pool)
	openedUnder(t, store, "run-before", "ask:before", time.Now())
	if err := ledger.Migrate(t.Context(), pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	got, err := store.CloseKey(t.Context(), "ask:before")
	if err != nil || got.State != ledger.KeyOpened || got.Run != "run-before" {
		t.Errorf("close = %+v, %v; want the run opened before the migration", got, err)
	}
}

// repeatableByDefault reopens pool's database with repeatable read as every session's
// default, the setting under which one transaction's two passes would read one snapshot.
func repeatableByDefault(t *testing.T, pool *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	ctx := t.Context()
	var name string
	if err := pool.QueryRow(ctx, `select current_database()`).Scan(&name); err != nil {
		t.Fatalf("name the database: %v", err)
	}
	if _, err := pool.Exec(ctx, `alter database `+pgx.Identifier{name}.Sanitize()+
		` set default_transaction_isolation = 'repeatable read'`); err != nil {
		t.Fatalf("default to repeatable read: %v", err)
	}
	reopened, err := pgxpool.New(ctx, pool.Config().ConnString())
	if err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	t.Cleanup(reopened.Close)
	var isolation string
	if err := reopened.QueryRow(ctx, `show default_transaction_isolation`).Scan(&isolation); err != nil || isolation != "repeatable read" {
		t.Fatalf("default isolation = %q (%v), want repeatable read", isolation, err)
	}
	return reopened
}

// An older binary's opening that commits between the passes claims run_openings and no
// outcome. The second pass must see it, in the one transaction the migrator runs.
func TestIdemOutcomes_anOpeningBetweenThePasses_isOpened(t *testing.T) {
	pool := repeatableByDefault(t, testdb.IsolatedThrough(t, "0134_withheld_tools"))
	ctx := t.Context()
	first, second := outcomesHalves(t, "lock table run_steps")
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, first); err != nil {
		t.Fatalf("first half: %v", err)
	}
	openedUnder(t, ledger.NewPostgres(pool), "run-between", "ask:between", time.Now())
	if _, err := tx.Exec(ctx, second); err != nil {
		t.Fatalf("second half: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if got := outcomeOf(t, pool, "ask:between"); got != "opened" {
		t.Errorf("outcome = %q, want the opening between the passes to be opened", got)
	}
}

// An opening that starts once the second pass has read waits for the migration, and then
// claims its outcome through the new trigger, rather than slipping between the pass and
// the commit under the old one.
func TestIdemOutcomes_anOpeningDuringTheMigration_waitsAndIsOpened(t *testing.T) {
	pool := testdb.IsolatedThrough(t, "0134_withheld_tools")
	ctx := t.Context()
	whole, err := os.ReadFile(outcomesMigration)
	if err != nil {
		t.Fatalf("read the migration: %v", err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, string(whole)); err != nil {
		t.Fatalf("migration: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := ledger.NewPostgres(pool).Append(context.Background(), openingUnder("run-during", "ask:during"))
		done <- err
	}()
	waitBlocked(t, pool, done)
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("open: %v", err)
	}
	if got := outcomeOf(t, pool, "ask:during"); got != "opened" {
		t.Errorf("outcome = %q, want the opening during the migration to be opened", got)
	}
}

// waitBlocked waits until a backend of pool waits on a lock, and fails if the opening done
// reports finishes first: it then never needed the migration to commit.
func waitBlocked(t *testing.T, pool *pgxpool.Pool, done <-chan error) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatalf("the opening finished before the migration committed (%v): it ran under the old trigger", err)
		default:
		}
		var waiting int
		if err := pool.QueryRow(t.Context(), `select count(*) from pg_stat_activity
			where datname = current_database() and wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatalf("watch for the wait: %v", err)
		}
		if waiting > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the opening never waited on the migration")
}

package ledger_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/ledger"
)

/*
0136 fills its tables from the links and conversations already stored, then installs the
triggers that keep them. A writer of the previous binary that commits in between, with
its snapshot or its rows taken before the triggers existed, changes settings with nothing
recording it: a link removed would leave its account held by nobody's binding, and a room
created would be one no binding could reference. So the fill waits for every writer of
settings and reads after them.
*/
func TestMigrate_upgradeTo0136_withAnOlderWriterInFlight_leavesTheTablesTrue(t *testing.T) {
	// At either default: under REPEATABLE READ a transaction reads one snapshot, taken by
	// its first statement that needs one. LOCK takes none, so the fill's is taken after the
	// writers it waited for, and this is where a change to that order would show.
	for name, isolation := range map[string]string{"read_committed": "read committed", "repeatable_read": "repeatable read"} {
		t.Run(name, func(t *testing.T) {
			upgradeWithAWriterInFlight(t, "ledger/upgrade_0136_"+name, isolation)
		})
	}
}

func upgradeWithAWriterInFlight(t *testing.T, database, isolation string) {
	t.Helper()
	pool := withDefaultIsolation(t, freshDatabase(t, database), isolation)
	ctx := t.Context()
	if err := ledger.MigrateThrough(ctx, pool, "0135_idem_outcomes"); err != nil {
		t.Fatalf("migrate through 0135: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		insert into settings (scope_kind, kind, name, value) values
		  ('installation', 'channel', 'acme-slack', '{"kind":"slack"}'),
		  ('installation', 'channel_identity', 'acme-slack/U1',
		   '{"channel":"acme-slack","account":"U1","principal":"usr_ana"}')`); err != nil {
		t.Fatalf("seed a connection and a link: %v", err)
	}
	older, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin the older writer: %v", err)
	}
	defer func() { _ = older.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := older.Exec(ctx, `
		delete from settings where kind = 'channel_identity' and name = 'acme-slack/U1';
		insert into settings (scope_kind, company_id, area_id, kind, name, value)
		values ('area', 'acme', 'ops', 'channel_conversation', '10:acme-slack/C9', '{"channel":"acme-slack"}')`); err != nil {
		t.Fatalf("the older writer's changes: %v", err)
	}

	migrated := make(chan error, 1)
	go func() { migrated <- ledger.Migrate(ctx, pool) }()
	waitForALockWaiter(t, pool, 2*time.Second)
	if err := older.Commit(ctx); err != nil {
		t.Fatalf("commit the older writer: %v", err)
	}
	if err := <-migrated; err != nil {
		t.Fatalf("upgrade: %v", err)
	}

	var held, named int
	if err := pool.QueryRow(ctx, `select
		(select count(*) from channel_account_holders where account = 'acme-slack/U1'),
		(select count(*) from channel_conversation_names where name = '10:acme-slack/C9')`).Scan(&held, &named); err != nil {
		t.Fatalf("read the tables: %v", err)
	}
	if held != 0 || named != 1 {
		t.Fatalf("U1 held %d times, C9 named %d times; want the link released and the room named", held, named)
	}
}

// withDefaultIsolation is a pool on the same database whose transactions default to the
// isolation given, as an installation's database may be configured.
func withDefaultIsolation(t *testing.T, pool *pgxpool.Pool, isolation string) *pgxpool.Pool {
	t.Helper()
	config := pool.Config().Copy()
	config.ConnConfig.RuntimeParams["default_transaction_isolation"] = isolation
	strict, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatalf("open a %s pool: %v", isolation, err)
	}
	t.Cleanup(strict.Close)
	return strict
}

// waitForALockWaiter gives the migration until the deadline to queue behind the older
// writer. It goes on either way: a migration that never queues has read around the writer,
// which is what the assertions after it catch.
func waitForALockWaiter(t *testing.T, pool *pgxpool.Pool, deadline time.Duration) {
	t.Helper()
	until := time.Now().Add(deadline)
	for time.Now().Before(until) {
		var waiting bool
		if err := pool.QueryRow(t.Context(), `
			select exists (select 1 from pg_locks where relation = 'settings'::regclass and not granted)`).
			Scan(&waiting); err != nil {
			t.Fatalf("read the lock queue: %v", err)
		}
		if waiting {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

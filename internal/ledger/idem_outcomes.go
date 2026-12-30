package ledger

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/fuseone/agents/internal/domain"
)

/*
The outcome of an idempotency key (NT-026).

An ask ends opened or refused, never both. Each worker judges a different moment, so no rule
about judging can make that true; the outcome is decided in one place instead. Opening takes
the key: the trigger that claims it in run_openings also writes `opened` (0135). Refusing
closes it: CloseKey writes `closed`. Both write the same primary key, so one lands and the
other answers to it, at any isolation.
*/

// KeyState is what closing a key found.
type KeyState string

const (
	// KeyClosedNow: the key was free and this call closed it. The refusal stands.
	KeyClosedNow KeyState = "closed_now"
	// KeyWasClosed: a refusal had already closed it. The ask was answered before.
	KeyWasClosed KeyState = "was_closed"
	// KeyOpened: a run holds the key. The refusal is dropped; the ask is that run's.
	KeyOpened KeyState = "opened"
)

// KeyOutcome is the answer to closing a key: its state, and the run when one holds it.
type KeyOutcome struct {
	State KeyState
	Run   domain.RunID
}

// errNoKey refuses an empty key: every keyless opening would answer to it.
var errNoKey = errors.New("ledger: an empty idempotency key cannot be closed")

// serializable is how many times a closing is retried when the database reports a
// serialization failure, which only a transaction above read committed can meet.
const serializable = 5

// CloseKey closes key with nothing else to settle.
func (p *Postgres) CloseKey(ctx context.Context, key string) (KeyOutcome, error) {
	return p.CloseKeyThen(ctx, key, nil)
}

/*
CloseKeyThen closes key and runs settle in the same transaction, both or neither.

settle is the refusal's own record, the inbox row that says the ask was refused, so a key is
never closed for an ask still pending, and an ask is never settled refused while a run holds
its key. When the key already holds an outcome, nothing is written and settle does not run:
the answer says whose the key is.
*/
func (p *Postgres) CloseKeyThen(ctx context.Context, key string, settle func(pgx.Tx) error) (KeyOutcome, error) {
	if key == "" {
		return KeyOutcome{}, errNoKey
	}
	var last error
	for range serializable {
		out, err := p.closeOnce(ctx, key, settle)
		if !serializationFailure(err) {
			return out, err
		}
		last = err
	}
	return KeyOutcome{}, fmt.Errorf("close the key after %d attempts: %w", serializable, last)
}

func (p *Postgres) closeOnce(ctx context.Context, key string, settle func(pgx.Tx) error) (KeyOutcome, error) {
	// The database's own isolation, not a forced one: above read committed a conflict
	// with an outcome committed after the snapshot is a serialization failure, and the
	// retry above is what answers it.
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return KeyOutcome{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
		insert into idem_outcomes (idem_key, outcome) values ($1, 'closed')
		on conflict (idem_key) do nothing`, key)
	if err != nil {
		return KeyOutcome{}, fmt.Errorf("close the key: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// Somebody's outcome is there. Read afresh, outside this transaction, so the
		// answer is what was committed rather than what this snapshot began with.
		_ = tx.Rollback(ctx)
		return p.outcomeOf(ctx, key)
	}
	if settle != nil {
		if err := settle(tx); err != nil {
			return KeyOutcome{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return KeyOutcome{}, fmt.Errorf("commit: %w", err)
	}
	return KeyOutcome{State: KeyClosedNow}, nil
}

// outcomeOf reads the outcome a key already holds.
func (p *Postgres) outcomeOf(ctx context.Context, key string) (KeyOutcome, error) {
	var outcome, run string
	err := p.pool.QueryRow(ctx, `
		select o.outcome, coalesce(r.run_id, '')
		from idem_outcomes o left join run_openings r on r.idem_key = o.idem_key
		where o.idem_key = $1`, key).Scan(&outcome, &run)
	if err != nil {
		return KeyOutcome{}, fmt.Errorf("read the outcome of a key: %w", err)
	}
	if outcome == "closed" {
		return KeyOutcome{State: KeyWasClosed}, nil
	}
	return KeyOutcome{State: KeyOpened, Run: domain.RunID(run)}, nil
}

func serializationFailure(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "40001"
}

// closedKeyConstraint is the primary key an opening meets when a refusal closed its key.
const closedKeyConstraint = "idem_outcomes_pkey"

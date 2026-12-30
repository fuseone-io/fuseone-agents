package channel

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/fuseone/agents/internal/ledger"
)

/*
An ask ends opened or refused, never both (NT-026).

The consumer opens first and settles second, and two workers can hold one ask when a lease
lapses. Each judges a different moment, so a refusal can be true when it is made and still
contradict a run another worker opened. The outcome is therefore decided at the ask's key:
an opening takes it in the ledger, a refusal closes it in the transaction that settles the
ask, and whichever lands first is what every worker records.
*/

// Keys closes an ask's key and settles the refusal with it, or says whose the key is.
// The ledger's Postgres store is the one implementation; it shares the inbox's database.
type Keys interface {
	CloseKeyThen(ctx context.Context, key string, settle func(pgx.Tx) error) (ledger.KeyOutcome, error)
}

// execer is what a settle runs on: the inbox's pool, or the closing's transaction.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// WithKeys wires the outcome keys. Required: without them a refusal could contradict a
// run, which is the one thing the consumer must never record.
func (c *Consumer) WithKeys(keys Keys) *Consumer {
	c.keys = keys
	return c
}

// duplicate is an ask answered before, delivered again. Silent: it was said once.
var duplicate = Refusal{
	Why:    "This ask was already answered.",
	Reason: "duplicate", Silent: true,
}

/*
decline records why an ask became nothing. Saying it is separate work.

Both orderings of "record" and "reply" are wrong, which is what took three attempts to see.
Record first and a driver failure closes the ask with nobody told. Reply first and the
message goes out before ownership is proven. So this does the half that proves ownership,
and leaves a debt that is claimed and delivered on its own.

The refusal closes the ask's key in the same transaction. A key a run already holds makes
the ask that run's, and nothing is said; a key a refusal already closed makes it a
duplicate, settled as said. A ticket's asks keep their own path.

It reports whether the ask was recorded as opened, so a run recovered here is counted like
any other.
*/
func (c *Consumer) decline(ctx context.Context, a Claimed, r Refusal) (opened bool, err error) {
	at := c.clock()
	if a.Ticket != nil {
		return false, c.inbox.Refused(ctx, a, r, at)
	}
	out, err := c.keys.CloseKeyThen(ctx, AskKey(a.Arrival), func(tx pgx.Tx) error {
		return settleThrough(ctx, tx, a, refusedAs(r), at)
	})
	if err != nil {
		return false, err
	}
	switch out.State {
	case ledger.KeyClosedNow:
		return false, nil
	case ledger.KeyOpened:
		if err := c.inbox.Opened(ctx, a, string(out.Run), at); err != nil {
			return false, err
		}
		return true, nil
	case ledger.KeyWasClosed:
		return false, c.inbox.Refused(ctx, a, duplicate, at)
	default:
		return false, fmt.Errorf("channel: the key of %s answered %q", a.EventID, out.State)
	}
}

// refusedAs is what Refused settles: the same row, whichever runs the statement.
func refusedAs(r Refusal) settled {
	// A silent refusal is recorded as already said. It is not owed to anybody, so it is
	// never claimed, and the row still answers an operator asking what happened.
	return settled{Status: "refused", Detail: r.Why, Reason: r.Reason, Answered: r.Silent}
}

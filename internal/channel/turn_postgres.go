package channel

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// sweepTurn names the session lock the announcement sweep runs under. Hashed
// by the database, like the ceiling's locks, so it shares no number with them.
const sweepTurn = "channel:announcement-sweep"

// giveBackWait bounds the unlock after a pass: a session that cannot answer by
// then is closed instead, and a closed session holds no lock.
const giveBackWait = 5 * time.Second

/*
Exclusively runs the announcement sweep on one replica at a time.

A session lock, held on a connection of its own for the whole pass, because a
pass posts to vendors and a transaction held open across those calls would be
a transaction idle for as long as Slack takes. Tried, never waited for: a
replica that finds the turn taken has nothing to add to a pass already running,
and queueing would only line the replicas up for the next one.

If the session cannot be told to let go it is closed, which lets go for it. A
lock left behind on a pooled connection would shut every replica out — this
one included — until that connection happened to die.
*/
func (p *Postgres) Exclusively(ctx context.Context, fn func(context.Context) error) (bool, error) {
	conn, err := p.pool.Acquire(ctx)
	if err != nil {
		return false, fmt.Errorf("channel: take the sweep's turn: %w", err)
	}
	var held bool
	err = conn.QueryRow(ctx,
		`select pg_try_advisory_lock(hashtextextended($1, 0))`, sweepTurn).Scan(&held)
	if err != nil || !held {
		conn.Release()
		if err != nil {
			return false, fmt.Errorf("channel: take the sweep's turn: %w", err)
		}
		return false, nil
	}
	defer giveBack(ctx, conn)
	return true, fn(ctx)
}

func giveBack(ctx context.Context, conn *pgxpool.Conn) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), giveBackWait)
	defer cancel()
	var released bool
	err := conn.QueryRow(ctx,
		`select pg_advisory_unlock(hashtextextended($1, 0))`, sweepTurn).Scan(&released)
	if err != nil || !released {
		_ = conn.Hijack().Close(ctx)
		return
	}
	conn.Release()
}

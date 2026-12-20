package notify

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/domain"
)

// Postgres is the queue in the notices table (migration 0133).
type Postgres struct{ pool *pgxpool.Pool }

func NewPostgres(pool *pgxpool.Pool) *Postgres { return &Postgres{pool: pool} }

/*
Enqueue inserts the row and spends both quotas in one transaction.

The row first: a repeat of the call meets its own key and stops there, having
spent nothing. Then each quota is a conditional increment of one counter row,
which a racing call waits on and judges after the wait, so the last place goes
to exactly one of them. Either cap refuses the call and the transaction takes
the row back with it.
*/
func (p *Postgres) Enqueue(ctx context.Context, e Entry) (bool, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("notify: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		insert into notices (run_id, call_key, company_id, area_id, agent_id,
		                     room_name, channel, conversation, text_ref, text_digest, queued_at, mentions)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, coalesce($12::text[], '{}'))
		on conflict (run_id, call_key) do nothing`,
		e.Run, e.Key, e.Scope.Company, e.Scope.Area, e.Agent,
		e.Room.Name, e.Room.Channel, e.Room.Conversation, e.TextRef, e.TextDigest, e.QueuedAt, e.Mentions)
	if err != nil {
		return false, fmt.Errorf("notify: queue: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if err := spend(ctx, tx, e); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("notify: commit: %w", err)
	}
	return true, nil
}

func spend(ctx context.Context, tx pgx.Tx, e Entry) error {
	var used int
	err := tx.QueryRow(ctx, `
		insert into notice_run_quota (run_id, used) values ($1, 1)
		on conflict (run_id) do update set used = notice_run_quota.used + 1
		where notice_run_quota.used < $2
		returning used`, e.Run, RunCap).Scan(&used)
	if err == nil {
		err = tx.QueryRow(ctx, `
			insert into notice_room_quota (channel, conversation, day, used) values ($1, $2, $3, 1)
			on conflict (channel, conversation, day) do update set used = notice_room_quota.used + 1
			where notice_room_quota.used < $4
			returning used`, e.Room.Channel, e.Room.Conversation, day(e.QueuedAt), RoomDailyCap).Scan(&used)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrCapReached
	}
	if err != nil {
		return fmt.Errorf("notify: spend quota: %w", err)
	}
	return nil
}

/*
Claim takes the oldest due entry and holds it for lease.

Due is the same rule as Memory.due: owed, inside its window, under no live
claim, and past the retry schedule's wait after its last failure. The clock is
the caller's, passed in, never now(): a value the database computed before a
lock wait would judge the row as it was before the wait. Rows another sweep
holds are skipped, and a row changed while this one waited is judged again on
the version it locked.
*/
func (p *Postgres) Claim(ctx context.Context, now time.Time, lease time.Duration) (Pending, bool, error) {
	var got Pending
	err := p.pool.QueryRow(ctx, `
		with due as (
		    select run_id, call_key from notices
		    where posted_at is null and stopped_at is null
		      and queued_at > $1::timestamptz - interval '24 hours'
		      and (claimed_until is null or claimed_until <= $1)
		      and (failures = 0 or last_seen + least(interval '2 hours',
		           interval '1 minute' * power(2, least(failures - 1, 7))) <= $1)
		    order by queued_at, run_id, call_key
		    limit 1
		    for update skip locked
		)
		update notices n set claimed_until = $1::timestamptz + $2::interval
		from due where n.run_id = due.run_id and n.call_key = due.call_key
		returning n.run_id, n.call_key, n.company_id, n.area_id, n.agent_id, n.room_name,
		          n.channel, n.conversation, n.text_ref, n.text_digest, n.queued_at, n.failures, n.mentions`,
		now, lease).Scan(&got.Run, &got.Key, &got.Scope.Company, &got.Scope.Area, &got.Agent,
		&got.Room.Name, &got.Room.Channel, &got.Room.Conversation, &got.TextRef, &got.TextDigest,
		&got.QueuedAt, &got.Failures, &got.Mentions)
	if errors.Is(err, pgx.ErrNoRows) {
		return Pending{}, false, nil
	}
	if err != nil {
		return Pending{}, false, fmt.Errorf("notify: claim: %w", err)
	}
	return got, true, nil
}

func (p *Postgres) Posted(ctx context.Context, run domain.RunID, key, ref string, at time.Time) error {
	return p.settle(ctx, `update notices set posted_at = $3, ref = $4, claimed_until = null
		where run_id = $1 and call_key = $2`, run, key, at, ref)
}

func (p *Postgres) Failed(ctx context.Context, run domain.RunID, key, code string, at time.Time) error {
	return p.settle(ctx, `update notices set failures = failures + 1, last_seen = $3, last_code = $4,
		claimed_until = null where run_id = $1 and call_key = $2`, run, key, at, code)
}

func (p *Postgres) Stopped(ctx context.Context, run domain.RunID, key, code string, at time.Time) error {
	return p.settle(ctx, `update notices set stopped_at = $3, stopped_code = $4, claimed_until = null
		where run_id = $1 and call_key = $2`, run, key, at, code)
}

func (p *Postgres) settle(ctx context.Context, sql string, run domain.RunID, key string, at time.Time, value string) error {
	tag, err := p.pool.Exec(ctx, sql, run, key, at, value)
	if err != nil {
		return fmt.Errorf("notify: settle %s/%s: %w", run, key, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("notify: no notice %s/%s", run, key)
	}
	return nil
}

// Expire gives up on entries whose window closed while nobody held them.
func (p *Postgres) Expire(ctx context.Context, now time.Time) (int, error) {
	tag, err := p.pool.Exec(ctx, `
		update notices set stopped_at = $1, stopped_code = 'notice_expired'
		where posted_at is null and stopped_at is null
		  and queued_at <= $1::timestamptz - interval '24 hours'
		  and (claimed_until is null or claimed_until <= $1)`, now)
	if err != nil {
		return 0, fmt.Errorf("notify: expire: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// ForRun reads what became of a run's notices. A stopped notice reports why
// it stopped; one still owed reports its last failure, if it had one.
func (p *Postgres) ForRun(ctx context.Context, run domain.RunID) ([]Delivery, error) {
	rows, err := p.pool.Query(ctx, `
		select call_key, room_name, failures, queued_at,
		       posted_at is not null, stopped_at is not null,
		       case when stopped_at is not null then stopped_code
		            when posted_at is null then last_code else '' end,
		       coalesce(posted_at, stopped_at)
		from notices where run_id = $1
		order by queued_at, call_key`, run)
	if err != nil {
		return nil, fmt.Errorf("notify: deliveries of %s: %w", run, err)
	}
	defer rows.Close()
	var out []Delivery
	for rows.Next() {
		var d Delivery
		var posted, stopped bool
		var settled *time.Time
		if err := rows.Scan(&d.Key, &d.Destination, &d.Failures, &d.QueuedAt, &posted, &stopped, &d.Code, &settled); err != nil {
			return nil, fmt.Errorf("notify: deliveries of %s: %w", run, err)
		}
		d.State = deliveryState(posted, stopped, d.Failures)
		if settled != nil {
			d.SettledAt = *settled
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

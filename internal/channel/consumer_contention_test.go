package channel_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/testdb"
	"github.com/fuseone/agents/internal/trigger"
)

/*
Two workers on one ask, with the real opener and the Postgres ledger (NT-026).

Worker A claims the ask, passes every check, and is held inside its opening. Its lease
lapses, the person's binding is revoked or the agent paused, and worker B claims the same
ask and refuses it. Gates in the database decide which of the two outcomes lands first:
an opening held before it writes run_started, and every outcome held after it is written
until the other worker is visibly queued behind it. Whichever wins, the ask ends opened with
one run and nothing said, or refused once with no run, and the sweeps count what opened.

Built by the review of 15292b37, which found with it that a run recovered on the refusal
path was not counted.
*/

const (
	gateOpening = 2601 // held by an opening before its run_started row is inserted
	gateOutcome = 2602 // held by an outcome after its idem_outcomes row is inserted
)

type contendedAgent struct {
	agent           domain.AgentSummary
	paused, revoked atomic.Bool
}

func (f *contendedAgent) Versions(context.Context, domain.AgentID) ([]domain.AgentSummary, error) {
	return []domain.AgentSummary{f.agent}, nil
}

func (f *contendedAgent) IsPaused(context.Context, domain.AgentID) (bool, error) {
	return f.paused.Load(), nil
}

func (f *contendedAgent) binding(context.Context, string, string, string) (domain.UserID, bool, error) {
	return "usr_ana", !f.revoked.Load(), nil
}

// contendingWorker is one worker of its own, named so the observer can tell who waits on
// whom, at the isolation the database defaults to.
func contendingWorker(t *testing.T, base *pgxpool.Pool, isolation, name string, agent *contendedAgent, replies *answerSpy) *channel.Consumer {
	t.Helper()
	config := base.Config()
	config.ConnConfig.RuntimeParams["application_name"] = name
	config.ConnConfig.RuntimeParams["default_transaction_isolation"] = isolation
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatalf("connect %s: %v", name, err)
	}
	t.Cleanup(pool.Close)
	store := ledger.NewPostgres(pool)
	opener := trigger.NewOpener(store, agent, engine.SystemClock{}).WithPauses(agent)
	parts := &consumerParts{
		published: []domain.AgentSummary{agent.agent}, willing: true,
		asker: askerHolding(domain.RoleAuthor, agent.agent.Scope),
	}
	return channel.NewConsumer(channel.NewInbox(pool), name, nil).
		With(&conversationStub{scope: agent.agent.Scope}, parts, parts, &subjectStub{},
			channel.FromTrigger(opener), replies).
		Binding(agent.binding).WithDirectory(parts).WithKeys(store)
}

type swept struct {
	opened int
	err    error
}

func sweepInBackground(ctx context.Context, c *channel.Consumer) <-chan swept {
	done := make(chan swept, 1)
	go func() {
		n, err := c.Sweep(ctx, time.Minute, 1)
		done <- swept{n, err}
	}()
	return done
}

// waitBehind returns once name waits on blocker, and fails if name finished instead.
func waitBehind(t *testing.T, ctx context.Context, observer *pgxpool.Conn, name, blocker string, done <-chan swept) {
	t.Helper()
	for {
		var waiting bool
		err := observer.QueryRow(ctx, `
			select exists(
				select from pg_stat_activity w
				join pg_stat_activity b on b.pid = any(pg_blocking_pids(w.pid))
				where w.datname = current_database()
				  and w.application_name = $1 and b.application_name = $2)`, name, blocker).Scan(&waiting)
		if err != nil {
			t.Fatalf("watch %s: %v", name, err)
		}
		if waiting {
			return
		}
		select {
		case got := <-done:
			t.Fatalf("%s finished before waiting on %s: opened %d, err %v", name, blocker, got.opened, got.err)
		case <-ctx.Done():
			t.Fatalf("%s never waited on %s: %v", name, blocker, ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestSweep_twoWorkersOnOneAsk_endOpenedOrRefusedNeverBoth(t *testing.T) {
	pool := testdb.Isolated(t)
	if _, err := pool.Exec(t.Context(), `
		create function contention_gate() returns trigger language plpgsql as $$
		begin perform pg_advisory_xact_lock(tg_argv[0]::bigint); return new; end; $$;
		create trigger aaa_contention_gate before insert on run_steps
			for each row execute function contention_gate('2601'); -- gateOpening
		create trigger contention_outcome_gate after insert on idem_outcomes
			for each row execute function contention_gate('2602'); -- gateOutcome`); err != nil {
		t.Fatalf("install the gates: %v", err)
	}
	for _, isolation := range []string{"read committed", "repeatable read"} {
		for _, why := range []string{"unbound", "wont_start"} {
			for _, first := range []string{"opened", "closed"} {
				t.Run(isolation+"/"+why+"/"+first, func(t *testing.T) {
					contendOneAsk(t, pool, isolation, why, first)
				})
			}
		}
	}
}

func contendOneAsk(t *testing.T, pool *pgxpool.Pool, isolation, why, first string) {
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	observer, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("reserve the observer: %v", err)
	}
	defer observer.Release()
	defer func() { _, _ = observer.Exec(context.Background(), `select pg_advisory_unlock_all()`) }()
	run := func(stmt string, args ...any) {
		t.Helper()
		if _, err := observer.Exec(ctx, stmt, args...); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	run(`set application_name = 'observer'`)
	run(`select pg_advisory_lock($1)`, gateOutcome)
	if first == "closed" {
		run(`select pg_advisory_lock($1)`, gateOpening)
	}

	scope := domain.Scope{Company: "acme", Area: "ops"}
	agent := &contendedAgent{agent: domain.AgentSummary{
		ID: "triagem", VersionID: "v1", Latest: true, Name: "Triagem", Scope: scope,
	}}
	replies := &answerSpy{}
	a := contendingWorker(t, pool, isolation, "worker_a", agent, replies)
	b := contendingWorker(t, pool, isolation, "worker_b", agent, replies)
	arrival := channel.Arrival{
		Channel: "acme-slack", Conversation: "C1", EventID: t.Name(), ConnectionScope: scope,
		Message: "1786.1", AskedBy: "U9", Thread: "1786.1", Text: "<@U07BOT> triagem algo",
		Payload: []byte("{}"),
	}
	if fresh, err := channel.NewInbox(pool).Receive(ctx, arrival); !fresh || err != nil {
		t.Fatalf("receive: fresh %v, %v", fresh, err)
	}

	sweptA := sweepInBackground(ctx, a)
	waitBehind(t, ctx, observer, "worker_a", "observer", sweptA)
	run(`update channel_inbox set leased_until = now() - interval '1 second'
		where event_id = $1 and lease_owner = 'worker_a'`, arrival.EventID)
	agent.revoked.Store(why == "unbound")
	agent.paused.Store(why == "wont_start")
	sweptB := sweepInBackground(ctx, b)
	if first == "closed" {
		waitBehind(t, ctx, observer, "worker_b", "observer", sweptB)
		run(fmtUnlock(gateOpening))
		waitBehind(t, ctx, observer, "worker_a", "worker_b", sweptA)
	} else {
		waitBehind(t, ctx, observer, "worker_b", "worker_a", sweptB)
	}
	run(fmtUnlock(gateOutcome))
	gotA, gotB := <-sweptA, <-sweptB
	if !errors.Is(gotA.err, channel.ErrNotClaimed) || gotB.err != nil {
		t.Fatalf("sweeps: A %v (want it to have lost the ask), B %v", gotA.err, gotB.err)
	}
	if _, err := b.Answer(ctx, time.Minute, 10); err != nil {
		t.Fatalf("answer: %v", err)
	}
	assertOneEnding(t, ctx, observer, arrival, endings{why: why, first: first, swept: gotA.opened + gotB.opened, said: len(replies.said)})
}

type endings struct {
	why, first  string
	swept, said int
}

func assertOneEnding(t *testing.T, ctx context.Context, observer *pgxpool.Conn, arrival channel.Arrival, want endings) {
	t.Helper()
	var outcome, status, reason, run string
	var started, attempts int
	var due bool
	err := observer.QueryRow(ctx, `
		select o.outcome, i.status, i.reason, coalesce(i.run_id, ''), i.claim_attempts, i.answer_due,
		       (select count(*) from run_steps where kind = 'run_started' and idem_key = o.idem_key)
		from channel_inbox i join idem_outcomes o on o.idem_key = $2
		where i.event_id = $1`, arrival.EventID, channel.AskKey(arrival)).
		Scan(&outcome, &status, &reason, &run, &attempts, &due, &started)
	if err != nil {
		t.Fatalf("read the ending: %v", err)
	}
	if want.swept != started {
		t.Errorf("the sweeps counted %d openings for %d runs started", want.swept, started)
	}
	if attempts != 2 || outcome != want.first {
		t.Errorf("outcome %s after %d claims, want %s after two", outcome, attempts, want.first)
	}
	if want.first == "opened" {
		if status != "opened" || run == "" || !due || started != 1 || want.said != 0 {
			t.Errorf("opened: inbox %s run %q due %v, %d started, %d said", status, run, due, started, want.said)
		}
		return
	}
	if status != "refused" || reason != want.why || run != "" || due || started != 0 || want.said != 1 {
		t.Errorf("refused: inbox %s/%s run %q due %v, %d started, %d said", status, reason, run, due, started, want.said)
	}
}

func fmtUnlock(gate int) string { return fmt.Sprintf("select pg_advisory_unlock(%d)", gate) }

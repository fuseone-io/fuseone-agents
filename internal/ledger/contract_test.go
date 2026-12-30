package ledger_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/mcpmetrics"
	"github.com/fuseone/agents/internal/testdb"
)

// One suite, both implementations.
//
// The in-memory ledger exists so tests are fast, not so they are easy. If it
// accepted anything Postgres rejects, every suite that used it would be
// certifying behaviour production does not have. These assertions run against
// both, and a divergence fails here rather than in an incident.

// Store is the surface the suite exercises. It is the union of what the engine
// and the API need.
type Store interface {
	engine.Ledger
	// Opening is a run's first step alone, the one every turn reads before resolving.
	Opening(ctx context.Context, runID domain.RunID) (domain.Step, error)
	// AppendIfHead seals a step only onto the head it was decided against.
	AppendIfHead(ctx context.Context, head domain.StepRef, s domain.Step) (domain.Step, error)
	Runs(ctx context.Context) ([]domain.RunID, error)
	Verify(ctx context.Context, runID domain.RunID) error
	Claim(ctx context.Context, owner string, lease time.Duration) (domain.Claim, error)
	Renew(ctx context.Context, runID domain.RunID, epoch int64, lease time.Duration) error
	Release(ctx context.Context, runID domain.RunID, outcome domain.ClaimOutcome) error
	AppendIfLeaseAndHead(ctx context.Context, epoch int64, head domain.StepRef, s domain.Step) (domain.Step, error)
	Fence(ctx context.Context, runID domain.RunID, epoch int64, head domain.StepRef) error
	Stats(ctx context.Context, filter domain.RunFilter) (domain.RunStats, error)
	RuntimeHealth(ctx context.Context, filter domain.RunFilter) (domain.RuntimeHealth, error)
	ListRuns(ctx context.Context, filter domain.RunFilter, phase string, limit int) ([]domain.RunSummary, error)
	CostRollup(ctx context.Context, filter domain.RunFilter, groupBy string) ([]domain.CostBucket, error)
	AgentActivity(ctx context.Context, filter domain.RunFilter) ([]domain.AgentActivity, error)
	VersionAgreement(ctx context.Context, filter domain.RunFilter) ([]domain.VersionAgreement, error)
	VersionGateBlocks(ctx context.Context, filter domain.RunFilter) ([]domain.VersionGateBlocks, error)
	Throughput(ctx context.Context, filter domain.RunFilter) ([]domain.ThroughputBucket, error)
	Decisions(ctx context.Context, filter domain.RunFilter, limit int) ([]domain.RecordedDecision, error)
	WithheldTools(ctx context.Context, filter domain.RunFilter) ([]domain.WithheldTool, error)
	RunByIdemKey(ctx context.Context, key string) (domain.RunID, error)
	SpentSince(ctx context.Context, scope domain.Scope, since time.Time) (domain.Consumption, error)
	SimulationRuns(ctx context.Context, simulation string) ([]domain.RunID, error)
	Latest(ctx context.Context, agent domain.AgentID, version domain.VersionID) (string, bool, error)
	Batteries(ctx context.Context, agent domain.AgentID, version domain.VersionID, limit int) ([]string, error)
	LastBatteryAt(ctx context.Context, agent domain.AgentID, version domain.VersionID) (time.Time, bool, error)
	HasSimulation(ctx context.Context, agent domain.AgentID) (bool, error)
	Experiments(ctx context.Context, agent domain.AgentID, limit int) ([]domain.ExperimentListing, error)
	Agreement(ctx context.Context, since time.Time) ([]domain.Agreement, error)
	Simulations() ledger.SimulationQueue
	WorkItemCost(ctx context.Context, filter domain.RunFilter, ref domain.WorkItemRef) (domain.WorkItemCost, error)
	WorkItemTrail(ctx context.Context, filter domain.RunFilter, cost *domain.RunFilter,
		ref domain.WorkItemRef, page domain.WorkItemPage) (domain.WorkItemTrail, error)
	WorkItemMeasures(ctx context.Context, filter domain.RunFilter, cost *domain.RunFilter,
		window domain.WorkItemWindow) ([]domain.WorkItemWeek, error)
	StartsAndFinishes(ctx context.Context, runs []domain.RunSummary) (map[domain.RunID][]domain.Step, error)
	FinishedSince(ctx context.Context, after domain.FinishCursor, limit int) ([]domain.FinishedRun, error)
	EventCursor(ctx context.Context) (domain.FinishCursor, error)
	AdvanceEventCursor(ctx context.Context, to domain.FinishCursor) error
	EventDispatchBacklog(ctx context.Context) (domain.EventDispatchBacklog, error)
}

type factory struct {
	name string
	open func(t *testing.T) Store
}

func implementations(t *testing.T) []factory {
	t.Helper()

	impls := []factory{{
		name: "memory",
		open: func(*testing.T) Store { return ledger.NewMemory() },
	}}

	dsn := testdb.DSN(t)
	if dsn == "" {
		// Skipped rather than silently absent: a suite that quietly halves
		// itself on a laptop is how divergence gets to production.
		requireDatabase(t, dsn)
		t.Log("TEST_DATABASE_URL is unset; skipping the Postgres implementation")
		return impls
	}

	impls = append(impls, factory{
		name: "postgres",
		open: func(t *testing.T) Store { return openPostgres(t, dsn) },
	})
	return impls
}

func openPostgres(t *testing.T, dsn string) Store {
	t.Helper()
	ctx := context.Background()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := ledger.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// Each test gets a clean ledger; these tables are the whole state.
	if _, err := pool.Exec(ctx, `truncate run_steps, runs, run_work_items, work_item_aliases, run_work_item_origins, event_dispatch_cursor, run_openings, idem_outcomes`); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return ledger.NewPostgres(pool)
}

// run executes fn against every implementation, so a test is written once.
func run(t *testing.T, name string, fn func(t *testing.T, store Store)) {
	t.Helper()
	for _, impl := range implementations(t) {
		t.Run(fmt.Sprintf("%s/%s", impl.name, name), func(t *testing.T) {
			fn(t, impl.open(t))
		})
	}
}

/*
A grant above every company reads every company's runs.

The console asks with no company when the context is the whole installation,
and the scope that comes back from the grant is the installation itself. Read
literally it is a company nothing belongs to, so an administrator saw an empty
list and a healthy page — the in-memory store answered correctly the whole
time, which is how it survived being tested.
*/
func TestListRuns_scopedToTheInstallation_readsEveryCompany(t *testing.T) {
	run(t, "runs of every company are visible from the installation", func(t *testing.T, s Store) {
		ctx := context.Background()
		for _, one := range []struct {
			run   domain.RunID
			scope domain.Scope
		}{
			{"run-acme", domain.Scope{Company: "acme", Area: "cx"}},
			{"run-default", domain.Scope{Company: "default", Area: "platform"}},
		} {
			started := step(one.run, domain.StepRunStarted)
			started.Scope = one.scope
			mustAppend(t, s, started)
		}

		page, err := s.ListRuns(ctx, domain.RunFilter{
			Scopes: []domain.Scope{{Company: domain.Installation}},
		}, "", 50)
		if err != nil {
			t.Fatalf("ListRuns: %v", err)
		}
		if len(page) != 2 {
			t.Fatalf("ListRuns = %+v, want both companies", page)
		}
	})
}

func step(runID domain.RunID, kind domain.StepKind) domain.Step {
	return domain.Step{
		RunID:      runID,
		Kind:       kind,
		Scope:      domain.Scope{Company: "acme", Area: "cx"},
		AgentID:    "triage",
		VersionID:  "v3",
		OnBehalfOf: "ana",
		At:         time.Now(),
	}
}

func TestContract(t *testing.T) {
	run(t, "appended steps form a verifiable chain", func(t *testing.T, s Store) {
		ctx := context.Background()

		for _, k := range []domain.StepKind{
			domain.StepRunStarted, domain.StepPlanned,
			domain.StepGateDecided, domain.StepToolCalled,
		} {
			if _, err := s.Append(ctx, step("run-1", k)); err != nil {
				t.Fatalf("Append(%s): %v", k, err)
			}
		}

		if err := s.Verify(ctx, "run-1"); err != nil {
			t.Fatalf("Verify: %v", err)
		}
	})

	run(t, "a payload survives storage byte-for-byte as far as the hash is concerned",
		func(t *testing.T, s Store) {
			ctx := context.Background()

			// Written with keys out of alphabetical order and with whitespace.
			// A store that reorders or reformats JSON — jsonb does both — must
			// still return something that verifies.
			original := step("run-1", domain.StepGateDecided)
			original.Payload = []byte(`{ "zebra": 1, "alpha": "x", "middle": [3, 2, 1] }`)

			if _, err := s.Append(ctx, original); err != nil {
				t.Fatalf("Append: %v", err)
			}

			steps, err := s.Read(ctx, "run-1", domain.FirstSeq)
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			if err := domain.VerifyChain(steps); err != nil {
				t.Fatalf("chain broken after a storage round trip: %v", err)
			}
		})

	run(t, "the same idempotency key is refused a second time", func(t *testing.T, s Store) {
		ctx := context.Background()

		call := step("run-1", domain.StepToolCalled)
		call.IdemKey = "run-1:crm.refund:9f2a"

		if _, err := s.Append(ctx, call); err != nil {
			t.Fatalf("first Append: %v", err)
		}
		if _, err := s.Append(ctx, call); !errors.Is(err, ledger.ErrIdemConflict) {
			t.Errorf("second Append = %v, want %v", err, ledger.ErrIdemConflict)
		}
	})

	run(t, "concurrent writers produce a contiguous chain with no gaps", func(t *testing.T, s Store) {
		ctx := context.Background()

		const writers = 16
		var wg sync.WaitGroup
		wg.Add(writers)
		for range writers {
			go func() {
				defer wg.Done()
				_, _ = s.Append(ctx, step("run-1", domain.StepPlanned))
			}()
		}
		wg.Wait()

		steps, err := s.Read(ctx, "run-1", domain.FirstSeq)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if len(steps) != writers {
			t.Fatalf("stored %d steps, want %d", len(steps), writers)
		}
		for i, st := range steps {
			if want := int64(i + 1); st.Seq != want {
				t.Fatalf("steps[%d].Seq = %d, want %d — gap or duplicate", i, st.Seq, want)
			}
		}
		if err := domain.VerifyChain(steps); err != nil {
			t.Errorf("VerifyChain after concurrent append: %v", err)
		}
	})

	run(t, "reading from mid-chain returns only the remainder", func(t *testing.T, s Store) {
		ctx := context.Background()
		for range 5 {
			if _, err := s.Append(ctx, step("run-1", domain.StepPlanned)); err != nil {
				t.Fatalf("Append: %v", err)
			}
		}

		steps, err := s.Read(ctx, "run-1", 4)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if len(steps) != 2 || steps[0].Seq != 4 {
			t.Errorf("got %d steps starting at %d, want 2 starting at 4", len(steps), steps[0].Seq)
		}
	})

	run(t, "an unknown run is reported as not found", func(t *testing.T, s Store) {
		if _, err := s.Read(context.Background(), "nope", domain.FirstSeq); !errors.Is(err, ledger.ErrNotFound) {
			t.Errorf("Read = %v, want %v", err, ledger.ErrNotFound)
		}
	})

	run(t, "runs are listed newest first", func(t *testing.T, s Store) {
		ctx := context.Background()

		older := step("run-old", domain.StepRunStarted)
		older.At = time.Now().Add(-time.Hour)
		newer := step("run-new", domain.StepRunStarted)

		for _, st := range []domain.Step{older, newer} {
			if _, err := s.Append(ctx, st); err != nil {
				t.Fatalf("Append: %v", err)
			}
		}

		ids, err := s.Runs(ctx)
		if err != nil {
			t.Fatalf("Runs: %v", err)
		}
		if len(ids) != 2 || ids[0] != "run-new" {
			t.Errorf("Runs = %v, want run-new first", ids)
		}
	})

	// The projection is an optimisation, and an optimisation that disagrees
	// with the ledger is worse than no optimisation. Whatever a store reports
	// must equal what a fold of its own steps produces.
	run(t, "the store agrees with a fold of its own ledger", func(t *testing.T, s Store) {
		ctx := context.Background()

		reserve := step("run-1", domain.StepBudgetReserved)
		reserve.Payload = []byte(`{"micros":50000}`)
		returned := step("run-1", domain.StepToolReturned)
		returned.Labels = domain.NewLabels(domain.LabelUntrusted)
		returned.Cost = domain.Cost{InputTokens: 1200, Micros: 9_000}

		for _, st := range []domain.Step{
			step("run-1", domain.StepRunStarted),
			step("run-1", domain.StepPlanned),
			reserve,
			step("run-1", domain.StepToolCalled),
			returned,
		} {
			if _, err := s.Append(ctx, st); err != nil {
				t.Fatalf("Append(%s): %v", st.Kind, err)
			}
		}

		steps, err := s.Read(ctx, "run-1", domain.FirstSeq)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		state, err := engine.Fold(steps)
		if err != nil {
			t.Fatalf("Fold: %v", err)
		}

		if state.Phase != engine.PhaseRunning {
			t.Errorf("Phase = %v, want running", state.Phase)
		}
		if state.Reserved.Micros != 50_000 {
			t.Errorf("Reserved.Micros = %d, want 50000", state.Reserved.Micros)
		}
		if !state.Labels.Has(domain.LabelUntrusted) {
			t.Errorf("Labels = %v, want the untrusted label to have propagated", state.Labels)
		}
		if state.Spent.ToolCalls != 1 {
			t.Errorf("ToolCalls = %d, want 1", state.Spent.ToolCalls)
		}
	})
}

// The work queue. A worker pool is only safe if two workers cannot hold the
// same run, and only useful if a worker that dies releases what it held.
func TestQueueContract(t *testing.T) {
	const lease = time.Minute

	// openRun leaves a run in a claimable phase.
	openRun := func(t *testing.T, s Store, id domain.RunID) {
		t.Helper()
		if _, err := s.Append(context.Background(), step(id, domain.StepRunStarted)); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}

	run(t, "an empty queue reports no work rather than failing", func(t *testing.T, s Store) {
		_, err := s.Claim(context.Background(), "w1", lease)
		if !errors.Is(err, domain.ErrNoClaimableRun) {
			t.Errorf("Claim = %v, want %v", err, domain.ErrNoClaimableRun)
		}
	})

	run(t, "a claimed run is not handed to a second worker", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		first, err := s.Claim(ctx, "w1", lease)
		if err != nil {
			t.Fatalf("first Claim: %v", err)
		}
		if first.RunID != "run-1" {
			t.Fatalf("claimed %q, want run-1", first.RunID)
		}

		// Two workers advancing the same run would duplicate every turn.
		if _, err := s.Claim(ctx, "w2", lease); !errors.Is(err, domain.ErrNoClaimableRun) {
			t.Errorf("second Claim = %v, want %v", err, domain.ErrNoClaimableRun)
		}
	})

	run(t, "a released run is claimable again", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		held, err := s.Claim(ctx, "w1", lease)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		if err := s.Release(ctx, "run-1", domain.ClaimOutcome{Epoch: held.Epoch}); err != nil {
			t.Fatalf("Release: %v", err)
		}
		if _, err := s.Claim(ctx, "w2", lease); err != nil {
			t.Errorf("Claim after release = %v, want a claim", err)
		}
	})

	run(t, "an expired holder can neither release nor renew the successor's lease", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		// A negative lease is already expired: the suspended worker that
		// wakes up late, in two lines.
		old, err := s.Claim(ctx, "w1", -time.Second)
		if err != nil {
			t.Fatalf("expired Claim: %v", err)
		}
		next, err := s.Claim(ctx, "w2", lease)
		if err != nil {
			t.Fatalf("successor Claim: %v", err)
		}
		if next.Epoch <= old.Epoch {
			t.Fatalf("epochs = %d then %d, want every claim to advance the fence", old.Epoch, next.Epoch)
		}

		if err := s.Release(ctx, "run-1", domain.ClaimOutcome{Epoch: old.Epoch}); !errors.Is(err, domain.ErrLeaseLost) {
			t.Fatalf("stale Release = %v, want %v", err, domain.ErrLeaseLost)
		}
		if err := s.Renew(ctx, "run-1", old.Epoch, lease); !errors.Is(err, domain.ErrLeaseLost) {
			t.Fatalf("stale Renew = %v, want %v", err, domain.ErrLeaseLost)
		}
		// The successor's lease survived both attempts.
		if _, err := s.Claim(ctx, "w3", lease); !errors.Is(err, domain.ErrNoClaimableRun) {
			t.Fatalf("third Claim = %v, want the successor still holding", err)
		}

		if err := s.Renew(ctx, "run-1", next.Epoch, lease); err != nil {
			t.Fatalf("holder Renew: %v", err)
		}
		if err := s.Release(ctx, "run-1", domain.ClaimOutcome{Epoch: next.Epoch}); err != nil {
			t.Fatalf("holder Release: %v", err)
		}
	})

	run(t, "a stale epoch cannot append even when the head is unchanged", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		old, err := s.Claim(ctx, "w1", -time.Second)
		if err != nil {
			t.Fatalf("expired Claim: %v", err)
		}
		next, err := s.Claim(ctx, "w2", lease)
		if err != nil {
			t.Fatalf("successor Claim: %v", err)
		}

		// The successor has written nothing yet, so the head is exactly where
		// the suspended worker left it — the one case a head check alone lets
		// through. The lease epoch is what refuses it.
		head := domain.StepRef{Seq: 1, Kind: domain.StepRunStarted}
		stale := step("run-1", domain.StepPlanned)
		if _, err := s.AppendIfLeaseAndHead(ctx, old.Epoch, head, stale); !errors.Is(err, domain.ErrLeaseLost) {
			t.Fatalf("stale append = %v, want %v", err, domain.ErrLeaseLost)
		}

		// The holder writes through the same gate.
		if _, err := s.AppendIfLeaseAndHead(ctx, next.Epoch, head, step("run-1", domain.StepPlanned)); err != nil {
			t.Fatalf("holder append: %v", err)
		}
		steps, err := s.Read(ctx, "run-1", domain.FirstSeq)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if len(steps) != 2 {
			t.Fatalf("ledger has %d steps, want 2: the stale append must not land", len(steps))
		}
	})

	run(t, "a zero head fences the append on the lease alone", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		old, err := s.Claim(ctx, "w1", -time.Second)
		if err != nil {
			t.Fatalf("expired Claim: %v", err)
		}
		next, err := s.Claim(ctx, "w2", lease)
		if err != nil {
			t.Fatalf("successor Claim: %v", err)
		}

		// A caller that does not track the head — parking, the compensation
		// record — still needs the lease fence.
		if _, err := s.AppendIfLeaseAndHead(ctx, old.Epoch, domain.StepRef{}, step("run-1", domain.StepParked)); !errors.Is(err, domain.ErrLeaseLost) {
			t.Fatalf("stale lease-only append = %v, want %v", err, domain.ErrLeaseLost)
		}
		if _, err := s.AppendIfLeaseAndHead(ctx, next.Epoch, domain.StepRef{}, step("run-1", domain.StepPlanned)); err != nil {
			t.Fatalf("holder lease-only append: %v", err)
		}
	})

	run(t, "the fence answers before an effect leaves the process", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		old, err := s.Claim(ctx, "w1", -time.Second)
		if err != nil {
			t.Fatalf("expired Claim: %v", err)
		}
		next, err := s.Claim(ctx, "w2", lease)
		if err != nil {
			t.Fatalf("successor Claim: %v", err)
		}

		head := domain.StepRef{Seq: 1, Kind: domain.StepRunStarted}
		if err := s.Fence(ctx, "run-1", old.Epoch, head); !errors.Is(err, domain.ErrLeaseLost) {
			t.Fatalf("stale Fence = %v, want %v", err, domain.ErrLeaseLost)
		}
		if err := s.Fence(ctx, "run-1", next.Epoch, head); err != nil {
			t.Fatalf("holder Fence = %v, want the holder cleared to act", err)
		}
		if err := s.Fence(ctx, "run-1", next.Epoch, domain.StepRef{Seq: 7, Kind: domain.StepPlanned}); !errors.Is(err, domain.ErrHeadMoved) {
			t.Fatalf("moved-head Fence = %v, want %v", err, domain.ErrHeadMoved)
		}
		if err := s.Fence(ctx, "run-1", next.Epoch, domain.StepRef{}); err != nil {
			t.Fatalf("zero-head Fence = %v, want the lease alone to clear it", err)
		}
	})

	run(t, "an expired or released lease fails the fence, the append and the renewal before any successor", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		// Expired, and nobody has claimed since: the epoch is still this
		// worker's. Past leased_until, exclusivity can no longer be proven —
		// a successor may claim at any instant — so an unchanged number must
		// not read as a licence to act.
		old, err := s.Claim(ctx, "w1", -time.Second)
		if err != nil {
			t.Fatalf("expired Claim: %v", err)
		}
		head := domain.StepRef{Seq: 1, Kind: domain.StepRunStarted}
		if err := s.Fence(ctx, "run-1", old.Epoch, head); !errors.Is(err, domain.ErrLeaseLost) {
			t.Fatalf("expired Fence = %v, want %v", err, domain.ErrLeaseLost)
		}
		if _, err := s.AppendIfLeaseAndHead(ctx, old.Epoch, domain.StepRef{}, step("run-1", domain.StepPlanned)); !errors.Is(err, domain.ErrLeaseLost) {
			t.Fatalf("expired append = %v, want %v", err, domain.ErrLeaseLost)
		}
		if err := s.Renew(ctx, "run-1", old.Epoch, lease); !errors.Is(err, domain.ErrLeaseLost) {
			t.Fatalf("expired Renew = %v, want %v — a dead lease is not resurrected", err, domain.ErrLeaseLost)
		}

		// Released: the lease ended on this worker's own say-so, and the
		// epoch alone must not let it keep acting afterwards.
		next, err := s.Claim(ctx, "w2", lease)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		if err := s.Release(ctx, "run-1", domain.ClaimOutcome{Epoch: next.Epoch}); err != nil {
			t.Fatalf("Release: %v", err)
		}
		if err := s.Fence(ctx, "run-1", next.Epoch, head); !errors.Is(err, domain.ErrLeaseLost) {
			t.Fatalf("released Fence = %v, want %v", err, domain.ErrLeaseLost)
		}
		if _, err := s.AppendIfLeaseAndHead(ctx, next.Epoch, domain.StepRef{}, step("run-1", domain.StepPlanned)); !errors.Is(err, domain.ErrLeaseLost) {
			t.Fatalf("released append = %v, want %v", err, domain.ErrLeaseLost)
		}
	})

	run(t, "an expired holder cannot release either — not even to park", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		// Suspended past its deadline, epoch still unchanged: the holder wakes
		// and tries to hand in its outcome. Past the edge the outcome is
		// unproven — a Parked here would stop a run a successor may already
		// be advancing.
		old, err := s.Claim(ctx, "w1", -time.Second)
		if err != nil {
			t.Fatalf("expired Claim: %v", err)
		}
		late := domain.ClaimOutcome{Epoch: old.Epoch, Err: errors.New("woke up late"), Parked: true}
		if err := s.Release(ctx, "run-1", late); !errors.Is(err, domain.ErrLeaseLost) {
			t.Fatalf("expired Release = %v, want %v", err, domain.ErrLeaseLost)
		}
		// The refused release left no mark: the run is free and unparked.
		next, err := s.Claim(ctx, "w2", lease)
		if err != nil {
			t.Fatalf("Claim after the refused release = %v, want the run free", err)
		}
		if next.Attempts != 0 {
			t.Errorf("attempts = %d, want 0: the refused release must not count", next.Attempts)
		}
	})

	run(t, "a release lands once: repeating it with the same epoch is refused", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		held, err := s.Claim(ctx, "w1", lease)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		if err := s.Release(ctx, "run-1", domain.ClaimOutcome{Epoch: held.Epoch}); err != nil {
			t.Fatalf("Release: %v", err)
		}
		// The lease ended with the first release. A repeat would count the same
		// failure twice and overwrite whatever supervision wrote since.
		again := domain.ClaimOutcome{Epoch: held.Epoch, Err: errors.New("stale retry")}
		if err := s.Release(ctx, "run-1", again); !errors.Is(err, domain.ErrLeaseLost) {
			t.Fatalf("second Release = %v, want %v", err, domain.ErrLeaseLost)
		}
		next, err := s.Claim(ctx, "w2", lease)
		if err != nil {
			t.Fatalf("Claim after release: %v", err)
		}
		if next.Attempts != 0 {
			t.Errorf("attempts = %d, want 0: the refused repeat must not count a failure", next.Attempts)
		}
	})

	run(t, "the claim carries what the worker needs to advance", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		c, err := s.Claim(ctx, "w1", lease)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		// A worker holds no memory of a run between turns, so everything it
		// needs to resolve the spec has to come back with the claim.
		if c.AgentID != "triage" || c.VersionID != "v3" || c.Scope.Company != "acme" {
			t.Errorf("claim = %+v, want agent triage@v3 in acme", c)
		}
	})

	run(t, "consecutive failures accumulate and progress resets them", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		for want := range 2 {
			c, err := s.Claim(ctx, "w1", lease)
			if err != nil {
				t.Fatalf("Claim %d: %v", want, err)
			}
			if c.Attempts != want {
				t.Fatalf("Attempts = %d on claim %d, want %d", c.Attempts, want, want)
			}
			boom := domain.ClaimOutcome{Err: errors.New("upstream refused"), Epoch: c.Epoch}
			if err := s.Release(ctx, "run-1", boom); err != nil {
				t.Fatalf("Release: %v", err)
			}
		}

		// A turn that makes progress clears the count: the threshold measures
		// consecutive failures, not failures ever.
		fine, err := s.Claim(ctx, "w1", lease)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		if err := s.Release(ctx, "run-1", domain.ClaimOutcome{Epoch: fine.Epoch}); err != nil {
			t.Fatalf("Release: %v", err)
		}
		c, err := s.Claim(ctx, "w1", lease)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		if c.Attempts != 0 {
			t.Errorf("Attempts = %d after a successful turn, want 0", c.Attempts)
		}
	})

	run(t, "a backoff keeps the run out of the queue until it is due", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		c, err := s.Claim(ctx, "w1", lease)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		if err := s.Release(ctx, "run-1", domain.ClaimOutcome{
			Epoch:         c.Epoch,
			Err:           errors.New("upstream refused"),
			NextAttemptAt: time.Now().Add(time.Hour),
		}); err != nil {
			t.Fatalf("Release: %v", err)
		}

		if _, err := s.Claim(ctx, "w1", lease); !errors.Is(err, domain.ErrNoClaimableRun) {
			t.Errorf("Claim during backoff = %v, want %v", err, domain.ErrNoClaimableRun)
		}
	})

	run(t, "a provider failure in backoff is visible before the run parks", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		c, err := s.Claim(ctx, "w1", lease)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		since := time.Now().Add(-time.Minute)
		if err := s.Release(ctx, "run-1", domain.ClaimOutcome{
			Epoch:         c.Epoch,
			Err:           errors.New("provider overloaded"),
			NextAttemptAt: time.Now().Add(time.Hour),
			Failure: &domain.FailureSummary{
				Code:      "model_provider_overloaded",
				Provider:  "anthropic",
				Status:    529,
				RequestID: "req_backoff",
				Retryable: true,
			},
		}); err != nil {
			t.Fatalf("Release: %v", err)
		}

		health, err := s.RuntimeHealth(ctx, domain.RunFilter{Since: since})
		if err != nil {
			t.Fatalf("RuntimeHealth: %v", err)
		}
		if health.Queue.BackingOff != 1 {
			t.Fatalf("backingOff = %d, want the failed run waiting for retry", health.Queue.BackingOff)
		}
		if len(health.Failures) != 1 {
			t.Fatalf("failures = %+v, want one provider bucket", health.Failures)
		}
		got := health.Failures[0]
		if got.Code != "model_provider_overloaded" || got.Provider != "anthropic" ||
			got.Status != 529 || got.Runs != 1 || !got.Retryable {
			t.Errorf("failure bucket = %+v, want the backoff provider failure", got)
		}
	})

	run(t, "a parked run stays out of the queue until a human acts", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		c, err := s.Claim(ctx, "w1", lease)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		if err := s.Release(ctx, "run-1", domain.ClaimOutcome{
			Epoch: c.Epoch, Err: errors.New("gave up"), Parked: true,
		}); err != nil {
			t.Fatalf("Release: %v", err)
		}

		// Parking exists because retrying will not help. A worker that picked
		// it up anyway would turn the supervision policy into an infinite loop.
		if _, err := s.Claim(ctx, "w1", lease); !errors.Is(err, domain.ErrNoClaimableRun) {
			t.Errorf("Claim on a parked run = %v, want %v", err, domain.ErrNoClaimableRun)
		}
	})

	run(t, "a step appended to a parked run returns it to the queue", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		c, err := s.Claim(ctx, "w1", lease)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		if err := s.Release(ctx, "run-1", domain.ClaimOutcome{
			Epoch: c.Epoch, Err: errors.New("gave up"), Parked: true,
		}); err != nil {
			t.Fatalf("Release: %v", err)
		}

		// Parking waits for a person, and this is a person acting. A store
		// that kept refusing the run would strand every abandonment and every
		// resumed approval on a run the supervisor had given up on.
		if _, err := s.Append(ctx, domain.Step{
			RunID: "run-1", Kind: domain.StepAbandoned,
			Scope: domain.Scope{Company: "acme", Area: "cx"}, AgentID: "triage",
			At:      time.Now(),
			Payload: []byte(`{"by":"ana","reason":"over","compensate":true}`),
		}); err != nil {
			t.Fatalf("Append: %v", err)
		}

		if _, err := s.Claim(ctx, "w1", lease); err != nil {
			t.Errorf("Claim after the abandonment = %v, want the run back", err)
		}
	})

	run(t, "a resumed run is claimable again", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		c, err := s.Claim(ctx, "w1", lease)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		if err := s.Release(ctx, "run-1", domain.ClaimOutcome{
			Epoch: c.Epoch, Err: errors.New("budget exhausted"), Parked: true,
		}); err != nil {
			t.Fatalf("Release: %v", err)
		}
		if _, err := s.Append(ctx, domain.Step{
			RunID: "run-1", Kind: domain.StepResumed,
			Scope: domain.Scope{Company: "acme", Area: "cx"}, AgentID: "triage",
			At: time.Now(), Payload: []byte(`{"by":"ana","note":"teto erguido"}`),
		}); err != nil {
			t.Fatalf("Append: %v", err)
		}

		// The claim that makes parking a pause rather than an ending.
		claim, err := s.Claim(ctx, "w1", lease)
		if err != nil {
			t.Fatalf("Claim after the resume = %v, want the run back", err)
		}
		if claim.RunID != "run-1" {
			t.Errorf("claimed %q, want run-1", claim.RunID)
		}
	})

	run(t, "an expired lease returns the run to the queue", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		// A worker that dies never releases. Nothing may depend on it doing so.
		if _, err := s.Claim(ctx, "w1", -time.Minute); err != nil {
			t.Fatalf("Claim: %v", err)
		}
		if _, err := s.Claim(ctx, "w2", lease); err != nil {
			t.Errorf("Claim after lease expiry = %v, want a claim", err)
		}
	})

	run(t, "a run awaiting a human is never claimed", func(t *testing.T, s Store) {
		ctx := context.Background()
		openRun(t, s, "run-1")

		req := step("run-1", domain.StepApprovalRequested)
		req.Payload = []byte(`{"tool":"crm.note","rule":"taint"}`)
		if _, err := s.Append(ctx, req); err != nil {
			t.Fatalf("Append: %v", err)
		}

		if _, err := s.Claim(ctx, "w1", lease); !errors.Is(err, domain.ErrNoClaimableRun) {
			t.Errorf("Claim = %v, want %v — a suspended run is not work", err, domain.ErrNoClaimableRun)
		}
	})
}

// --- aggregates ------------------------------------------------------------

// startedAt seeds a run that began at a known instant, so a duration is a
// fact rather than whatever the clock did during the test.
func startedAt(runID domain.RunID, at time.Time) domain.Step {
	st := step(runID, domain.StepRunStarted)
	st.At = at
	return st
}

func finishedAt(runID domain.RunID, at time.Time) domain.Step {
	st := step(runID, domain.StepRunFinished)
	st.At = at
	return st
}

func TestStatsContract(t *testing.T) {
	base := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)

	run(t, "an empty ledger reports nothing rather than failing", func(t *testing.T, s Store) {
		got, err := s.Stats(context.Background(), domain.RunFilter{})
		if err != nil {
			t.Fatalf("Stats: %v", err)
		}
		if got.Total != 0 || len(got.ByPhase) != 0 {
			t.Errorf("Stats = %+v, want an empty tally", got)
		}
	})

	run(t, "runs are counted by the phase they are in", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-a", base))
		mustAppend(t, s, finishedAt("run-a", base.Add(2*time.Minute)))
		mustAppend(t, s, startedAt("run-b", base))
		mustAppend(t, s, startedAt("run-c", base))
		mustAppend(t, s, step("run-c", domain.StepParked))

		got, err := s.Stats(ctx, domain.RunFilter{})
		if err != nil {
			t.Fatalf("Stats: %v", err)
		}
		if got.Total != 3 {
			t.Errorf("Total = %d, want 3", got.Total)
		}
		for phase, want := range map[string]int64{"finished": 1, "running": 1, "parked": 1} {
			if got.Count(phase) != want {
				t.Errorf("%s = %d, want %d (got %+v)", phase, got.Count(phase), want, got.ByPhase)
			}
		}
	})

	run(t, "the median covers runs that ended, and says how many", func(t *testing.T, s Store) {
		ctx := context.Background()

		for i, minutes := range []int{1, 3, 11} {
			id := domain.RunID(fmt.Sprintf("run-%d", i))
			mustAppend(t, s, startedAt(id, base))
			mustAppend(t, s, finishedAt(id, base.Add(time.Duration(minutes)*time.Minute)))
		}
		// Still running: it must not drag the median of what has finished.
		mustAppend(t, s, startedAt("run-open", base))

		got, err := s.Stats(ctx, domain.RunFilter{})
		if err != nil {
			t.Fatalf("Stats: %v", err)
		}
		if got.Ended != 3 {
			t.Fatalf("Ended = %d, want 3", got.Ended)
		}
		if want := int64(3 * 60 * 1000); got.MedianDurationMS != want {
			t.Errorf("MedianDurationMS = %d, want %d", got.MedianDurationMS, want)
		}
	})

	run(t, "a since bound excludes runs that started before it", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-old", base.Add(-48*time.Hour)))
		mustAppend(t, s, startedAt("run-new", base))

		got, err := s.Stats(ctx, domain.RunFilter{Since: base.Add(-time.Hour)})
		if err != nil {
			t.Fatalf("Stats: %v", err)
		}
		if got.Total != 1 {
			t.Errorf("Total = %d, want only the recent run", got.Total)
		}
	})

	run(t, "runtime health counts current work and recent terminal phases only", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-active-old", base.Add(-48*time.Hour)))

		mustAppend(t, s, startedAt("run-finished-old", base.Add(-48*time.Hour)))
		mustAppend(t, s, finishedAt("run-finished-old", base.Add(-47*time.Hour)))

		mustAppend(t, s, startedAt("run-finished-new", base.Add(-48*time.Hour)))
		mustAppend(t, s, finishedAt("run-finished-new", base))

		health, err := s.RuntimeHealth(ctx, domain.RunFilter{Since: base.Add(-time.Hour)})
		if err != nil {
			t.Fatalf("RuntimeHealth: %v", err)
		}
		if got := health.ByPhase["running"]; got != 1 {
			t.Errorf("running = %d, want old active work still counted", got)
		}
		if got := health.ByPhase["finished"]; got != 1 {
			t.Errorf("finished = %d, want only terminal work updated in the window", got)
		}
	})

	run(t, "runtime health groups recent tool failures by stable code", func(t *testing.T, s Store) {
		ctx := context.Background()

		for _, id := range []domain.RunID{"run-a", "run-b", "run-old"} {
			mustAppend(t, s, startedAt(id, base.Add(-2*time.Hour)))
		}
		fail := func(id domain.RunID, at time.Time, code string) {
			returned := step(id, domain.StepToolReturned)
			returned.At = at
			returned.Payload = mustJSON(t, domain.ToolReturnedPayload{
				Tool: "github.add_issue_comment", Failed: true, ErrorCode: code,
			})
			mustAppend(t, s, returned)
		}
		fail("run-a", base.Add(-30*time.Minute), "jira-prod.transition_ACME-4417")
		fail("run-b", base.Add(-20*time.Minute), "jira-prod.transition_ACME-4417")
		fail("run-b", base.Add(-10*time.Minute), mcpmetrics.CodePersonalCredentialMissing)
		fail("run-old", base.Add(-2*time.Hour), mcpmetrics.CodeToolError)

		health, err := s.RuntimeHealth(ctx, domain.RunFilter{Since: base.Add(-time.Hour)})
		if err != nil {
			t.Fatalf("RuntimeHealth: %v", err)
		}
		if len(health.ToolFailures) != 2 {
			t.Fatalf("tool failures = %+v, want two bounded buckets", health.ToolFailures)
		}
		got := health.ToolFailures[0]
		if got.Code != mcpmetrics.CodeOther || got.Calls != 2 || got.Runs != 2 {
			t.Errorf("dynamic bucket = %+v, want two calls in two runs as other", got)
		}
		got = health.ToolFailures[1]
		if got.Code != mcpmetrics.CodePersonalCredentialMissing || got.Calls != 1 || got.Runs != 1 {
			t.Errorf("credential bucket = %+v, want one missing credential call", got)
		}
	})

	run(t, "an even number of runs gives the same median in both stores", func(t *testing.T, s Store) {
		ctx := context.Background()

		// Every fixture had an odd count, so nobody noticed that one store
		// averaged the two middle values and the other took the lower one.
		// The same runs gave different medians depending on who answered.
		for i, minutes := range []int{1, 2, 3, 4} {
			id := domain.RunID(fmt.Sprintf("run-%d", i))
			mustAppend(t, s, startedAt(id, base))
			mustAppend(t, s, finishedAt(id, base.Add(time.Duration(minutes)*time.Minute)))
		}

		got, err := s.Stats(ctx, domain.RunFilter{})
		if err != nil {
			t.Fatalf("Stats: %v", err)
		}
		// A duration some run actually had, never the average of two.
		if want := int64(2 * 60 * 1000); got.MedianDurationMS != want {
			t.Errorf("MedianDurationMS = %d, want %d", got.MedianDurationMS, want)
		}
	})

	run(t, "an until bound excludes runs that started after it", func(t *testing.T, s Store) {
		ctx := context.Background()

		// The filter carried Until and only the list honoured it, so every
		// figure meant to compare one window against another — yesterday
		// against today — silently counted both.
		mustAppend(t, s, startedAt("run-yesterday", base.Add(-24*time.Hour)))
		mustAppend(t, s, startedAt("run-today", base))

		got, err := s.Stats(ctx, domain.RunFilter{
			Since: base.Add(-36 * time.Hour),
			Until: base.Add(-12 * time.Hour),
		})
		if err != nil {
			t.Fatalf("Stats: %v", err)
		}
		if got.Total != 1 {
			t.Errorf("Total = %d, want only the run inside the window", got.Total)
		}
	})

	run(t, "the slow tail is reported next to the median, over the same runs", func(t *testing.T, s Store) {
		ctx := context.Background()

		// A median alone says nothing about the runs people complain about.
		for i, minutes := range []int{1, 1, 1, 1, 1, 1, 1, 1, 1, 40} {
			id := domain.RunID(fmt.Sprintf("run-%d", i))
			mustAppend(t, s, startedAt(id, base))
			mustAppend(t, s, finishedAt(id, base.Add(time.Duration(minutes)*time.Minute)))
		}

		got, err := s.Stats(ctx, domain.RunFilter{})
		if err != nil {
			t.Fatalf("Stats: %v", err)
		}
		if got.MedianDurationMS != 60_000 {
			t.Errorf("MedianDurationMS = %d, want 60000", got.MedianDurationMS)
		}
		if want := int64(40 * 60 * 1000); got.P95DurationMS != want {
			t.Errorf("P95DurationMS = %d, want %d — the slow run is the point", got.P95DurationMS, want)
		}
	})

	run(t, "a scope bound counts only that area", func(t *testing.T, s Store) {
		ctx := context.Background()

		mine := startedAt("run-cx", base)
		theirs := startedAt("run-mkt", base)
		theirs.Scope = domain.Scope{Company: "acme", Area: "marketing"}

		mustAppend(t, s, mine)
		mustAppend(t, s, theirs)

		got, err := s.Stats(ctx, domain.RunFilter{Scope: domain.Scope{Company: "acme", Area: "cx"}})
		if err != nil {
			t.Fatalf("Stats: %v", err)
		}
		if got.Total != 1 {
			t.Errorf("Total = %d, want only the run in cx", got.Total)
		}
	})
}

func TestPostgresRelease_classifiedProviderFailureStoresOnlyStableCodeInLastError(t *testing.T) {
	dsn := testdb.DSN(t)
	requireDatabase(t, dsn)
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is unset; skipping the Postgres implementation")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := ledger.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := pool.Exec(ctx, `truncate run_steps, runs`); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	store := ledger.NewPostgres(pool)
	mustAppend(t, store, startedAt("run-1", time.Now()))
	held, err := store.Claim(ctx, "w1", time.Minute)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	if err := store.Release(ctx, "run-1", domain.ClaimOutcome{
		Epoch: held.Epoch,
		Err:   errors.New(`{"error":{"message":"Authorization header contained prompt text"}}`),
		Failure: &domain.FailureSummary{
			Code:      "model_auth_failed",
			Provider:  "anthropic",
			Status:    401,
			RequestID: "req_auth",
			Retryable: false,
		},
	}); err != nil {
		t.Fatalf("Release: %v", err)
	}

	var lastError string
	if err := pool.QueryRow(ctx, `select last_error from runs where run_id = 'run-1'`).Scan(&lastError); err != nil {
		t.Fatalf("read last_error: %v", err)
	}
	if lastError != "model_auth_failed" {
		t.Fatalf("last_error = %q, want the stable failure code", lastError)
	}
	if strings.Contains(lastError, "Authorization") || strings.Contains(lastError, "prompt text") {
		t.Fatalf("last_error kept provider text: %q", lastError)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func mustAppend(t *testing.T, s Store, st domain.Step) {
	t.Helper()
	if _, err := s.Append(context.Background(), st); err != nil {
		t.Fatalf("Append(%s): %v", st.Kind, err)
	}
}

// --- listing and rollup ----------------------------------------------------

func TestListContract(t *testing.T) {
	base := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)

	run(t, "a page carries what a list shows, without folding the ledger", func(t *testing.T, s Store) {
		ctx := context.Background()

		opened := startedAt("run-1", base)
		mustAppend(t, s, opened)

		priced := step("run-1", domain.StepPlanned)
		priced.At = base.Add(time.Second)
		priced.Cost = domain.Cost{InputTokens: 1200, OutputTokens: 90, CacheReadTokens: 400, Micros: 9_000}
		mustAppend(t, s, priced)
		mustAppend(t, s, finishedAt("run-1", base.Add(2*time.Minute)))

		page, err := s.ListRuns(ctx, domain.RunFilter{}, "", 50)
		if err != nil {
			t.Fatalf("ListRuns: %v", err)
		}
		if len(page) != 1 {
			t.Fatalf("ListRuns = %d runs, want 1", len(page))
		}

		got := page[0]
		if got.AgentID != opened.AgentID || got.Scope != opened.Scope {
			t.Errorf("identity = %s in %s, want %s in %s", got.AgentID, got.Scope, opened.AgentID, opened.Scope)
		}
		if got.Phase != "finished" || got.EndedAt.IsZero() {
			t.Errorf("phase = %q ended = %v, want a finished run with an end", got.Phase, got.EndedAt)
		}
		// The breakdown is the point: a total alone bills a run without
		// explaining it, and a cache read costs a fraction of an input token.
		if got.Cost.CacheReadTokens != 400 || got.Cost.InputTokens != 1200 || got.Cost.Micros != 9_000 {
			t.Errorf("cost = %+v, want the breakdown the steps carried", got.Cost)
		}
	})

	run(t, "the newest run comes first", func(t *testing.T, s Store) {
		mustAppend(t, s, startedAt("run-old", base.Add(-time.Hour)))
		mustAppend(t, s, startedAt("run-new", base))

		page, err := s.ListRuns(context.Background(), domain.RunFilter{}, "", 50)
		if err != nil {
			t.Fatalf("ListRuns: %v", err)
		}
		if len(page) != 2 || page[0].RunID != "run-new" {
			t.Errorf("ListRuns = %v, want run-new first", kindsOfPage(page))
		}
	})

	run(t, "the filter is applied where the whole set is, not on the page", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-open", base))
		mustAppend(t, s, startedAt("run-done", base))
		mustAppend(t, s, finishedAt("run-done", base.Add(time.Minute)))

		// A phase filter that ran after the page was cut would return one run
		// or none depending on how many rows the caller happened to ask for.
		page, err := s.ListRuns(ctx, domain.RunFilter{}, "finished", 1)
		if err != nil {
			t.Fatalf("ListRuns: %v", err)
		}
		if len(page) != 1 || page[0].RunID != "run-done" {
			t.Errorf("ListRuns = %v, want only the finished run", kindsOfPage(page))
		}
	})

	run(t, "a run waiting on a person carries what it is waiting for", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-1", base))
		asked := step("run-1", domain.StepApprovalRequested)
		asked.At = base.Add(time.Second)
		asked.Payload = []byte(`{"tool":"crm.note","rule":"taint","reason":"untrusted argument"}`)
		mustAppend(t, s, asked)

		page, err := s.ListRuns(ctx, domain.RunFilter{}, "awaiting_approval", 50)
		if err != nil {
			t.Fatalf("ListRuns: %v", err)
		}
		if len(page) != 1 || page[0].PendingApproval == nil {
			t.Fatalf("ListRuns = %v, want the suspended action denormalised", page)
		}
		if page[0].PendingApproval.Tool != "crm.note" {
			t.Errorf("pending tool = %q, want crm.note", page[0].PendingApproval.Tool)
		}
	})

	run(t, "a late effect reconciliation does not move the current run", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-1", base))
		asked := step("run-1", domain.StepApprovalRequested)
		asked.At = base.Add(time.Second)
		asked.Payload = mustJSON(t, domain.ApprovalRequestedPayload{
			Tool: "crm.note", Rule: "taint", Reason: "untrusted argument",
		})
		mustAppend(t, s, asked)
		reconciled := step("run-1", domain.StepEffectReconciled)
		reconciled.At = base.Add(2 * time.Second)
		reconciled.Payload = mustJSON(t, domain.EffectReconciledPayload{
			Tool: "gravitee.apim.accept_subscription", ForSeq: 2,
			ResultRef: "safe-result", ResultDigest: "sha256:safe-result",
		})
		mustAppend(t, s, reconciled)

		page, err := s.ListRuns(ctx, domain.RunFilter{}, "awaiting_approval", 50)
		if err != nil {
			t.Fatalf("ListRuns: %v", err)
		}
		if len(page) != 1 || page[0].PendingApproval == nil ||
			page[0].PendingApproval.Tool != "crm.note" {
			t.Fatalf("ListRuns = %v, want the current approval untouched", page)
		}
	})

	run(t, "a parked provider failure carries the stable failure summary", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-1", base.Add(-48*time.Hour)))
		parked := step("run-1", domain.StepParked)
		parked.At = base.Add(time.Second)
		parked.Payload = mustJSON(t, domain.ParkedPayload{
			Reason:   "model_provider_overloaded",
			Attempts: 5,
			Failure: &domain.FailureSummary{
				Code:      "model_provider_overloaded",
				Provider:  "anthropic",
				Status:    529,
				RequestID: "req_529",
				Retryable: true,
			},
		})
		mustAppend(t, s, parked)

		page, err := s.ListRuns(ctx, domain.RunFilter{}, "parked", 50)
		if err != nil {
			t.Fatalf("ListRuns: %v", err)
		}
		if len(page) != 1 || page[0].Failure == nil {
			t.Fatalf("ListRuns = %+v, want the typed provider failure", page)
		}
		got := page[0].Failure
		if got.Code != "model_provider_overloaded" || got.Provider != "anthropic" ||
			got.Status != 529 || got.RequestID != "req_529" || !got.Retryable {
			t.Errorf("failure = %+v, want what the parked step recorded", *got)
		}

		health, err := s.RuntimeHealth(ctx, domain.RunFilter{Since: base.Add(-time.Minute)})
		if err != nil {
			t.Fatalf("RuntimeHealth: %v", err)
		}
		if len(health.Failures) != 1 || health.Failures[0].Code != "model_provider_overloaded" ||
			health.Failures[0].Runs != 1 {
			t.Fatalf("RuntimeHealth failures = %+v, want one overload bucket", health.Failures)
		}
	})

	run(t, "cost sums by the dimension asked for", func(t *testing.T, s Store) {
		ctx := context.Background()

		for _, id := range []domain.RunID{"run-a", "run-b"} {
			mustAppend(t, s, startedAt(id, base))
			priced := step(id, domain.StepPlanned)
			priced.At = base.Add(time.Second)
			priced.Cost = domain.Cost{InputTokens: 100, Micros: 5_000}
			mustAppend(t, s, priced)
		}

		buckets, err := s.CostRollup(ctx, domain.RunFilter{Until: base.Add(time.Hour)}, "agent")
		if err != nil {
			t.Fatalf("CostRollup: %v", err)
		}
		if len(buckets) != 1 {
			t.Fatalf("CostRollup = %v, want one bucket; both runs share an agent", buckets)
		}
		if buckets[0].Runs != 2 || buckets[0].Cost.Micros != 10_000 {
			t.Errorf("bucket = %+v, want 2 runs totalling 10000 micros", buckets[0])
		}
		if buckets[0].Cost.InputTokens != 200 {
			t.Errorf("inputTokens = %d, want the breakdown summed too", buckets[0].Cost.InputTokens)
		}
	})

	run(t, "a rollup without an upper bound is refused", func(t *testing.T, s Store) {
		// A total that moves while somebody reads it is not a total. The bound
		// is what makes two people comparing the same figure see the same one.
		if _, err := s.CostRollup(context.Background(), domain.RunFilter{}, "agent"); err == nil {
			t.Error("CostRollup accepted a window with no end")
		}
	})

	run(t, "an unknown grouping is refused rather than guessed", func(t *testing.T, s Store) {
		// The dimension names a column, and a column name cannot be a bound
		// parameter — so the set is closed rather than whatever arrives.
		_, err := s.CostRollup(context.Background(),
			domain.RunFilter{Until: base}, "agent_id; drop table runs")
		if err == nil {
			t.Error("CostRollup accepted an arbitrary grouping")
		}
	})
}

func kindsOfPage(page []domain.RunSummary) []domain.RunID {
	out := make([]domain.RunID, len(page))
	for i, r := range page {
		out[i] = r.RunID
	}
	return out
}

// requireDatabase turns the skip into a failure where a skip would be a lie.
//
// These suites are the only place the in-memory ledger is checked against the
// real one, and they skip silently when TEST_DATABASE_URL is unset. That is
// right on a laptop and wrong in CI, where a mistyped variable would quietly
// halve the suite for as long as nobody noticed.
func requireDatabase(t *testing.T, dsn string) {
	t.Helper()
	if dsn == "" && os.Getenv("REQUIRE_DATABASE") != "" {
		t.Fatal("REQUIRE_DATABASE is set but TEST_DATABASE_URL is empty")
	}
}

func TestSearchContract(t *testing.T) {
	base := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)

	seed := func(t *testing.T, s Store) {
		t.Helper()
		mustAppend(t, s, startedAt("run-triage-8801", base))

		other := startedAt("run-leads-4410", base)
		other.AgentID = "lead-qualifier"
		mustAppend(t, s, other)
	}

	run(t, "a search matches the run identifier", func(t *testing.T, s Store) {
		seed(t, s)

		page, err := s.ListRuns(context.Background(), domain.RunFilter{Search: "8801"}, "", 50)
		if err != nil {
			t.Fatalf("ListRuns: %v", err)
		}
		if len(page) != 1 || page[0].RunID != "run-triage-8801" {
			t.Errorf("ListRuns = %v, want the run whose id matched", kindsOfPage(page))
		}
	})

	run(t, "a search matches the agent identifier", func(t *testing.T, s Store) {
		seed(t, s)

		page, err := s.ListRuns(context.Background(), domain.RunFilter{Search: "lead"}, "", 50)
		if err != nil {
			t.Fatalf("ListRuns: %v", err)
		}
		if len(page) != 1 || page[0].AgentID != "lead-qualifier" {
			t.Errorf("ListRuns = %v, want the run whose agent matched", kindsOfPage(page))
		}
	})

	run(t, "case does not decide whether something is found", func(t *testing.T, s Store) {
		seed(t, s)

		// Somebody typing a run id from a ticket should not have to match the
		// casing the platform happened to generate.
		page, err := s.ListRuns(context.Background(), domain.RunFilter{Search: "TRIAGE"}, "", 50)
		if err != nil {
			t.Fatalf("ListRuns: %v", err)
		}
		if len(page) != 1 {
			t.Errorf("ListRuns = %v, want a case-insensitive match", kindsOfPage(page))
		}
	})

	run(t, "a search that looks like SQL is a search", func(t *testing.T, s Store) {
		seed(t, s)

		page, err := s.ListRuns(context.Background(),
			domain.RunFilter{Search: "' or 1=1 --"}, "", 50)
		if err != nil {
			t.Fatalf("ListRuns: %v", err)
		}
		if len(page) != 0 {
			t.Errorf("ListRuns = %v, want nothing; the pattern is a bound parameter", kindsOfPage(page))
		}
	})
}

func TestAgentActivityContract(t *testing.T) {
	base := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)

	run(t, "an agent that never ran is absent rather than reported as idle", func(t *testing.T, s Store) {
		activity, err := s.AgentActivity(context.Background(), domain.RunFilter{})
		if err != nil {
			t.Fatalf("AgentActivity: %v", err)
		}
		if len(activity) != 0 {
			t.Errorf("AgentActivity = %v, want nothing; no runs exist", activity)
		}
	})

	run(t, "runs are counted, and the ones waiting on a person separately", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-a", base))
		mustAppend(t, s, finishedAt("run-a", base.Add(time.Minute)))
		mustAppend(t, s, startedAt("run-b", base))
		mustAppend(t, s, step("run-b", domain.StepParked))
		mustAppend(t, s, startedAt("run-c", base))

		activity, err := s.AgentActivity(ctx, domain.RunFilter{})
		if err != nil {
			t.Fatalf("AgentActivity: %v", err)
		}
		if len(activity) != 1 {
			t.Fatalf("AgentActivity = %d agents, want 1", len(activity))
		}

		got := activity[0]
		if got.Runs != 3 || got.Finished != 1 || got.Waiting != 1 {
			t.Errorf("activity = %+v, want 3 runs, 1 finished, 1 waiting", got)
		}
	})

	run(t, "the phase shown is the most recent run's", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-old", base.Add(-time.Hour)))
		mustAppend(t, s, finishedAt("run-old", base.Add(-time.Hour).Add(time.Minute)))
		mustAppend(t, s, startedAt("run-new", base))

		activity, err := s.AgentActivity(ctx, domain.RunFilter{})
		if err != nil {
			t.Fatalf("AgentActivity: %v", err)
		}
		// An agent whose last run is still going reads as running, even though
		// most of its history finished.
		if activity[0].LastPhase != "running" {
			t.Errorf("lastPhase = %q, want the newest run's phase", activity[0].LastPhase)
		}
	})

	run(t, "cost is summed per agent", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-a", base))
		priced := step("run-a", domain.StepPlanned)
		priced.At = base.Add(time.Second)
		priced.Cost = domain.Cost{Micros: 7_500}
		mustAppend(t, s, priced)

		activity, err := s.AgentActivity(ctx, domain.RunFilter{})
		if err != nil {
			t.Fatalf("AgentActivity: %v", err)
		}
		if activity[0].CostMicros != 7_500 {
			t.Errorf("cost = %d, want 7500 micros", activity[0].CostMicros)
		}
	})

	run(t, "a version bound counts only that published definition", func(t *testing.T, s Store) {
		ctx := context.Background()

		v3 := startedAt("run-v3", base)
		mustAppend(t, s, v3)
		mustAppend(t, s, finishedAt("run-v3", base.Add(time.Minute)))

		v2 := startedAt("run-v2", base.Add(time.Minute))
		v2.VersionID = "v2"
		mustAppend(t, s, v2)

		activity, err := s.AgentActivity(ctx, domain.RunFilter{
			AgentID: "triage", VersionID: "v3",
		})
		if err != nil {
			t.Fatalf("AgentActivity: %v", err)
		}
		if len(activity) != 1 || activity[0].Runs != 1 || activity[0].Finished != 1 {
			t.Errorf("activity = %+v, want only the finished v3 run", activity)
		}
	})

	run(t, "a scope bound counts only that area's runs", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-cx", base))
		elsewhere := startedAt("run-mkt", base)
		elsewhere.Scope = domain.Scope{Company: "acme", Area: "marketing"}
		elsewhere.AgentID = "lead-qualifier"
		mustAppend(t, s, elsewhere)

		activity, err := s.AgentActivity(ctx, domain.RunFilter{Scope: domain.Scope{Company: "acme", Area: "cx"}})
		if err != nil {
			t.Fatalf("AgentActivity: %v", err)
		}
		if len(activity) != 1 || activity[0].AgentID != "triage" {
			t.Errorf("AgentActivity = %v, want only the agent running in cx", activity)
		}
	})
}

func TestScopesContract(t *testing.T) {
	base := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)

	seed := func(t *testing.T, s Store) {
		t.Helper()
		mustAppend(t, s, startedAt("run-cx", base))

		marketing := startedAt("run-mkt", base)
		marketing.Scope = domain.Scope{Company: "acme", Area: "marketing"}
		mustAppend(t, s, marketing)

		other := startedAt("run-other", base)
		other.Scope = domain.Scope{Company: "outra", Area: "cx"}
		mustAppend(t, s, other)
	}

	run(t, "a listing narrowed to one area shows only it", func(t *testing.T, s Store) {
		seed(t, s)

		page, err := s.ListRuns(context.Background(), domain.RunFilter{
			Scopes: []domain.Scope{{Company: "acme", Area: "cx"}},
		}, "", 50)
		if err != nil {
			t.Fatalf("ListRuns: %v", err)
		}
		if len(page) != 1 || page[0].RunID != "run-cx" {
			t.Errorf("ListRuns = %v, want only the run in cx", kindsOfPage(page))
		}
	})

	run(t, "several scopes are matched as any of them", func(t *testing.T, s Store) {
		seed(t, s)

		// Somebody holding a permission in two areas sees both, and nothing
		// else — which is why this is a filter and not a post-read discard.
		page, err := s.ListRuns(context.Background(), domain.RunFilter{
			Scopes: []domain.Scope{
				{Company: "acme", Area: "cx"},
				{Company: "acme", Area: "marketing"},
			},
		}, "", 50)
		if err != nil {
			t.Fatalf("ListRuns: %v", err)
		}
		if len(page) != 2 {
			t.Errorf("ListRuns = %v, want both granted areas", kindsOfPage(page))
		}
	})

	run(t, "a company-wide scope covers its areas and stops at the company", func(t *testing.T, s Store) {
		seed(t, s)

		page, err := s.ListRuns(context.Background(), domain.RunFilter{
			Scopes: []domain.Scope{{Company: "acme"}},
		}, "", 50)
		if err != nil {
			t.Fatalf("ListRuns: %v", err)
		}
		if len(page) != 2 {
			t.Errorf("ListRuns = %v, want both areas of acme and nothing from outra", kindsOfPage(page))
		}
	})

	run(t, "cost and stats narrow the same way", func(t *testing.T, s Store) {
		ctx := context.Background()
		seed(t, s)
		only := domain.RunFilter{
			Scopes: []domain.Scope{{Company: "acme", Area: "cx"}},
			Until:  base.Add(time.Hour),
		}

		stats, err := s.Stats(ctx, only)
		if err != nil {
			t.Fatalf("Stats: %v", err)
		}
		if stats.Total != 1 {
			t.Errorf("Stats.Total = %d, want only the granted area", stats.Total)
		}

		buckets, err := s.CostRollup(ctx, only, "area")
		if err != nil {
			t.Fatalf("CostRollup: %v", err)
		}
		if len(buckets) != 1 || buckets[0].Key != "cx" {
			t.Errorf("CostRollup = %v, want only cx", buckets)
		}
	})
}

func TestSpentSinceContract(t *testing.T) {
	base := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)

	run(t, "only the window counts, because a ceiling covers a period", func(t *testing.T, s Store) {
		ctx := context.Background()

		old := startedAt("run-old", base.Add(-48*time.Hour))
		mustAppend(t, s, old)
		priced := step("run-old", domain.StepPlanned)
		priced.At = base.Add(-48 * time.Hour)
		priced.Cost = domain.Cost{Micros: 90_000}
		mustAppend(t, s, priced)

		mustAppend(t, s, startedAt("run-now", base))
		recent := step("run-now", domain.StepPlanned)
		recent.At = base
		recent.Cost = domain.Cost{Micros: 10_000}
		mustAppend(t, s, recent)

		spent, err := s.SpentSince(ctx, domain.Scope{Company: "acme", Area: "cx"}, base.Add(-time.Hour))
		if err != nil {
			t.Fatalf("SpentSince: %v", err)
		}
		// A monthly ceiling that counted last month's spend would cut off the
		// first run of every month.
		if spent.Micros != 10_000 {
			t.Errorf("Micros = %d, want only what was spent inside the window", spent.Micros)
		}
	})

	run(t, "only the scope counts", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-cx", base))
		mine := step("run-cx", domain.StepPlanned)
		mine.At = base
		mine.Cost = domain.Cost{Micros: 5_000}
		mustAppend(t, s, mine)

		elsewhere := startedAt("run-mkt", base)
		elsewhere.Scope = domain.Scope{Company: "acme", Area: "marketing"}
		mustAppend(t, s, elsewhere)
		theirs := step("run-mkt", domain.StepPlanned)
		theirs.At = base
		theirs.Scope = elsewhere.Scope
		theirs.Cost = domain.Cost{Micros: 70_000}
		mustAppend(t, s, theirs)

		spent, err := s.SpentSince(ctx, domain.Scope{Company: "acme", Area: "cx"}, base.Add(-time.Hour))
		if err != nil {
			t.Fatalf("SpentSince: %v", err)
		}
		if spent.Micros != 5_000 {
			t.Errorf("Micros = %d, want only this area's spend", spent.Micros)
		}
	})

	run(t, "a company-wide question sums its areas", func(t *testing.T, s Store) {
		ctx := context.Background()

		for _, area := range []domain.AreaID{"cx", "marketing"} {
			id := domain.RunID("run-" + area)
			opened := startedAt(id, base)
			opened.Scope = domain.Scope{Company: "acme", Area: area}
			mustAppend(t, s, opened)

			priced := step(id, domain.StepPlanned)
			priced.At = base
			priced.Scope = opened.Scope
			priced.Cost = domain.Cost{Micros: 20_000}
			mustAppend(t, s, priced)
		}

		spent, err := s.SpentSince(ctx, domain.Scope{Company: "acme"}, base.Add(-time.Hour))
		if err != nil {
			t.Fatalf("SpentSince: %v", err)
		}
		if spent.Micros != 40_000 {
			t.Errorf("Micros = %d, want both areas of the company", spent.Micros)
		}
	})
}

// Throughput answers what the overview asks: how the day is going, hour by
// hour, split by what became of each run. Aggregated in the store for the same
// reason the tallies are — reading every run into the process to bucket it
// makes the console's cost grow with the installation's history.

func TestThroughputContract(t *testing.T) {
	base := time.Date(2026, 8, 11, 9, 30, 0, 0, time.UTC)

	run(t, "buckets runs by the hour they started", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-a", base))
		mustAppend(t, s, startedAt("run-b", base.Add(20*time.Minute)))
		mustAppend(t, s, startedAt("run-c", base.Add(90*time.Minute)))

		got, err := s.Throughput(ctx, domain.RunFilter{Since: base.Add(-time.Hour)})
		if err != nil {
			t.Fatalf("Throughput: %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("buckets = %d, want 2 (got %+v)", len(got), got)
		}
		if !got[0].At.Equal(base.Truncate(time.Hour)) {
			t.Errorf("first bucket at %s, want the hour %s falls in", got[0].At, base)
		}
		if got[0].Total != 2 || got[1].Total != 1 {
			t.Errorf("totals = %d, %d; want 2, 1", got[0].Total, got[1].Total)
		}
	})

	run(t, "splits each hour by what became of the run", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-done", base))
		mustAppend(t, s, finishedAt("run-done", base.Add(time.Minute)))
		mustAppend(t, s, startedAt("run-open", base.Add(5*time.Minute)))

		got, err := s.Throughput(ctx, domain.RunFilter{Since: base.Add(-time.Hour)})
		if err != nil {
			t.Fatalf("Throughput: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("buckets = %d, want 1", len(got))
		}
		if got[0].ByPhase["finished"] != 1 || got[0].ByPhase["running"] != 1 {
			t.Errorf("byPhase = %v, want one finished and one running", got[0].ByPhase)
		}
	})

	run(t, "returns the hours in order, oldest first", func(t *testing.T, s Store) {
		ctx := context.Background()

		// Written newest first on purpose: a chart that trusted insertion
		// order would draw the day backwards.
		mustAppend(t, s, startedAt("run-late", base.Add(3*time.Hour)))
		mustAppend(t, s, startedAt("run-early", base))

		got, err := s.Throughput(ctx, domain.RunFilter{Since: base.Add(-time.Hour)})
		if err != nil {
			t.Fatalf("Throughput: %v", err)
		}
		if len(got) != 2 || !got[0].At.Before(got[1].At) {
			t.Fatalf("buckets = %+v, want oldest first", got)
		}
	})

	run(t, "reports what each hour cost and who ran in it", func(t *testing.T, s Store) {
		ctx := context.Background()

		// One request, one set of rows. A spend figure and a run count fetched
		// separately can disagree when a run finishes between the two.
		mustAppend(t, s, startedAt("run-a", base))
		mustAppend(t, s, finishedAt("run-a", base.Add(time.Minute)))

		got, err := s.Throughput(ctx, domain.RunFilter{})
		if err != nil {
			t.Fatalf("Throughput: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("buckets = %d, want 1", len(got))
		}
		if got[0].ByAgent["triage"] != 1 {
			t.Errorf("byAgent = %v, want one run for triage", got[0].ByAgent)
		}
		if got[0].Micros != 0 {
			t.Errorf("micros = %d, want 0 — nothing was spent", got[0].Micros)
		}
	})

	run(t, "honours the scope, like every other tally", func(t *testing.T, s Store) {
		ctx := context.Background()

		mine := startedAt("run-cx", base)
		theirs := startedAt("run-mkt", base)
		theirs.Scope = domain.Scope{Company: "acme", Area: "marketing"}
		mustAppend(t, s, mine)
		mustAppend(t, s, theirs)

		got, err := s.Throughput(ctx, domain.RunFilter{Scope: domain.Scope{Company: "acme", Area: "cx"}})
		if err != nil {
			t.Fatalf("Throughput: %v", err)
		}
		if len(got) != 1 || got[0].Total != 1 {
			t.Errorf("buckets = %+v, want only the run in cx", got)
		}
	})
}

// The feed of what the Gate decided is the console watching whether the
// installation's rules are doing anything at all.

func TestDecisionsContract(t *testing.T) {
	base := time.Date(2026, 8, 11, 9, 0, 0, 0, time.UTC)

	decided := func(id domain.RunID, seq int64, at time.Time, tool string, v domain.Verdict, rule string) domain.Step {
		st := step(id, domain.StepGateDecided)
		st.At = at
		st.Payload = mustJSON(t, domain.GateDecidedPayload{
			Tool: domain.ToolID(tool), Verdict: v, Rule: rule,
		})
		_ = seq
		return st
	}

	run(t, "reports the verdict, the rule and the run it belongs to", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-1", base))
		mustAppend(t, s, decided("run-1", 2, base.Add(time.Second), "crm.reply", domain.VerdictRequireApproval, "taint"))

		got, err := s.Decisions(ctx, domain.RunFilter{}, 10)
		if err != nil {
			t.Fatalf("Decisions: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("decisions = %d, want 1", len(got))
		}
		// Never "denied by policy": the feed names the rule, or the reader
		// cannot tell what to change.
		if got[0].Rule != "taint" || got[0].Verdict != domain.VerdictRequireApproval {
			t.Errorf("decision = %+v, want the taint escalation", got[0])
		}
		if got[0].RunID != "run-1" || got[0].Tool != "crm.reply" {
			t.Errorf("decision = %+v, want it to name its run and tool", got[0])
		}
	})

	run(t, "reads newest first, so the feed opens on what just happened", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-1", base))
		mustAppend(t, s, decided("run-1", 2, base.Add(time.Second), "crm.lookup", domain.VerdictAllow, "passed"))
		mustAppend(t, s, decided("run-1", 3, base.Add(2*time.Second), "crm.reply", domain.VerdictBlock, "capability"))

		got, err := s.Decisions(ctx, domain.RunFilter{}, 10)
		if err != nil {
			t.Fatalf("Decisions: %v", err)
		}
		if len(got) != 2 || got[0].Tool != "crm.reply" {
			t.Fatalf("decisions = %+v, want the newest first", got)
		}
	})

	run(t, "counts only steps that are decisions", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-1", base))
		mustAppend(t, s, decided("run-1", 2, base.Add(time.Second), "crm.lookup", domain.VerdictAllow, "passed"))

		got, err := s.Decisions(ctx, domain.RunFilter{}, 10)
		if err != nil {
			t.Fatalf("Decisions: %v", err)
		}
		if len(got) != 1 {
			t.Errorf("decisions = %d, want only the gate step", len(got))
		}
	})

	run(t, "shows only areas the filter reaches", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-cx", base))
		mustAppend(t, s, decided("run-cx", 2, base.Add(time.Second), "crm.lookup", domain.VerdictAllow, "passed"))

		theirs := startedAt("run-mkt", base)
		theirs.Scope = domain.Scope{Company: "acme", Area: "marketing"}
		mustAppend(t, s, theirs)
		their := decided("run-mkt", 2, base.Add(time.Second), "crm.lookup", domain.VerdictAllow, "passed")
		their.Scope = domain.Scope{Company: "acme", Area: "marketing"}
		mustAppend(t, s, their)

		got, err := s.Decisions(ctx, domain.RunFilter{Scope: domain.Scope{Company: "acme", Area: "cx"}}, 10)
		if err != nil {
			t.Fatalf("Decisions: %v", err)
		}
		if len(got) != 1 || got[0].RunID != "run-cx" {
			t.Errorf("decisions = %+v, want only the run in cx", got)
		}
	})

	run(t, "honours the limit, because a feed is not a page", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, startedAt("run-1", base))
		for i := range 5 {
			mustAppend(t, s, decided("run-1", int64(2+i),
				base.Add(time.Duration(i)*time.Second), "crm.lookup", domain.VerdictAllow, "passed"))
		}

		got, err := s.Decisions(ctx, domain.RunFilter{}, 3)
		if err != nil {
			t.Fatalf("Decisions: %v", err)
		}
		if len(got) != 3 {
			t.Errorf("decisions = %d, want 3", len(got))
		}
	})
}

// A caller that retries after a timeout has to reach the run it already
// started, not open a second one. The ledger already refuses the duplicate
// key; this is how the caller finds out which run holds it.

func TestRunByIdemKeyContract(t *testing.T) {
	base := time.Date(2026, 8, 11, 9, 0, 0, 0, time.UTC)

	run(t, "finds the run a key opened", func(t *testing.T, s Store) {
		ctx := context.Background()

		opened := startedAt("run-1", base)
		opened.IdemKey = "trigger-abc"
		mustAppend(t, s, opened)

		got, err := s.RunByIdemKey(ctx, "trigger-abc")
		if err != nil {
			t.Fatalf("RunByIdemKey: %v", err)
		}
		if got != "run-1" {
			t.Errorf("run = %q, want run-1", got)
		}
	})

	run(t, "reports a key nobody used as absent rather than as an empty run", func(t *testing.T, s Store) {
		ctx := context.Background()

		// An empty run id would be indistinguishable from a run whose id is
		// empty, and the caller would open a second run believing the first
		// never landed.
		if _, err := s.RunByIdemKey(ctx, "never-seen"); err == nil {
			t.Fatal("an unused key resolved to a run")
		}
	})

	run(t, "refuses to open a second run under a key already used", func(t *testing.T, s Store) {
		ctx := context.Background()

		first := startedAt("run-1", base)
		first.IdemKey = "trigger-abc"
		mustAppend(t, s, first)

		second := startedAt("run-2", base)
		second.IdemKey = "trigger-abc"
		if _, err := s.Append(ctx, second); err == nil {
			t.Fatal("the same key opened two runs, which is two real effects")
		}
	})
}

// --- simulations -----------------------------------------------------------

// A simulation is a batch of runs, and the report is a fold of them. Finding
// them again is the one thing the ledger has to answer that the runs
// themselves cannot.

func TestSimulationRunsContract(t *testing.T) {
	base := time.Date(2026, 8, 12, 9, 0, 0, 0, time.UTC)

	opened := func(id domain.RunID, at time.Time, simulation string) domain.Step {
		st := startedAt(id, at)
		st.IdemKey = string(id)
		st.Payload = mustJSON(t, domain.RunStartedPayload{
			Trigger: "simulation", Simulated: simulation != "", Simulation: simulation,
		})
		return st
	}

	run(t, "a simulation finds its own runs and nobody else's", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, opened("run-a1", base, "sim-a"))
		mustAppend(t, s, opened("run-b1", base.Add(time.Second), "sim-b"))
		mustAppend(t, s, opened("run-a2", base.Add(2*time.Second), "sim-a"))
		mustAppend(t, s, opened("run-real", base.Add(3*time.Second), ""))

		got, err := s.SimulationRuns(ctx, "sim-a")
		if err != nil {
			t.Fatalf("SimulationRuns: %v", err)
		}
		// In the order the cases were run, because the report reads case one
		// as case one.
		if len(got) != 2 || got[0] != "run-a1" || got[1] != "run-a2" {
			t.Errorf("runs = %v, want run-a1 then run-a2", got)
		}
	})

	run(t, "a simulation nobody ran is empty rather than an error", func(t *testing.T, s Store) {
		got, err := s.SimulationRuns(context.Background(), "sim-never")
		if err != nil {
			t.Fatalf("SimulationRuns: %v", err)
		}
		if len(got) != 0 {
			t.Errorf("runs = %v, want none", got)
		}
	})

	run(t, "an empty id never matches the real runs", func(t *testing.T, s Store) {
		ctx := context.Background()
		mustAppend(t, s, opened("run-real", base, ""))

		// Real runs carry no simulation, and a query for "" asking for
		// everything unmarked would report production as a simulation.
		got, err := s.SimulationRuns(ctx, "")
		if err != nil {
			t.Fatalf("SimulationRuns: %v", err)
		}
		if len(got) != 0 {
			t.Errorf("runs = %v, want none", got)
		}
	})
}

/*
The last battery run against a version.

This is what stands between a corpus that stopped holding and somebody
starting the agent, so the two ways it could be wrong both matter: reading a
battery from a different version as though it were this one certifies bytes
nobody simulated, and reading a real run as a rehearsal lets an agent be
started on the strength of having been used.
*/
func TestLatestBatteryContract(t *testing.T) {
	base := time.Date(2026, 8, 12, 9, 0, 0, 0, time.UTC)

	openedWithCase := func(
		id domain.RunID, at time.Time, version domain.VersionID, simulation, kase string,
	) domain.Step {
		st := startedAt(id, at)
		st.IdemKey, st.VersionID = string(id), version
		st.Payload = mustJSON(t, domain.RunStartedPayload{
			Trigger: "simulation", Simulated: simulation != "", Simulation: simulation,
			Case: kase,
		})
		return st
	}
	opened := func(
		id domain.RunID, at time.Time, version domain.VersionID, simulation string,
	) domain.Step {
		kase := ""
		if simulation != "" {
			kase = string(id)
		}
		return openedWithCase(id, at, version, simulation, kase)
	}

	run(t, "the newest battery against this version, not an older one", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, opened("run-1", base, "v3", "sim-old"))
		mustAppend(t, s, opened("run-2", base.Add(time.Hour), "v3", "sim-new"))

		got, found, err := s.Latest(ctx, "triage", "v3")
		if err != nil || !found {
			t.Fatalf("Latest: %q found=%v err=%v", got, found, err)
		}
		if got != "sim-new" {
			t.Errorf("simulation = %q, want the newest", got)
		}
	})

	run(t, "a battery against another version says nothing about this one", func(t *testing.T, s Store) {
		ctx := context.Background()
		mustAppend(t, s, opened("run-1", base, "v2", "sim-old"))

		// A version's id is the digest of its own bytes. A green report from
		// the version before it is a report about different bytes.
		if got, found, err := s.Latest(ctx, "triage", "v3"); err != nil || found {
			t.Errorf("Latest = %q found=%v err=%v, want nothing", got, found, err)
		}
	})

	run(t, "a real run is not a rehearsal", func(t *testing.T, s Store) {
		ctx := context.Background()
		mustAppend(t, s, opened("run-real", base, "v3", ""))

		if got, found, err := s.Latest(ctx, "triage", "v3"); err != nil || found {
			t.Errorf("Latest = %q found=%v err=%v, want nothing", got, found, err)
		}
	})

	run(t, "an ad-hoc simulation is not a corpus battery", func(t *testing.T, s Store) {
		ctx := context.Background()
		mustAppend(t, s, opened("run-corpus", base, "v3", "sim-corpus"))
		mustAppend(t, s, openedWithCase("run-ad-hoc", base.Add(time.Hour), "v3", "sim-ad-hoc", ""))

		got, found, err := s.Latest(ctx, "triage", "v3")
		if err != nil || !found {
			t.Fatalf("Latest: %q found=%v err=%v", got, found, err)
		}
		if got != "sim-corpus" {
			t.Errorf("simulation = %q, want the saved corpus battery", got)
		}
	})
}

/*
The batteries of one version, newest first.

Drift is read from two of them: the same version run twice, so nothing about
the agent changed and anything that regressed is the world moving underneath
it. That reading only works if "the one before this one" is answerable.
*/
func TestBatteriesContract(t *testing.T) {
	base := time.Date(2026, 8, 12, 9, 0, 0, 0, time.UTC)

	openedWithCase := func(id domain.RunID, at time.Time, simulation, kase string) domain.Step {
		st := startedAt(id, at)
		st.IdemKey = string(id)
		st.Payload = mustJSON(t, domain.RunStartedPayload{
			Trigger: "simulation", Simulated: true, Simulation: simulation,
			Case: kase,
		})
		return st
	}
	opened := func(id domain.RunID, at time.Time, simulation string) domain.Step {
		return openedWithCase(id, at, simulation, string(id))
	}

	run(t, "newest first, one entry per battery however many runs it opened", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, opened("run-1", base, "sim-old"))
		mustAppend(t, s, opened("run-2", base.Add(time.Minute), "sim-old"))
		mustAppend(t, s, opened("run-3", base.Add(time.Hour), "sim-new"))

		got, err := s.Batteries(ctx, "triage", "v3", 10)
		if err != nil {
			t.Fatalf("Batteries: %v", err)
		}
		if len(got) != 2 || got[0] != "sim-new" || got[1] != "sim-old" {
			t.Errorf("batteries = %v, want sim-new then sim-old", got)
		}
	})

	run(t, "the limit is the newest, never an arbitrary two", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, opened("run-1", base, "sim-1"))
		mustAppend(t, s, opened("run-2", base.Add(time.Hour), "sim-2"))
		mustAppend(t, s, opened("run-3", base.Add(2*time.Hour), "sim-3"))

		got, err := s.Batteries(ctx, "triage", "v3", 2)
		if err != nil {
			t.Fatalf("Batteries: %v", err)
		}
		if len(got) != 2 || got[0] != "sim-3" || got[1] != "sim-2" {
			t.Errorf("batteries = %v, want the two newest", got)
		}
	})

	run(t, "ad-hoc simulations do not hide the last corpus battery", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, opened("run-corpus", base, "sim-corpus"))
		mustAppend(t, s, openedWithCase("run-ad-hoc", base.Add(time.Hour), "sim-ad-hoc", ""))

		got, err := s.Batteries(ctx, "triage", "v3", 10)
		if err != nil {
			t.Fatalf("Batteries: %v", err)
		}
		if len(got) != 1 || got[0] != "sim-corpus" {
			t.Errorf("batteries = %v, want only the saved corpus battery", got)
		}
	})
}

/*
When a version's corpus last ran.

What decides whether the clock runs it again tonight, so the two ways it
could be wrong both cost money: reading a real run as a battery would keep
skipping an agent nobody ever simulated, and answering nothing for a battery
that exists would open a second one every pass.
*/
func TestLastBatteryAtContract(t *testing.T) {
	base := time.Date(2026, 8, 12, 9, 0, 0, 0, time.UTC)

	openedWithCase := func(id domain.RunID, at time.Time, simulation, kase string) domain.Step {
		st := startedAt(id, at)
		st.IdemKey = string(id)
		st.Payload = mustJSON(t, domain.RunStartedPayload{
			Trigger: "simulation", Simulated: simulation != "", Simulation: simulation,
			Case: kase,
		})
		return st
	}
	opened := func(id domain.RunID, at time.Time, simulation string) domain.Step {
		kase := ""
		if simulation != "" {
			kase = string(id)
		}
		return openedWithCase(id, at, simulation, kase)
	}

	run(t, "the newest battery, whatever ran since", func(t *testing.T, s Store) {
		ctx := context.Background()

		mustAppend(t, s, opened("run-1", base, "sim-old"))
		mustAppend(t, s, opened("run-2", base.Add(time.Hour), "sim-new"))
		// A real run afterwards is not a battery and must not push the clock.
		mustAppend(t, s, opened("run-3", base.Add(2*time.Hour), ""))
		// An ad-hoc rehearsal afterwards is not a corpus battery either.
		mustAppend(t, s, openedWithCase("run-4", base.Add(3*time.Hour), "sim-ad-hoc", ""))

		at, ran, err := s.LastBatteryAt(ctx, "triage", "v3")
		if err != nil || !ran {
			t.Fatalf("LastBatteryAt: %v ran=%v err=%v", at, ran, err)
		}
		if !at.Equal(base.Add(time.Hour)) {
			t.Errorf("at = %s, want the newest battery", at)
		}
	})

	run(t, "a corpus nobody ever ran answers nothing, not the zero time", func(t *testing.T, s Store) {
		at, ran, err := s.LastBatteryAt(context.Background(), "triage", "v3")
		if err != nil || ran {
			t.Errorf("LastBatteryAt = %v ran=%v err=%v, want nothing", at, ran, err)
		}
	})
}

// The two halves of the queue. A pool built with the real tool layer reaching
// a simulated run would execute a dry run's proposals against real systems, on
// the strength of a case somebody uploaded to find out what would happen — so
// this is checked against both stores rather than only the one that happened
// to have the predicate.

func TestClaimContract_theTwoHalvesOfTheQueueNeverOverlap(t *testing.T) {
	base := time.Date(2026, 8, 12, 9, 0, 0, 0, time.UTC)

	opened := func(id domain.RunID, simulation string) domain.Step {
		st := startedAt(id, base)
		st.IdemKey = string(id)
		st.Payload = mustJSON(t, domain.RunStartedPayload{
			Trigger: "simulation", Simulated: simulation != "", Simulation: simulation,
		})
		return st
	}

	run(t, "an ordinary worker never claims a simulated run", func(t *testing.T, s Store) {
		ctx := context.Background()
		mustAppend(t, s, opened("run-sim", "sim-a"))

		_, err := s.Claim(ctx, "worker-1", time.Minute)
		if !errors.Is(err, domain.ErrNoClaimableRun) {
			t.Fatalf("Claim = %v, want nothing claimable", err)
		}
	})

	run(t, "the simulation queue never claims a real run", func(t *testing.T, s Store) {
		ctx := context.Background()
		mustAppend(t, s, opened("run-real", ""))

		_, err := s.Simulations().Claim(ctx, "sim-worker-1", time.Minute)
		if !errors.Is(err, domain.ErrNoClaimableRun) {
			t.Fatalf("Claim = %v, want nothing claimable", err)
		}
	})

	run(t, "each half claims its own", func(t *testing.T, s Store) {
		ctx := context.Background()
		mustAppend(t, s, opened("run-real", ""))
		mustAppend(t, s, opened("run-sim", "sim-a"))

		real, err := s.Claim(ctx, "worker-1", time.Minute)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		sim, err := s.Simulations().Claim(ctx, "sim-worker-1", time.Minute)
		if err != nil {
			t.Fatalf("Claim simulated: %v", err)
		}
		if real.RunID != "run-real" || sim.RunID != "run-sim" {
			t.Errorf("claimed %q and %q", real.RunID, sim.RunID)
		}
	})

	run(t, "releasing works the same on both", func(t *testing.T, s Store) {
		ctx := context.Background()
		mustAppend(t, s, opened("run-sim", "sim-a"))

		claimed, err := s.Simulations().Claim(ctx, "sim-worker-1", time.Minute)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		if err := s.Simulations().Release(ctx, claimed.RunID, domain.ClaimOutcome{Epoch: claimed.Epoch}); err != nil {
			t.Fatalf("Release: %v", err)
		}
		// A simulated run is a run: the lease, the backoff and the parking are
		// the same machinery, which is the whole reason it is a run.
		again, err := s.Simulations().Claim(ctx, "sim-worker-2", time.Minute)
		if err != nil || again.RunID != claimed.RunID {
			t.Errorf("reclaim = %q, %v", again.RunID, err)
		}
	})
}

func TestDecisionsContract_carriesTheTaintTheDecisionWasMadeOn(t *testing.T) {
	base := time.Date(2026, 8, 13, 9, 0, 0, 0, time.UTC)

	run(t, "a decision reports the labels it was decided on", func(t *testing.T, s Store) {
		ctx := context.Background()
		mustAppend(t, s, startedAt("run-1", base))

		decided := step("run-1", domain.StepGateDecided)
		decided.At = base.Add(time.Second)
		decided.Payload = mustJSON(t, domain.GateDecidedPayload{
			Tool: "crm.reply", Effect: domain.EffectWrite, Verdict: domain.VerdictAllow,
			Rule: "passed", Labels: domain.NewLabels(domain.LabelUntrusted),
		})
		mustAppend(t, s, decided)

		got, err := s.Decisions(ctx, domain.RunFilter{}, 10)
		if err != nil {
			t.Fatalf("Decisions: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("decisions = %d", len(got))
		}
		// Read from the decision's payload, not from the step's label column:
		// that column says what a step contributed and is empty here, so
		// reading it made every rule about untrusted data simulate against
		// nothing and report zero — the reassuring answer, for exactly the
		// rule somebody writes when they are nervous.
		if !got[0].Labels.Has(domain.LabelUntrusted) {
			t.Errorf("labels = %v, want the taint it was decided on", got[0].Labels)
		}
	})
}

// Whether an agent is trusted to act alone comes off this number, so the two
// stores counting it differently is a difference in what the product does.

func TestAgreementContract(t *testing.T) {
	base := time.Date(2026, 8, 13, 9, 0, 0, 0, time.UTC)

	answered := func(id domain.RunID, seq int64, approved bool) domain.Step {
		st := step(id, domain.StepApprovalDecided)
		st.At = base.Add(time.Duration(seq) * time.Second)
		st.Payload = mustJSON(t, domain.ApprovalDecidedPayload{Approved: approved, By: "ana"})
		return st
	}

	run(t, "counts what people decided, for and against", func(t *testing.T, s Store) {
		ctx := context.Background()
		mustAppend(t, s, startedAt("run-1", base))
		mustAppend(t, s, answered("run-1", 2, true))
		mustAppend(t, s, answered("run-1", 3, true))
		mustAppend(t, s, answered("run-1", 4, false))

		got, err := s.Agreement(ctx, base.Add(-time.Hour))
		if err != nil {
			t.Fatalf("Agreement: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("agreements = %+v", got)
		}
		if got[0].Approved != 2 || got[0].Refused != 1 {
			t.Errorf("agreement = %+v, want two for and one against", got[0])
		}
	})

	run(t, "a simulated run is nobody agreeing", func(t *testing.T, s Store) {
		ctx := context.Background()
		opened := startedAt("run-sim", base)
		opened.IdemKey = "sim:1"
		opened.Payload = mustJSON(t, domain.RunStartedPayload{
			Trigger: "simulation", Simulated: true, Simulation: "sim-a",
		})
		mustAppend(t, s, opened)
		mustAppend(t, s, answered("run-sim", 2, true))

		// Nobody was really asked. Counting it would let an agent earn its way
		// to acting alone out of runs where nothing was at stake.
		got, err := s.Agreement(ctx, base.Add(-time.Hour))
		if err != nil {
			t.Fatalf("Agreement: %v", err)
		}
		if len(got) != 0 {
			t.Errorf("agreements = %+v, want none", got)
		}
	})

	run(t, "older decisions are outside the window", func(t *testing.T, s Store) {
		ctx := context.Background()
		mustAppend(t, s, startedAt("run-1", base))
		mustAppend(t, s, answered("run-1", 2, false))

		// A rate over all of history never recovers from a bad first week,
		// and an agent that improved would stay demoted for ever.
		got, err := s.Agreement(ctx, base.Add(time.Hour))
		if err != nil {
			t.Fatalf("Agreement: %v", err)
		}
		if len(got) != 0 {
			t.Errorf("agreements = %+v, want none in the window", got)
		}
	})

	run(t, "version agreement does not mix published definitions", func(t *testing.T, s Store) {
		ctx := context.Background()
		mustAppend(t, s, startedAt("run-v3", base))
		mustAppend(t, s, answered("run-v3", 2, true))

		v2 := startedAt("run-v2", base)
		v2.VersionID = "v2"
		mustAppend(t, s, v2)
		v2Answer := answered("run-v2", 2, false)
		v2Answer.VersionID = "v2"
		mustAppend(t, s, v2Answer)

		got, err := s.VersionAgreement(ctx, domain.RunFilter{
			AgentID: "triage", VersionID: "v3", Since: base.Add(-time.Hour),
		})
		if err != nil {
			t.Fatalf("VersionAgreement: %v", err)
		}
		if len(got) != 1 || got[0].Approved != 1 || got[0].Refused != 0 ||
			got[0].Version != "v3" {
			t.Errorf("agreement = %+v, want only v3 approval", got)
		}
	})

	run(t, "version gate blocks do not mix versions or rehearsals", func(t *testing.T, s Store) {
		ctx := context.Background()
		blocked := func(run domain.RunID, version domain.VersionID, simulated bool) {
			started := startedAt(run, base)
			started.VersionID = version
			if simulated {
				started.Payload = mustJSON(t, domain.RunStartedPayload{
					Trigger: "simulation", Simulated: true, Simulation: "sim-a",
				})
			}
			mustAppend(t, s, started)
			decision := step(run, domain.StepGateDecided)
			decision.VersionID = version
			decision.Payload = mustJSON(t, domain.GateDecidedPayload{
				Tool: "crm.reply", Verdict: domain.VerdictBlock, Rule: "policy",
			})
			mustAppend(t, s, decision)
		}

		blocked("run-v3", "v3", false)
		blocked("run-v2", "v2", false)
		blocked("run-sim", "v3", true)

		got, err := s.VersionGateBlocks(ctx, domain.RunFilter{
			AgentID: "triage", VersionID: "v3", Since: base.Add(-time.Hour),
		})
		if err != nil {
			t.Fatalf("VersionGateBlocks: %v", err)
		}
		if len(got) != 1 || got[0].Version != "v3" ||
			got[0].Blocks != 1 || got[0].Runs != 1 {
			t.Errorf("blocks = %+v, want one real v3 block", got)
		}
	})

	run(t, "version gate blocks respect the time window", func(t *testing.T, s Store) {
		ctx := context.Background()
		blockedAt := func(run domain.RunID, at time.Time) {
			started := startedAt(run, at)
			mustAppend(t, s, started)
			decision := step(run, domain.StepGateDecided)
			decision.At = at.Add(time.Second)
			decision.Payload = mustJSON(t, domain.GateDecidedPayload{
				Tool: "crm.reply", Verdict: domain.VerdictBlock, Rule: "policy",
			})
			mustAppend(t, s, decision)
		}

		blockedAt("run-old", base.Add(-48*time.Hour))
		blockedAt("run-recent", base)

		got, err := s.VersionGateBlocks(ctx, domain.RunFilter{
			AgentID: "triage", VersionID: "v3",
			Since: base.Add(-time.Hour), Until: base.Add(time.Hour),
		})
		if err != nil {
			t.Fatalf("VersionGateBlocks: %v", err)
		}
		if len(got) != 1 || got[0].Version != "v3" ||
			got[0].Blocks != 1 || got[0].Runs != 1 {
			t.Errorf("blocks = %+v, want only the recent block", got)
		}
	})
}

/*
A step that may only be sealed onto the head it was decided against.

Reading state, deciding, and then appending is three moments, and between the
first and the third the run can move: somebody else answers the same question,
or the run is abandoned entirely. A check made in the caller cannot close that
window — it has already happened by the time the write begins — so the ledger
takes it under the same lock that serialises the append.

Written as a contract because the fake is where most callers meet it, and one
that sealed a step the store would refuse is one that certifies behaviour
production does not have.
*/
func TestAppendIfHead(t *testing.T) {
	run(t, "the head is what was expected, and the step is sealed", func(t *testing.T, s Store) {
		ctx := context.Background()
		asked := seedApprovalRequest(t, s)

		decided, err := s.AppendIfHead(ctx,
			domain.StepRef{Seq: asked.Seq, Kind: domain.StepApprovalRequested},
			step("run-1", domain.StepApprovalDecided))
		if err != nil {
			t.Fatalf("AppendIfHead: %v", err)
		}
		if decided.Seq != asked.Seq+1 {
			t.Errorf("seq = %d, want it sealed onto the head", decided.Seq)
		}
	})

	run(t, "another step landed first, so the decision is refused", func(t *testing.T, s Store) {
		ctx := context.Background()
		asked := seedApprovalRequest(t, s)

		// Somebody else answered, or the run was abandoned. Either way the
		// question this decision was about is no longer the one open.
		if _, err := s.Append(ctx, step("run-1", domain.StepApprovalDecided)); err != nil {
			t.Fatalf("the first decision: %v", err)
		}

		_, err := s.AppendIfHead(ctx,
			domain.StepRef{Seq: asked.Seq, Kind: domain.StepApprovalRequested},
			step("run-1", domain.StepApprovalDecided))
		if !errors.Is(err, domain.ErrHeadMoved) {
			t.Fatalf("err = %v, want ErrHeadMoved", err)
		}

		steps, err := s.Read(ctx, "run-1", domain.FirstSeq)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if decisions := countKind(steps, domain.StepApprovalDecided); decisions != 1 {
			t.Errorf("%d decisions recorded, want the second one refused", decisions)
		}
	})

	run(t, "the head sits at the right sequence and is another kind", func(t *testing.T, s Store) {
		ctx := context.Background()
		asked := seedApprovalRequest(t, s)

		_, err := s.AppendIfHead(ctx,
			domain.StepRef{Seq: asked.Seq, Kind: domain.StepToolCalled},
			step("run-1", domain.StepApprovalDecided))
		if !errors.Is(err, domain.ErrHeadMoved) {
			t.Fatalf("err = %v, want the kind to be part of the condition", err)
		}
	})

	// A refused precondition is an answer, not a collision. Retried, it would
	// spend the caller's request budget rediscovering the same fact.
	run(t, "a refused precondition is not retried", func(t *testing.T, s Store) {
		ctx := context.Background()
		seedApprovalRequest(t, s)

		_, err := s.AppendIfHead(ctx,
			domain.StepRef{Seq: 99, Kind: domain.StepApprovalRequested},
			step("run-1", domain.StepApprovalDecided))
		if !errors.Is(err, domain.ErrHeadMoved) {
			t.Fatalf("err = %v, want ErrHeadMoved", err)
		}
	})
}

func seedApprovalRequest(t *testing.T, s Store) domain.Step {
	t.Helper()
	ctx := context.Background()
	if _, err := s.Append(ctx, step("run-1", domain.StepRunStarted)); err != nil {
		t.Fatalf("start: %v", err)
	}
	asked, err := s.Append(ctx, step("run-1", domain.StepApprovalRequested))
	if err != nil {
		t.Fatalf("ask: %v", err)
	}
	return asked
}

func countKind(steps []domain.Step, kind domain.StepKind) int {
	n := 0
	for _, s := range steps {
		if s.Kind == kind {
			n++
		}
	}
	return n
}

/*
Failing both conditions is reported as the head, not as the key.

A decision carries an idempotency key naming the same request its precondition
names, so a second one fails both. Which answer comes back decides what the
caller says: the head moved is "somebody else settled this", and the key was
used is "you sent this twice". Only the first is true, and only the first is
worth telling a person looking at a card that no longer applies.

The fake had them the other way round, and the divergence surfaced as a caller
getting a server failure for an ordinary race.
*/
func TestAppendIfHead_bothConditionsFail_reportsTheHead(t *testing.T) {
	run(t, "the head is reported before the key", func(t *testing.T, s Store) {
		ctx := context.Background()
		asked := seedApprovalRequest(t, s)

		decision := step("run-1", domain.StepApprovalDecided)
		decision.IdemKey = domain.ApprovalDecisionKey("run-1", asked.Seq)
		head := domain.StepRef{Seq: asked.Seq, Kind: domain.StepApprovalRequested}

		if _, err := s.AppendIfHead(ctx, head, decision); err != nil {
			t.Fatalf("the first decision: %v", err)
		}
		_, err := s.AppendIfHead(ctx, head, decision)
		if !errors.Is(err, domain.ErrHeadMoved) {
			t.Fatalf("err = %v, want the head reported rather than the key", err)
		}
	})
}

func TestAppend_hourWriteSubset_survivesTheRoundTrip(t *testing.T) {
	base := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)

	run(t, "the hour subset read back is the one sealed", func(t *testing.T, s Store) {
		ctx := context.Background()
		mustAppend(t, s, startedAt("run-1", base))

		priced := step("run-1", domain.StepPlanned)
		priced.At = base.Add(time.Second)
		priced.Cost = domain.Cost{CacheWriteTokens: 90_000, CacheWrite1hTokens: 70_000, Micros: 825_000}
		mustAppend(t, s, priced)

		steps, err := s.Read(ctx, "run-1", domain.FirstSeq)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		var got *domain.Step
		for i := range steps {
			if steps[i].Kind == domain.StepPlanned {
				got = &steps[i]
			}
		}
		if got == nil {
			t.Fatal("the planned step did not come back")
		}
		// A subset that zeroes on the round-trip un-seals the invoice: the
		// stored hash was computed over 70k and the stored row says nothing.
		if got.Cost.CacheWrite1hTokens != 70_000 || got.Cost.CacheWriteTokens != 90_000 {
			t.Errorf("cost = %+v, want the hour subset the step carried", got.Cost)
		}
		if err := s.Verify(ctx, "run-1"); err != nil {
			t.Errorf("Verify after round-trip: %v", err)
		}
	})
}

func TestPostgresAppend_claimCommittingMidAppend_staleWriteIsFenced(t *testing.T) {
	dsn := testdb.DSN(t)
	requireDatabase(t, dsn)
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is unset; skipping the Postgres implementation")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := ledger.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := pool.Exec(ctx, `truncate run_steps, runs`); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	store := ledger.NewPostgres(pool)
	mustAppend(t, store, startedAt("run-1", time.Now()))
	old, err := store.Claim(ctx, "w1", time.Minute)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}

	// A successor's claim is in flight and uncommitted: it holds the row lock
	// with the bumped epoch. An epoch read that does not share that lock
	// resolves against the pre-claim snapshot, sees the old number still
	// current, and lets the stale write through after the claim commits.
	claimTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin successor claim: %v", err)
	}
	defer func() { _ = claimTx.Rollback(ctx) }()
	if _, err := claimTx.Exec(ctx, `
		update runs set lease_epoch = lease_epoch + 1,
			leased_until = now() + interval '1 minute', lease_owner = 'w2'
		where run_id = 'run-1'`); err != nil {
		t.Fatalf("successor claim update: %v", err)
	}

	appended := make(chan error, 1)
	go func() {
		_, err := store.AppendIfLeaseAndHead(ctx, old.Epoch,
			domain.StepRef{Seq: 1, Kind: domain.StepRunStarted},
			step("run-1", domain.StepPlanned))
		appended <- err
	}()

	// The append must be waiting on the claim's row lock, not already done.
	select {
	case err := <-appended:
		if !errors.Is(err, domain.ErrLeaseLost) {
			t.Fatalf("append finished without waiting for the claim, err = %v", err)
		}
		t.Fatal("append answered before the claim committed — it did not share the lock")
	case <-time.After(300 * time.Millisecond):
	}
	if err := claimTx.Commit(ctx); err != nil {
		t.Fatalf("commit successor claim: %v", err)
	}

	if err := <-appended; !errors.Is(err, domain.ErrLeaseLost) {
		t.Fatalf("stale append = %v, want %v once the successor's claim lands", err, domain.ErrLeaseLost)
	}
	var steps int
	if err := pool.QueryRow(ctx, `select count(*) from run_steps where run_id = 'run-1'`).Scan(&steps); err != nil {
		t.Fatalf("count steps: %v", err)
	}
	if steps != 1 {
		t.Fatalf("run has %d steps, want 1: the stale write landed", steps)
	}
}

func TestPostgresAppend_leaseExpiresWhileWaitingForTheLock_staleWriteIsFenced(t *testing.T) {
	dsn := testdb.DSN(t)
	requireDatabase(t, dsn)
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is unset; skipping the Postgres implementation")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := ledger.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := pool.Exec(ctx, `truncate run_steps, runs`); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	store := ledger.NewPostgres(pool)
	mustAppend(t, store, startedAt("run-1", time.Now()))
	held, err := store.Claim(ctx, "w1", 400*time.Millisecond)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}

	// The append begins while the lease is alive, then waits out its whole
	// remaining life on the ledger's lock. A liveness check frozen at the
	// transaction's start answers for a moment that is long gone by the time
	// the write happens.
	lockTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin lock holder: %v", err)
	}
	defer func() { _ = lockTx.Rollback(ctx) }()
	if _, err := lockTx.Exec(ctx,
		`select pg_advisory_xact_lock(hashtextextended('run-1', 0))`); err != nil {
		t.Fatalf("hold ledger lock: %v", err)
	}

	appended := make(chan error, 1)
	go func() {
		_, err := store.AppendIfLeaseAndHead(ctx, held.Epoch,
			domain.StepRef{Seq: 1, Kind: domain.StepRunStarted},
			step("run-1", domain.StepPlanned))
		appended <- err
	}()

	// Long enough that the lease is dead beyond doubt before the lock frees.
	time.Sleep(700 * time.Millisecond)
	select {
	case err := <-appended:
		t.Fatalf("append answered (%v) without waiting for the ledger lock", err)
	default:
	}
	if err := lockTx.Rollback(ctx); err != nil {
		t.Fatalf("release ledger lock: %v", err)
	}

	if err := <-appended; !errors.Is(err, domain.ErrLeaseLost) {
		t.Fatalf("append after the lease died in the queue = %v, want %v", err, domain.ErrLeaseLost)
	}
}

// rowLockHarness opens a run, claims it with a short lease, and hands back a
// transaction holding the runs row lock — the wait every lease check sits
// behind when a claim, renewal or release is in flight.
func rowLockHarness(t *testing.T) (*pgxpool.Pool, *ledger.Postgres, domain.Claim, pgx.Tx) {
	t.Helper()
	dsn := testdb.DSN(t)
	requireDatabase(t, dsn)
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is unset; skipping the Postgres implementation")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := ledger.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := pool.Exec(ctx, `truncate run_steps, runs`); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	store := ledger.NewPostgres(pool)
	mustAppend(t, store, startedAt("run-1", time.Now()))
	held, err := store.Claim(ctx, "w1", 400*time.Millisecond)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}

	lockTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin row lock holder: %v", err)
	}
	t.Cleanup(func() { _ = lockTx.Rollback(ctx) })
	if _, err := lockTx.Exec(ctx,
		`select 1 from runs where run_id = 'run-1' for update`); err != nil {
		t.Fatalf("hold runs row: %v", err)
	}
	return pool, store, held, lockTx
}

func TestPostgresAppend_leaseExpiresWhileWaitingForTheRowLock_staleWriteIsFenced(t *testing.T) {
	ctx := context.Background()
	_, store, held, lockTx := rowLockHarness(t)

	appended := make(chan error, 1)
	go func() {
		_, err := store.AppendIfLeaseAndHead(ctx, held.Epoch,
			domain.StepRef{Seq: 1, Kind: domain.StepRunStarted},
			step("run-1", domain.StepPlanned))
		appended <- err
	}()

	// A volatile clock evaluated when the statement starts answers for the
	// moment BEFORE this wait — and a lock holder that modified nothing
	// triggers no re-check on its way out.
	time.Sleep(700 * time.Millisecond)
	select {
	case err := <-appended:
		t.Fatalf("append answered (%v) without waiting for the row lock", err)
	default:
	}
	if err := lockTx.Rollback(ctx); err != nil {
		t.Fatalf("release row lock: %v", err)
	}

	if err := <-appended; !errors.Is(err, domain.ErrLeaseLost) {
		t.Fatalf("append after the lease died behind the row lock = %v, want %v", err, domain.ErrLeaseLost)
	}
}

func TestPostgresRenew_leaseExpiresWhileWaitingForTheRowLock_deadLeaseStaysDead(t *testing.T) {
	ctx := context.Background()
	_, store, held, lockTx := rowLockHarness(t)

	renewed := make(chan error, 1)
	go func() {
		renewed <- store.Renew(ctx, "run-1", held.Epoch, time.Minute)
	}()

	time.Sleep(700 * time.Millisecond)
	select {
	case err := <-renewed:
		t.Fatalf("renew answered (%v) without waiting for the row lock", err)
	default:
	}
	if err := lockTx.Rollback(ctx); err != nil {
		t.Fatalf("release row lock: %v", err)
	}

	if err := <-renewed; !errors.Is(err, domain.ErrLeaseLost) {
		t.Fatalf("renew after the lease died behind the row lock = %v, want %v — resurrection", err, domain.ErrLeaseLost)
	}
	// The proof the lease stayed dead: a successor can claim right away.
	if _, err := store.Claim(ctx, "w2", time.Minute); err != nil {
		t.Fatalf("successor Claim = %v, want the run free — the dead lease was extended", err)
	}
}

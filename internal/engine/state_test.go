package engine

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/domain"
)

// chain seals a sequence of steps the way the ledger would, so folds in these
// tests operate on the same shape production sees.
func chain(t *testing.T, specs ...domain.Step) []domain.Step {
	t.Helper()
	var out []domain.Step
	var prev *domain.Step
	for _, s := range specs {
		s.RunID = "run-1"
		s.Scope = domain.Scope{Company: "acme", Area: "cx"}
		if s.At.IsZero() {
			s.At = time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
		}
		sealed, err := domain.NewStep(prev, s)
		if err != nil {
			t.Fatalf("NewStep(%s): %v", s.Kind, err)
		}
		out = append(out, sealed)
		prev = &out[len(out)-1]
	}
	return out
}

func payload(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func mustFold(t *testing.T, steps []domain.Step) State {
	t.Helper()
	s, err := Fold(steps)
	if err != nil {
		t.Fatalf("Fold: %v", err)
	}
	return s
}

func TestFold_emptyLedger_isUnstarted(t *testing.T) {
	t.Parallel()

	s := mustFold(t, nil)

	if s.Phase != PhaseUnstarted {
		t.Errorf("Phase = %v, want %v", s.Phase, PhaseUnstarted)
	}
	if s.Seq != 0 {
		t.Errorf("Seq = %d, want 0", s.Seq)
	}
}

func TestFold_runStarted_capturesIdentityAndScope(t *testing.T) {
	t.Parallel()

	steps := chain(t, domain.Step{
		Kind:       domain.StepRunStarted,
		AgentID:    "triage",
		VersionID:  "v3",
		OnBehalfOf: "ana",
	})

	s := mustFold(t, steps)

	if s.Phase != PhaseRunning {
		t.Errorf("Phase = %v, want %v", s.Phase, PhaseRunning)
	}
	if s.AgentID != "triage" || s.VersionID != "v3" {
		t.Errorf("agent = %s@%s, want triage@v3", s.AgentID, s.VersionID)
	}
	// The run is pinned to the version that started it: publishing a new
	// version must never alter a run already in flight (PRD DE-09).
	if s.OnBehalfOf != "ana" {
		t.Errorf("OnBehalfOf = %s, want ana", s.OnBehalfOf)
	}
	if s.Scope.Company != "acme" {
		t.Errorf("Scope.Company = %s, want acme", s.Scope.Company)
	}
}

func TestFold_costOnEverySteap_accumulatesIntoSpent(t *testing.T) {
	t.Parallel()

	steps := chain(t,
		domain.Step{Kind: domain.StepRunStarted},
		domain.Step{Kind: domain.StepPlanned, Cost: domain.Cost{InputTokens: 1000, OutputTokens: 200, Micros: 8_000}},
		domain.Step{Kind: domain.StepPlanned, Cost: domain.Cost{InputTokens: 500, CacheReadTokens: 900, Micros: 3_000}},
	)

	s := mustFold(t, steps)

	if got, want := s.Spent.Micros, int64(11_000); got != want {
		t.Errorf("Spent.Micros = %d, want %d", got, want)
	}
	if got, want := s.Spent.Tokens, int64(2600); got != want {
		t.Errorf("Spent.Tokens = %d, want %d", got, want)
	}
	if got, want := s.Spent.Steps, int64(3); got != want {
		t.Errorf("Spent.Steps = %d, want %d", got, want)
	}
}

func TestFold_reservationOutstanding_countsAgainstBudget(t *testing.T) {
	t.Parallel()

	steps := chain(t,
		domain.Step{Kind: domain.StepRunStarted},
		domain.Step{
			Kind:    domain.StepBudgetReserved,
			Payload: payload(t, domain.BudgetReservedPayload{Micros: 50_000, Tokens: 20_000}),
		},
	)

	s := mustFold(t, steps)

	// Committed is what the Gate checks. A reservation that has not been
	// reconciled yet must count, otherwise parallel steps blow the ceiling in
	// the window between spending and accounting (PRD FO-01).
	if got, want := s.Committed().Micros, int64(50_000); got != want {
		t.Errorf("Committed.Micros = %d, want %d", got, want)
	}
}

func TestFold_reservationReconciled_releasesTheDifference(t *testing.T) {
	t.Parallel()

	steps := chain(t,
		domain.Step{Kind: domain.StepRunStarted},
		domain.Step{
			Kind:    domain.StepBudgetReserved,
			Payload: payload(t, domain.BudgetReservedPayload{Micros: 50_000, Tokens: 20_000}),
		},
		domain.Step{
			Kind:    domain.StepBudgetReconciled,
			Cost:    domain.Cost{InputTokens: 4_000, OutputTokens: 600, Micros: 12_000},
			Payload: payload(t, domain.BudgetReconciledPayload{ReleasedMicros: 50_000, ReleasedTokens: 20_000}),
		},
	)

	s := mustFold(t, steps)

	if s.Reserved.Micros != 0 {
		t.Errorf("Reserved.Micros = %d, want 0 after reconcile", s.Reserved.Micros)
	}
	if got, want := s.Committed().Micros, int64(12_000); got != want {
		t.Errorf("Committed.Micros = %d, want %d (actual cost only)", got, want)
	}
}

func TestFold_approvalRequestedThenGranted_returnsToRunning(t *testing.T) {
	t.Parallel()

	requested := chain(t,
		domain.Step{Kind: domain.StepRunStarted},
		domain.Step{
			Kind:    domain.StepApprovalRequested,
			Payload: payload(t, domain.ApprovalRequestedPayload{Tool: "crm.reply", Reason: "customer_reply"}),
		},
	)

	s := mustFold(t, requested)
	if s.Phase != PhaseAwaitingApproval {
		t.Fatalf("Phase = %v, want %v", s.Phase, PhaseAwaitingApproval)
	}
	if s.PendingApproval == nil || s.PendingApproval.Tool != "crm.reply" {
		t.Fatalf("PendingApproval = %+v, want tool crm.reply", s.PendingApproval)
	}

	granted := chain(t, append(stripSeal(requested), domain.Step{
		Kind:    domain.StepApprovalDecided,
		Payload: payload(t, domain.ApprovalDecidedPayload{Approved: true, By: "gestor"}),
	})...)

	s = mustFold(t, granted)
	if s.Phase != PhaseRunning {
		t.Errorf("Phase = %v, want %v", s.Phase, PhaseRunning)
	}
	if s.PendingApproval != nil {
		t.Errorf("PendingApproval = %+v, want nil after decision", s.PendingApproval)
	}
}

func TestFold_toolCalled_marksIdempotencyKeyExecuted(t *testing.T) {
	t.Parallel()

	const key = "run-1:4:crm.refund:9f2a"
	steps := chain(t,
		domain.Step{Kind: domain.StepRunStarted},
		domain.Step{Kind: domain.StepToolCalled, IdemKey: key,
			Payload: payload(t, domain.ToolCalledPayload{Tool: "crm.refund"})},
	)

	s := mustFold(t, steps)

	// This is the resume guarantee: after a crash the run reloads the ledger
	// and must not re-execute an effect it already caused (PRD DE-16).
	if !s.AlreadyExecuted(key) {
		t.Error("AlreadyExecuted = false for a key the ledger recorded")
	}
	if s.AlreadyExecuted("some-other-key") {
		t.Error("AlreadyExecuted = true for an unrecorded key")
	}
}

func TestFold_legacyCompletedCallDoesNotBecomeAReadPoll(t *testing.T) {
	t.Parallel()

	const base = "0123456789abcdef0123456789abcdef"
	steps := chain(t,
		domain.Step{Kind: domain.StepRunStarted},
		domain.Step{Kind: domain.StepToolCalled, IdemKey: base,
			Payload: payload(t, domain.ToolCalledPayload{Tool: "crm.lookup"})},
		domain.Step{Kind: domain.StepToolReturned,
			Payload: payload(t, domain.ToolReturnedPayload{Tool: "crm.lookup"})},
	)

	s := mustFold(t, steps)
	if got, want := executionIdempotencyKey(s, domain.EffectRead, "crm.lookup", base), base; got != want {
		t.Fatalf("next read key = %q, want %q", got, want)
	}
	if !duplicateWithinRun(s, domain.EffectRead, "crm.lookup", base) {
		t.Fatal("a completed legacy call was reopened as a read poll")
	}
}

func TestFold_untrustedToolResult_taintsRunContext(t *testing.T) {
	t.Parallel()

	steps := chain(t,
		domain.Step{Kind: domain.StepRunStarted},
		domain.Step{Kind: domain.StepToolReturned, Labels: domain.NewLabels(domain.LabelUntrusted)},
		domain.Step{Kind: domain.StepToolReturned, Labels: domain.NewLabels(domain.LabelPersonal)},
	)

	s := mustFold(t, steps)

	// Taint only ever grows within a run: dirty data read at step 2 stays a
	// consideration for the action proposed at step 6 (PRD SE-05).
	if !s.Labels.Has(domain.LabelUntrusted) || !s.Labels.Has(domain.LabelPersonal) {
		t.Errorf("Labels = %v, want both untrusted and personal", s.Labels)
	}
}

func TestFold_parked_isTerminalAndCarriesReason(t *testing.T) {
	t.Parallel()

	steps := chain(t,
		domain.Step{Kind: domain.StepRunStarted},
		domain.Step{Kind: domain.StepParked,
			Payload: payload(t, domain.ParkedPayload{Reason: "budget_exhausted", Attempts: 3})},
	)

	s := mustFold(t, steps)

	if s.Phase != PhaseParked {
		t.Errorf("Phase = %v, want %v", s.Phase, PhaseParked)
	}
	// Parked is resumable, not finished: raising the ceiling continues the run
	// from the exact step it stopped at (PRD FO-04).
	if s.Terminal() {
		t.Error("Terminal = true for a parked run, which must stay resumable")
	}
}

// The resume property. Folding the whole ledger must equal folding a prefix
// and then applying the remainder — for every split point. This is NF-02: a
// worker that dies mid-run reloads and continues to the identical state.
func TestFold_anyPrefixThenRemainder_equalsFoldingWhole(t *testing.T) {
	t.Parallel()

	steps := chain(t,
		domain.Step{Kind: domain.StepRunStarted, AgentID: "triage", VersionID: "v3"},
		domain.Step{Kind: domain.StepPlanned, Cost: domain.Cost{InputTokens: 900, Micros: 4_000}},
		domain.Step{Kind: domain.StepGateDecided,
			Payload: payload(t, domain.GateDecidedPayload{Tool: "crm.lookup", Verdict: domain.VerdictAllow})},
		domain.Step{Kind: domain.StepBudgetReserved,
			Payload: payload(t, domain.BudgetReservedPayload{Micros: 20_000})},
		domain.Step{Kind: domain.StepToolCalled, IdemKey: "k1",
			Payload: payload(t, domain.ToolCalledPayload{Tool: "crm.lookup"})},
		domain.Step{Kind: domain.StepToolReturned, Labels: domain.NewLabels(domain.LabelUntrusted)},
		domain.Step{Kind: domain.StepBudgetReconciled, Cost: domain.Cost{Micros: 9_000},
			Payload: payload(t, domain.BudgetReconciledPayload{ReleasedMicros: 20_000})},
	)

	whole := mustFold(t, steps)

	for split := range len(steps) + 1 {
		resumed := mustFold(t, steps[:split])
		for _, s := range steps[split:] {
			if err := resumed.Apply(s); err != nil {
				t.Fatalf("split %d: Apply(%s): %v", split, s.Kind, err)
			}
		}
		if !reflect.DeepEqual(whole, resumed) {
			t.Errorf("split %d: resumed state differs from whole fold\n whole=%+v\n resumed=%+v",
				split, whole, resumed)
		}
	}
}

func TestApply_stepOutOfOrder_rejected(t *testing.T) {
	t.Parallel()

	steps := chain(t,
		domain.Step{Kind: domain.StepRunStarted},
		domain.Step{Kind: domain.StepPlanned},
		domain.Step{Kind: domain.StepPlanned},
	)

	s := mustFold(t, steps[:2])

	// Skipping seq 3 and applying seq 4 would silently lose an effect.
	if err := s.Apply(steps[2]); err != nil {
		t.Fatalf("in-order Apply failed: %v", err)
	}
	if err := s.Apply(steps[2]); err == nil {
		t.Error("Apply accepted a replayed sequence number")
	}
}

// stripSeal returns the mutable fields of sealed steps so a test can extend a
// chain without hand-rebuilding every hash.
func stripSeal(steps []domain.Step) []domain.Step {
	out := make([]domain.Step, len(steps))
	for i, s := range steps {
		s.Seq, s.PrevHash, s.Hash = 0, nil, nil
		out[i] = s
	}
	return out
}

func TestFold_failed_isTerminalAndNotResumable(t *testing.T) {
	t.Parallel()

	// A run somebody abandoned has ended. Parking is a pause and resumes; this
	// is the other ending, and a worker that picked it up again would redo
	// work a person just had undone.
	s := mustFold(t, chain(t, domain.Step{
		Kind: domain.StepRunStarted, AgentID: "billing", Payload: []byte(`{}`),
	}, domain.Step{
		Kind:    domain.StepFailed,
		Payload: payload(t, domain.FailedPayload{Code: "abandoned"}),
	}))

	if s.Phase != PhaseFailed {
		t.Errorf("Phase = %v, want %v", s.Phase, PhaseFailed)
	}
	if !s.Terminal() {
		t.Error("Terminal() = false; an abandoned run has ended")
	}
	if s.Resumable() {
		t.Error("Resumable() = true; a worker would redo what was just undone")
	}
}

func TestFold_abandonedWithCompensation_waitsForAWorker(t *testing.T) {
	t.Parallel()

	// The person's decision ends the run, but the undoing is real tool calls
	// that take as long as they take. A request handler is the wrong place to
	// hold them, so the run stays claimable until a worker has done it.
	s := mustFold(t, chain(t, domain.Step{
		Kind: domain.StepRunStarted, AgentID: "billing", Payload: []byte(`{}`),
	}, domain.Step{
		Kind: domain.StepAbandoned,
		Payload: payload(t, domain.AbandonedPayload{
			By: "ana", Reason: "duplicate order", Compensate: true,
		}),
	}))

	if s.Phase != PhaseCompensating {
		t.Errorf("Phase = %v, want %v", s.Phase, PhaseCompensating)
	}
	if s.Terminal() {
		t.Error("Terminal() = true; the undoing has not happened yet")
	}
}

func TestFold_abandonedWithoutCompensation_endsThere(t *testing.T) {
	t.Parallel()

	// Leaving the world as it is can be the right answer. Nothing to do, so
	// no worker should pick this up looking for work.
	s := mustFold(t, chain(t, domain.Step{
		Kind: domain.StepRunStarted, AgentID: "billing", Payload: []byte(`{}`),
	}, domain.Step{
		Kind: domain.StepAbandoned,
		Payload: payload(t, domain.AbandonedPayload{
			By: "ana", Reason: "the charge should stand", Compensate: false,
		}),
	}))

	if s.Phase != PhaseFailed || !s.Terminal() || s.Resumable() {
		t.Errorf("Phase = %v, terminal = %v, resumable = %v; want it ended",
			s.Phase, s.Terminal(), s.Resumable())
	}
}

func TestFold_abandonedWhileAwaitingApproval_leavesNothingToDecide(t *testing.T) {
	t.Parallel()

	// The console offers Approve and Reject from the pending approval. A run
	// somebody ended still carrying one asks a person to decide on a call that
	// will never happen — and the decision would append to a finished trail.
	s := mustFold(t, chain(t, domain.Step{
		Kind: domain.StepRunStarted, AgentID: "billing", Payload: []byte(`{}`),
	}, domain.Step{
		Kind: domain.StepApprovalRequested,
		Payload: payload(t, domain.ApprovalRequestedPayload{
			Tool: "crm.reply", Rule: "taint", Effect: domain.EffectWrite,
		}),
	}, domain.Step{
		Kind: domain.StepAbandoned,
		Payload: payload(t, domain.AbandonedPayload{
			By: "ana", Reason: "handled by phone", Compensate: true,
		}),
	}))

	if s.PendingApproval != nil {
		t.Errorf("PendingApproval = %+v, want nothing left to decide", s.PendingApproval)
	}
}

func TestFold_resumed_returnsAParkedRunToRunning(t *testing.T) {
	t.Parallel()

	// Parking is a pause, and the product says so in four places: raise the
	// ceiling and the run continues from the exact step it stopped at. There
	// was no way to say the ceiling had been raised, so every parked run was
	// parked for ever.
	s := mustFold(t, chain(t, domain.Step{
		Kind: domain.StepRunStarted, AgentID: "billing", Payload: []byte(`{}`),
	}, domain.Step{
		Kind:    domain.StepParked,
		Payload: payload(t, domain.ParkedPayload{Reason: "budget_exhausted"}),
	}, domain.Step{
		Kind:    domain.StepResumed,
		Payload: payload(t, domain.ResumedPayload{By: "ana", Note: "teto erguido"}),
	}))

	if s.Phase != PhaseRunning {
		t.Errorf("Phase = %v, want %v", s.Phase, PhaseRunning)
	}
	if !s.Resumable() {
		t.Error("Resumable() = false; no worker will ever pick it up")
	}
}

func TestFold_resumed_forgetsTheRefusalsThatCausedTheParking(t *testing.T) {
	t.Parallel()

	// The block counter exists to stop the platform arguing with a planner
	// that will not take no for an answer. Carried across a resume it is
	// evidence about a world that changed: the person resuming has just said
	// they fixed the thing, and the run would park again on its first refusal
	// instead of getting the attempts the supervision policy allows.
	blocked := domain.Step{
		Kind: domain.StepGateDecided,
		Payload: payload(t, domain.GateDecidedPayload{
			Tool: "kb.search", Verdict: domain.VerdictBlock, Rule: "policy",
		}),
	}
	s := mustFold(t, chain(t,
		domain.Step{Kind: domain.StepRunStarted, AgentID: "suporte", Payload: []byte(`{}`)},
		blocked, blocked, blocked,
		domain.Step{Kind: domain.StepParked, Payload: payload(t, domain.ParkedPayload{Reason: "no_progress"})},
		domain.Step{Kind: domain.StepResumed, Payload: payload(t, domain.ResumedPayload{By: "ana", Note: "política desligada"})},
	))

	if s.ConsecutiveBlocks != 0 {
		t.Errorf("ConsecutiveBlocks = %d, want the count forgotten", s.ConsecutiveBlocks)
	}
}

func TestFold_failedReadDoesNotCountAsRepeatedEvidence(t *testing.T) {
	t.Parallel()

	result := domain.ToolReturnedPayload{
		Tool: "kb.search", ResultDigest: ResultDigest([]byte(`{"same":true}`)), ResultBytes: 13,
	}
	steps := []domain.Step{{Kind: domain.StepRunStarted, AgentID: "suporte", Payload: []byte(`{}`)}}
	addRead := func(key string, returned domain.ToolReturnedPayload) {
		steps = append(steps,
			domain.Step{Kind: domain.StepToolCalled, IdemKey: key, Payload: payload(t, domain.ToolCalledPayload{
				Tool: "kb.search", Effect: domain.EffectRead,
			})},
			domain.Step{Kind: domain.StepToolReturned, Payload: payload(t, returned)},
		)
	}
	// One question polled five times, keyed as the runner keys a repeated read.
	addRead(pollKey(1), result)
	addRead(pollKey(2), result)
	failed := result
	failed.Failed = true
	addRead(pollKey(3), failed)
	addRead(pollKey(4), result)
	addRead(pollKey(5), result)

	s := mustFold(t, chain(t, steps...))
	if summary, stalled := s.stalledInvestigation(); stalled {
		t.Fatalf("stalled after a failed result reset the evidence: %+v", summary)
	}
}

// pollKey is the idempotency key the runner records for the nth completed read
// of one call: the base on the first, the base with a poll suffix after.
func pollKey(n int) string {
	if n == 1 {
		return "kb-search-same"
	}
	return fmt.Sprintf("kb-search-same%s%d", readPollSeparator, n)
}

func TestFold_resumedForgetsTheStalledInvestigation(t *testing.T) {
	t.Parallel()

	result := domain.ToolReturnedPayload{
		Tool: "kb.search", ResultDigest: ResultDigest([]byte(`{"same":true}`)), ResultBytes: 13,
	}
	steps := []domain.Step{{Kind: domain.StepRunStarted, AgentID: "suporte", Payload: []byte(`{}`)}}
	for _, key := range []string{pollKey(1), pollKey(2), pollKey(3)} {
		steps = append(steps,
			domain.Step{Kind: domain.StepToolCalled, IdemKey: key, Payload: payload(t, domain.ToolCalledPayload{
				Tool: "kb.search", Effect: domain.EffectRead,
			})},
			domain.Step{Kind: domain.StepToolReturned, Payload: payload(t, result)},
		)
	}
	steps = append(steps,
		domain.Step{Kind: domain.StepParked, Payload: payload(t, domain.ParkedPayload{Reason: "investigation_stalled"})},
		domain.Step{Kind: domain.StepResumed, Payload: payload(t, domain.ResumedPayload{By: "ana", Note: "refined query"})},
	)

	s := mustFold(t, chain(t, steps...))
	if summary, stalled := s.stalledInvestigation(); stalled {
		t.Fatalf("stalled investigation survived a person's intervention: %+v", summary)
	}
}

func TestFold_wallClock_accumulatesFromTheRunsOwnInstants(t *testing.T) {
	t.Parallel()

	// A budget covers an amount, a number of steps, a number of tool calls
	// and wall-clock time, and all four are checked at the Gate (PRD FO-03).
	// Three of them were. Nothing ever measured how long a run had been going,
	// so `wall_clock_ms` in a specification was a ceiling an author could
	// write, the API would report, and no run would ever hit.
	steps := chain(t,
		domain.Step{Kind: domain.StepRunStarted, AgentID: "suporte", Payload: []byte(`{}`)},
		domain.Step{Kind: domain.StepPlanned, Payload: []byte(`{}`)},
	)
	steps[1].At = steps[0].At.Add(90 * time.Second)

	s := mustFold(t, steps)

	if s.Spent.WallClockMS != 90_000 {
		t.Errorf("Spent.WallClockMS = %d, want the 90s between the first step and the last",
			s.Spent.WallClockMS)
	}
	if s.Committed().WallClockMS != 90_000 {
		t.Errorf("Committed().WallClockMS = %d; the Gate never sees the elapsed time",
			s.Committed().WallClockMS)
	}
}

/*
One question, decided more than once, in every order.

The ledger refuses a second decision on the same request, so new runs never
hold these shapes. Old ones do, and the fold is what an auditor reads a year
later — so it has to answer for them, and give the same answer whichever of the
two steps landed first.

Folded by position rather than by what a decision named, two of these four were
wrong. A second approval ran `s.Approved = s.requested` again with nothing
requested and set the grant to nothing: the run returned to running, the
planner asked again, and nobody was told why. And refusing never touched the
grant, so a run approved and then refused carried permission past its own
refusal — with the phase already running, a worker could take the approved call
while the refusal was still being written.

Each order twice over, because a decision written before the sequence existed
names no request and has to keep meaning what it meant.
*/
func TestFold_oneRequestDecidedTwice_answersTheSameWhicheverLanded(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		order  string
		first  bool
		second bool
		grant  bool
	}{
		{"approved twice", true, true, true},
		{"approved then refused", true, false, false},
		{"refused then approved", false, true, false},
		{"refused twice", false, false, false},
	} {
		for _, form := range []struct {
			named string
			seq   int64
		}{
			{"naming the request", 2},
			// Written before the sequence was recorded. It could only have
			// meant whatever was open, and reading it any other way would
			// rewrite what a past decision decided.
			{"naming nothing", 0},
		} {
			s := mustFold(t, decidedTwice(t,
				domain.ApprovalDecidedPayload{Approved: c.first, By: "ana", AtSeq: form.seq},
				domain.ApprovalDecidedPayload{Approved: c.second, By: "bruno", AtSeq: form.seq},
			))

			held := s.Approved != nil
			if held != c.grant {
				t.Errorf("%s, %s: grant held = %v, want %v", c.order, form.named, held, c.grant)
			}
			if held && s.Approved.Tool != "crm.reply" {
				t.Errorf("%s, %s: approved = %+v, want the call that was asked about",
					c.order, form.named, s.Approved)
			}
		}
	}
}

// A decision about a question the run has moved past changes nothing. It is
// what a stale card in a channel produces, and it must not reopen a phase, a
// request or a grant.
func TestFold_decisionAboutAnEarlierRequest_changesNothing(t *testing.T) {
	t.Parallel()

	steps := chain(t, append(stripSeal(oneApproval(t)),
		domain.Step{Kind: domain.StepApprovalDecided,
			Payload: payload(t, domain.ApprovalDecidedPayload{Approved: true, By: "ana", AtSeq: 2})},
		domain.Step{Kind: domain.StepApprovalRequested,
			Payload: payload(t, domain.ApprovalRequestedPayload{Tool: "crm.refund", Reason: "second"})},
		// Somebody presses the button on the first card, long after.
		domain.Step{Kind: domain.StepApprovalDecided,
			Payload: payload(t, domain.ApprovalDecidedPayload{Approved: true, By: "bruno", AtSeq: 2})},
	)...)

	s := mustFold(t, steps)
	if s.Phase != PhaseAwaitingApproval {
		t.Errorf("phase = %v, want the second question still open", s.Phase)
	}
	if s.PendingApproval == nil || s.PendingApproval.Tool != "crm.refund" {
		t.Errorf("pending = %+v, want the second request untouched", s.PendingApproval)
	}
}

func oneApproval(t *testing.T) []domain.Step {
	t.Helper()
	return chain(t,
		domain.Step{Kind: domain.StepRunStarted},
		domain.Step{Kind: domain.StepApprovalRequested,
			Payload: payload(t, domain.ApprovalRequestedPayload{
				Tool: "crm.reply", Reason: "customer_reply",
			})},
	)
}

func decidedTwice(t *testing.T, first, second domain.ApprovalDecidedPayload) []domain.Step {
	t.Helper()
	return chain(t, append(stripSeal(oneApproval(t)),
		domain.Step{Kind: domain.StepApprovalDecided, Payload: payload(t, first)},
		domain.Step{Kind: domain.StepApprovalDecided, Payload: payload(t, second)},
	)...)
}

// The anchor for the two fold tests above: the same question, polled three
// times with the same answer and nothing between, is a stall. Without it, a
// rule that stopped matching would pass both of them.
func TestFold_sameReadPolledThreeTimesWithTheSameResult_stalls(t *testing.T) {
	t.Parallel()

	result := domain.ToolReturnedPayload{
		Tool: "kb.search", ResultDigest: ResultDigest([]byte(`{"same":true}`)), ResultBytes: 13,
	}
	steps := []domain.Step{{Kind: domain.StepRunStarted, AgentID: "suporte", Payload: []byte(`{}`)}}
	for n := 1; n <= maxRepeatedReadResults; n++ {
		steps = append(steps,
			domain.Step{Kind: domain.StepToolCalled, IdemKey: pollKey(n), Payload: payload(t, domain.ToolCalledPayload{
				Tool: "kb.search", Effect: domain.EffectRead,
			})},
			domain.Step{Kind: domain.StepToolReturned, Payload: payload(t, result)},
		)
	}

	s := mustFold(t, chain(t, steps...))
	if _, stalled := s.stalledInvestigation(); !stalled {
		t.Fatal("three identical polls with the same result did not stall")
	}
}

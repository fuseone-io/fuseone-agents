// Package engine interprets the fixed agent loop over the ledger.
//
// The loop has four states — plan, gate, execute, append — and the run's whole
// state is a fold over its recorded steps. That is what makes resume free: a
// worker that dies mid-run reloads the ledger and continues at the identical
// state, with no separate checkpoint to keep in sync (PRD NF-02).
package engine

import (
	"encoding/json"
	"fmt"

	"github.com/fuseone/agents/internal/domain"
)

/*
Folding the ledger into what a run is now.

Every projection in this platform is one of these: the trail, the cost, the
diagram, the report. None of them is stored, all of them are derived, and that
is what makes the record the only thing anybody has to trust (PRD AU-02).
*/
// Fold replays steps into a State. Steps must be contiguous and in order.
func Fold(steps []domain.Step) (State, error) {
	var s State
	for _, step := range steps {
		if err := s.Apply(step); err != nil {
			return State{}, err
		}
	}
	return s, nil
}

// Apply advances the state by exactly one step.
func (s *State) Apply(step domain.Step) error {
	if step.Seq != s.Seq+1 {
		return fmt.Errorf("engine: out-of-order step: got seq %d, want %d", step.Seq, s.Seq+1)
	}
	s.Seq = step.Seq
	s.Head = domain.StepRef{Seq: step.Seq, Kind: step.Kind}

	// Cost rides on the step itself, whatever the kind, so accounting can
	// never drift from the record it is derived from.
	s.Spent.Micros += step.Cost.Micros
	s.Spent.Tokens += step.Cost.TotalTokens()
	s.Spent.Steps++
	s.Labels = s.Labels.Union(step.Labels)

	// How long the run has been going, measured from its own trail rather
	// than from a clock the worker holds. A run that crossed a restart, or
	// that resumed hours after parking, has to arrive at the Gate with its
	// real elapsed time — and the only record of that is the instants the
	// steps were sealed with (PRD FO-03).
	if s.startedAt.IsZero() {
		s.startedAt = step.At
	}
	s.Spent.WallClockMS = step.At.Sub(s.startedAt).Milliseconds()

	if step.IdemKey != "" {
		if s.executed == nil {
			s.executed = make(map[string]struct{})
		}
		s.executed[step.IdemKey] = struct{}{}
	}

	s.noteWorkItem(step)
	return s.applyKind(step)
}

func (s *State) applyKind(step domain.Step) error {
	switch step.Kind {
	case domain.StepRunStarted:
		var p domain.RunStartedPayload
		if err := decode(step, &p); err != nil {
			return err
		}
		s.RunID = step.RunID
		s.Scope = step.Scope
		s.AgentID = step.AgentID
		s.VersionID = step.VersionID
		s.OnBehalfOf = step.OnBehalfOf
		s.ContextArtifacts = p.ContextArtifacts
		s.NoticeDestinations = p.NoticeDestinations
		s.Chain = domain.ChainPosition{Trigger: p.Trigger, Chain: p.Chain}
		if p.Ticket != nil {
			if !p.Ticket.Valid() {
				return fmt.Errorf("engine: invalid ticket context at seq %d", step.Seq)
			}
			s.Ticket = *p.Ticket
		}
		s.Phase = PhaseRunning

	case domain.StepBudgetReserved:
		var p domain.BudgetReservedPayload
		if err := decode(step, &p); err != nil {
			return err
		}
		s.Reserved.Micros += p.Micros
		s.Reserved.Tokens += p.Tokens

	case domain.StepBudgetReconciled:
		var p domain.BudgetReconciledPayload
		if err := decode(step, &p); err != nil {
			return err
		}
		s.Reserved.Micros -= p.ReleasedMicros
		s.Reserved.Tokens -= p.ReleasedTokens

	case domain.StepToolCalled:
		// The grant is spent. Holding it would let a resumed run make the
		// approved call a second time.
		s.Approved = nil
		var p domain.ToolCalledPayload
		if err := decode(step, &p); err != nil {
			return err
		}
		s.Spent.ToolCalls++
		s.Called = append(s.Called, p.Tool)
		s.PendingTool = p.Tool
		s.pendingCallSeq = step.Seq
		s.replay.pendingArgs = p.ArgsDigest
		s.pendingIdemKey = step.IdemKey
		s.pendingEffect = p.Effect
		s.Phase = PhaseAwaitingTool
		s.recordInvestigationCall(p, step.IdemKey)
		// A call that reached the Gate's far side is progress, whatever it
		// returns: the planner is no longer stuck on a refusal.
		s.ConsecutiveBlocks = 0
		s.ConsecutiveSkips = 0

	case domain.StepToolReturned:
		var p domain.ToolReturnedPayload
		if err := decode(step, &p); err != nil {
			return err
		}
		if s.pendingIdemKey != "" && p.ErrorCode != unknownOutcomeAfterRestart {
			if s.completed == nil {
				s.completed = make(map[string]domain.Effect)
			}
			s.completed[s.pendingIdemKey] = s.pendingEffect
			// Only a call recorded as a read can open another poll attempt. A
			// missing legacy effect and a completed write both fail closed even if
			// the current catalogue later classifies the tool as a read.
			if s.pendingEffect == domain.EffectRead {
				if s.completedReads == nil {
					s.completedReads = make(map[string]int)
				}
				s.completedReads[readIdempotencyBase(s.pendingIdemKey)]++
			}
		}
		s.pendingIdemKey = ""
		s.pendingEffect = domain.EffectUnknown
		s.replay.consumed = max(s.replay.consumed, p.Replayed)
		s.recordInvestigationResult(p)
		s.PendingTool = ""
		s.pendingCallSeq = 0
		s.waiting, s.supplied = nil, nil
		s.Phase = PhaseRunning

	case domain.StepEffectReconciled:
		var p domain.EffectReconciledPayload
		if err := decode(step, &p); err != nil {
			return err
		}
		if p.Tool == "" || p.ForSeq <= 0 || p.ResultRef == "" ||
			p.ResultDigest == "" || p.ResultBytes < 0 || (p.Failed != (p.ErrorCode != "")) {
			return fmt.Errorf("engine: invalid reconciled effect at seq %d", step.Seq)
		}
		// Audit only. The call already returned unknown or the run moved on;
		// changing its current phase here would resurrect or mis-pair that run.

	case domain.StepApprovalRequested:
		var p domain.ApprovalRequestedPayload
		if err := decode(step, &p); err != nil {
			return err
		}
		s.PendingApproval = &PendingApproval{
			Tool: p.Tool, Rule: p.Rule, Reason: p.Reason,
			AtSeq: step.Seq, Effect: p.Effect, At: step.At,
		}
		if p.Evidence != nil {
			s.PendingApproval.Evidence = *p.Evidence
		}
		s.requested = &ApprovedCall{
			Tool: p.Tool, ArgsRef: p.ArgsRef, ArgsDigest: p.ArgsDigest,
			ContractDigest: p.ContractDigest, AtSeq: step.Seq,
		}
		if p.Evidence != nil {
			s.requested.Evidence = *p.Evidence
		}
		s.Phase = PhaseAwaitingApproval

	case domain.StepApprovalDecided:
		var p domain.ApprovalDecidedPayload
		if err := decode(step, &p); err != nil {
			return err
		}
		s.decide(p)

	case domain.StepWorldAwaited, domain.StepWorldSupplied, domain.StepRehearsalDecided:
		return s.foldRehearsal(step)
	case domain.StepReplayDiverged:
		s.replay.diverged = true

	case domain.StepParked:
		s.Phase = PhaseParked

	case domain.StepResumed:
		// Back to running at the sequence it stopped at. Nothing is replayed:
		// the run's spend, its calls and its taint are all the fold of the
		// steps before this one, and they stand.
		//
		// The refusal count is the exception, because it is not a fact about
		// the run — it is evidence about a world that has just changed. The
		// person resuming has said they fixed the thing; carrying the count
		// would park the run again on its first refusal instead of giving it
		// the attempts the supervision policy allows.
		s.ConsecutiveBlocks = 0
		s.ConsecutiveSkips = 0
		s.resetInvestigation()
		s.Phase = PhaseRunning

	case domain.StepRunFinished:
		s.PendingApproval, s.requested, s.Approved = nil, nil, nil
		s.Phase = PhaseFinished

	case domain.StepGateDecided:
		var p domain.GateDecidedPayload
		if err := decode(step, &p); err != nil {
			return err
		}
		switch {
		case p.Verdict == domain.VerdictDuplicate:
			s.ConsecutiveSkips++
			s.ConsecutiveBlocks = 0
		case !p.Verdict.Executable() && p.Verdict != domain.VerdictRequireApproval:
			s.ConsecutiveBlocks++
			s.ConsecutiveSkips = 0
		}

	case domain.StepAbandoned:
		var p domain.AbandonedPayload
		if err := decode(step, &p); err != nil {
			return err
		}
		// Nothing left to decide. A run that ended still carrying a pending
		// approval asks somebody to rule on a call that will never happen,
		// and the console offers them the button to do it.
		s.PendingApproval, s.requested, s.Approved = nil, nil, nil
		// The decision is made either way. What differs is whether anything
		// still has to be undone before the run can be called over.
		s.Phase = PhaseFailed
		if p.Compensate {
			s.Phase = PhaseCompensating
		}

	case domain.StepFailed:
		s.PendingApproval, s.requested, s.Approved = nil, nil, nil
		s.Phase = PhaseFailed

	case domain.StepPlanned:
		s.Planned = true

	case domain.StepModelFallback:
		return s.applyFallback(step)

	case domain.StepWorkItemLinked:
		return s.applyWorkItemLink(step)

	case domain.StepCompensationStarted, domain.StepCompensated, domain.StepWorkItemClaimed:
		// Recorded for the trail; they carry no state transition of their own.
		// A claim least of all: the ledger judges every attempt (#206).

	default:
		return fmt.Errorf("engine: unhandled step kind %q", step.Kind)
	}
	return nil
}

func decode(step domain.Step, into any) error {
	if len(step.Payload) == 0 {
		return nil
	}
	if err := json.Unmarshal(step.Payload, into); err != nil {
		return fmt.Errorf("engine: decode %s payload at seq %d: %w", step.Kind, step.Seq, err)
	}
	return nil
}

/*
decide applies one decision to the question it was about.

Folded by position, a second decision ran the same lines again: `Approved` was
set from a request that had already been cleared, so approving twice destroyed
the grant, and refusing never touched it, so a run approved and then refused
carried permission past its own refusal.

The ledger refuses a second decision on one request now, so a new run cannot
hold either shape. This is what the fold owes the runs that already do — and
what makes the answer the same whatever order the steps landed in, which is the
only kind of answer worth reading a year later.
*/
func (s *State) decide(p domain.ApprovalDecidedPayload) {
	if s.answers(p) {
		// A refusal carries nothing forward: the planner sees it in the
		// transcript and chooses again, which is the point of asking. What it
		// does not touch is a grant left over from an earlier request — that
		// call was approved and nobody refused it, and clearing it here would
		// withdraw permission on the strength of an answer about something
		// else.
		if p.Approved {
			s.requested.DecidedBy = p.By
			s.Approved = s.requested
		}
		s.PendingApproval, s.requested = nil, nil
		s.Phase = PhaseRunning
		return
	}

	/*
		A decision about a question this run has moved past.

		It reopens nothing: not the phase, not the request, and not a grant —
		which is what a stale card in a channel produces and what must not
		restart a run that has gone on without it.

		A refusal is the exception, and it closes rather than opens. One that
		names the grant still outstanding removes it, and so does one that
		names nothing at all: a refusal that cannot say what it refused, with
		something approved and uncalled, is only safe read as being about that.
	*/
	if !p.Approved && s.Approved != nil && (p.AtSeq == 0 || p.AtSeq == s.Approved.AtSeq) {
		s.Approved = nil
	}
}

// answers reports that this decision is about the question now open.
//
// A decision written before the sequence was recorded names none, and stays
// readable: it could only have meant whatever was open when somebody wrote it,
// and that is what is open here.
func (s *State) answers(p domain.ApprovalDecidedPayload) bool {
	if s.PendingApproval == nil {
		return false
	}
	return p.AtSeq == 0 || p.AtSeq == s.PendingApproval.AtSeq
}

// Package engine interprets the fixed agent loop over the ledger.
//
// The loop has four states — plan, gate, execute, append — and the run's whole
// state is a fold over its recorded steps. That is what makes resume free: a
// worker that dies mid-run reloads the ledger and continues at the identical
// state, with no separate checkpoint to keep in sync (PRD NF-02).
package engine

import (
	"time"

	"context"
	"fmt"

	"github.com/fuseone/agents/internal/domain"
)

// Ledger is the storage this package needs. It is declared here, by the
// consumer; implementations in package ledger satisfy it structurally, so
// ledger never imports engine.
type Ledger interface {
	Append(ctx context.Context, s domain.Step) (domain.Step, error)
	// AppendIfHead seals a step only onto the head it was decided against,
	// refusing with domain.ErrHeadMoved when the run moved in between. It is
	// what fences a worker that keeps acting on a run a successor took over:
	// lease renewal only notices the loss at the next tick, while the head
	// check refuses the stale write at the moment it happens.
	AppendIfHead(ctx context.Context, head domain.StepRef, s domain.Step) (domain.Step, error)
	// AppendIfLeaseAndHead additionally refuses the write with
	// domain.ErrLeaseLost when epoch is no longer the run's current lease —
	// the fence a worker that acts between renewal ticks cannot cross. A zero
	// head fences on the lease alone.
	AppendIfLeaseAndHead(ctx context.Context, epoch int64, head domain.StepRef, s domain.Step) (domain.Step, error)
	// Fence is the synchronous form of the same question, asked immediately
	// before an effect leaves the process: an append can be refused after the
	// fact, an external call cannot.
	Fence(ctx context.Context, runID domain.RunID, epoch int64, head domain.StepRef) error
	Read(ctx context.Context, runID domain.RunID, fromSeq int64) ([]domain.Step, error)
	Head(ctx context.Context, runID domain.RunID) (domain.Step, error)
}

// Phase is what the run is doing right now.
type Phase uint8

const (
	PhaseUnstarted Phase = iota
	PhaseRunning
	PhaseAwaitingApproval
	PhaseAwaitingTool
	PhaseParked
	PhaseFinished
	// PhaseCompensating is a run a person ended whose undoing is still being
	// carried out. Claimable, because the undos are real tool calls and the
	// worker pool is what runs those.
	PhaseCompensating
	// PhaseFailed is the other ending. Parking is a pause and resumes; this
	// one does not — it is the run somebody decided cannot go on, after what
	// it left standing was compensated (PRD SE-08).
	PhaseFailed
	// PhaseAwaitingWorld is a rehearsal waiting for its author to answer a call for the
	// world (NT-018 phase 4). Not claimable: no worker holds it while the author thinks.
	PhaseAwaitingWorld
)

var phaseNames = [...]string{"unstarted", "running", "awaiting_approval", "awaiting_tool", "parked", "finished", "compensating", "failed", "awaiting_world"}

func (p Phase) String() string {
	if int(p) < len(phaseNames) {
		return phaseNames[p]
	}
	return fmt.Sprintf("phase(%d)", uint8(p))
}

// PendingApproval is a suspended action waiting on a human.
type PendingApproval struct {
	Tool   domain.ToolID
	Rule   string
	Reason string
	AtSeq  int64
	// Effect and At are what an approver decides on: what the call does to the
	// world, and how long it has been waiting for them.
	Effect   domain.Effect
	At       time.Time
	Evidence domain.ApprovalEvidence
}

// ApprovedCall is the exact call a person cleared.
//
// Exact on purpose. A grant is for one tool, one set of arguments and one
// server-owned contract. Executing anything else on the strength of it would
// be the platform doing something nobody agreed to — the failure this whole
// queue exists to prevent.
type ApprovedCall struct {
	Tool           domain.ToolID
	ArgsRef        string
	ArgsDigest     string
	ContractDigest string
	Evidence       domain.ApprovalEvidence
	// AtSeq is the approval_requested step it answers.
	AtSeq     int64
	DecidedBy domain.UserID
}

// State is the run reconstructed from its ledger. Every field is derived; none
// is authoritative on its own.
type State struct {
	RunID      domain.RunID
	Scope      domain.Scope
	AgentID    domain.AgentID
	VersionID  domain.VersionID
	OnBehalfOf domain.UserID

	Seq   int64
	Phase Phase
	// Head is the last step this state was folded through. Appends are made
	// conditional on it, so a decision taken against a run that has since
	// moved — another worker's turn, an approval, an abandonment — is refused
	// instead of sealed onto history it never saw.
	Head domain.StepRef

	// Spent is settled consumption; Reserved is outstanding reservations that
	// have not been reconciled yet. The Gate checks Committed, never Spent.
	Spent    domain.Consumption
	Reserved domain.Consumption

	// Labels is the accumulated taint of the run context. It only grows.
	Labels domain.Labels
	// ContextArtifacts are the event-supplied references this run may read
	// through the platform-owned context tool. The set is sealed on
	// run_started and never grows from model text.
	ContextArtifacts []domain.ContextArtifact
	// NoticeDestinations are the rooms this run may notify, sealed on
	// run_started (NT-022). The model picks one by name; nothing it writes
	// adds to the list.
	NoticeDestinations []domain.NoticeDestination
	// Ticket is the support request revision sealed when this run opened.
	// Zero means this run did not originate from the ticket workflow.
	Ticket domain.TicketContext
	// Chain is where this run stands among runs events opened: what opened
	// it and the chain an event sealed on run_started (#203).
	Chain domain.ChainPosition

	// Called is every tool this run has reached the far side of the Gate
	// with, in order. It is what advances a run through its declared steps:
	// the proposal moves it forward, so nothing has to judge whether a stage
	// is finished.
	Called []domain.ToolID
	// Planned records that the model has already had its first turn. Platform
	// preflight helpers, such as the initial memory lookup, only run before
	// that point; once a plan exists they must not reappear just because the
	// helper itself was skipped.
	Planned bool
	// Fallback is the switch this run made away from its declared pair, nil
	// while it has made none. Once set, every later planning call uses the
	// fallback: no alternating mid-reasoning, no paying the cache twice.
	Fallback *domain.ModelFallbackPayload

	PendingApproval *PendingApproval
	// Approved is a call a person cleared and the loop has not made yet.
	//
	// It exists because an approval has to survive the turn that granted it.
	// Without it the loop replans, the model proposes something else, and the
	// Gate — which never saw the grant — asks again: the approval decided
	// nothing and the run loops until it parks.
	Approved *ApprovedCall
	// workItem is what a work-item link may rest on (#204); see workItemFacts.
	workItem workItemFacts
	// PendingTool is set while a tool call is recorded but its result is not.
	// A run loaded in that shape crashed mid-call, and the outcome is unknown.
	PendingTool domain.ToolID

	// ConsecutiveBlocks counts refusals since the last call that went through.
	// A refusal is fed back to the planner so it can choose differently; this
	// is how the platform notices that it did not.
	ConsecutiveBlocks int
	// ConsecutiveSkips counts recognised duplicate effects since the last call
	// that went through or the last real refusal. A duplicate is not a refusal,
	// but repeating it forever is still no progress.
	ConsecutiveSkips int

	// startedAt is the first step's instant, held so elapsed time is a fact of
	// the trail rather than of whichever worker happens to be running.
	startedAt time.Time

	// requested is the call the pending approval is about, held between the
	// request and the decision so the grant can name what it granted.
	requested *ApprovedCall

	// executed holds the idempotency keys the ledger has already recorded, so
	// a resumed run can distinguish a recorded call from a new one (PRD DE-16).
	executed map[string]struct{}
	// completed holds the recorded effect for calls whose real tool_returned
	// step reached the ledger. A completed read may be polled again only while
	// both the ledger and current catalogue still classify it as a read. This
	// fails closed across reclassification; an orphan has no entry at all.
	completed map[string]domain.Effect
	// completedReads counts completed attempts by canonical call identity. It
	// lets the next poll derive a new deterministic ledger key while a replay
	// of an orphan derives the same key and remains blocked.
	completedReads map[string]int
	pendingIdemKey string
	pendingEffect  domain.Effect
	// pendingCallSeq is the tool_called step still waiting for its result.
	pendingCallSeq int64
	// waiting is the world_awaited a rehearsal stands at; supplied, the author's answer
	// not yet recorded as the call's result (NT-018 phase 4).
	waiting  *worldWait
	supplied *domain.WorldSuppliedPayload
	// replay is how far a replayed case has followed its world (NT-018 phase 5).
	replay replayFold

	pendingInvestigation *investigationCall
	investigation        investigationStreak
}

// Committed is settled spend plus outstanding reservations. This is the figure
// the Gate compares against the budget: checking Spent alone leaves a window
// in which parallel steps overshoot the ceiling (PRD FO-01).
func (s State) Committed() domain.Consumption {
	return domain.Consumption{
		Micros:      s.Spent.Micros + s.Reserved.Micros,
		Tokens:      s.Spent.Tokens + s.Reserved.Tokens,
		ToolCalls:   s.Spent.ToolCalls,
		Steps:       s.Spent.Steps,
		WallClockMS: s.Spent.WallClockMS,
	}
}

// AlreadyExecuted reports whether the ledger already records this idempotency
// key, meaning the effect happened and must not be repeated.
func (s State) AlreadyExecuted(key string) bool {
	_, ok := s.executed[key]
	return ok
}

// CompletedAs reports whether a real tool result reached the ledger with the
// named effect. The synthetic result used to close an orphan does not count.
func (s State) CompletedAs(key string, effect domain.Effect) bool {
	recorded, ok := s.completed[key]
	return ok && recorded == effect
}

func (s State) completedReadCount(key string) int {
	return s.completedReads[key]
}

// Terminal reports whether the run has ended for good. Parked runs are not
// terminal: they are suspended and resumable.
func (s State) Terminal() bool {
	return s.Phase == PhaseFinished || s.Phase == PhaseFailed
}

// Resumable reports whether a worker may pick this run up and continue it.
func (s State) Resumable() bool {
	switch s.Phase {
	case PhaseRunning, PhaseAwaitingTool, PhaseParked, PhaseCompensating:
		return true
	}
	return false
}

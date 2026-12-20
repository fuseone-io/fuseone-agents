package domain

import (
	"fmt"
	"time"
)

// Typed payloads for each step kind. They are the ledger's on-disk contract:
// an auditor reading run_steps five years from now decodes these, so treat a
// change to any field as a schema migration, not a refactor.
//
// Bulky content — prompts, tool arguments, tool results — is not stored here.
// Payloads carry a reference plus a digest, and the content itself lives in
// object storage (PRD AU-04). Arguments frequently contain personal data, and
// inlining them would make retention impossible to honour.

type RunStartedPayload struct {
	Trigger  string `json:"trigger"`
	InputRef string `json:"input_ref,omitempty"`

	// Simulated marks a run that never called a tool: the Gate decided, the
	// ledger recorded, and the tool layer answered with nothing. It is in the
	// ledger so the trail, the diagram and the verifier read it unchanged,
	// and every projection excludes it so it is never counted as production.
	Simulated bool `json:"simulated,omitempty"`
	// Simulation names the batch this run belonged to, so a report can find
	// its cases again. Both fields are written from one input by the opener:
	// two marks somebody could set independently is two marks that disagree,
	// and the disagreement that matters is a simulated run a worker claims.
	Simulation string `json:"simulation,omitempty"`
	// Case names the regression case this run replays, when it replays one.
	// The battery matches an expectation to a run by this rather than by
	// position: runs are folded in the order the ledger holds them, which is
	// not the order a corpus was written in, and checking case three against
	// case one's correction reports a failure nobody can act on while hiding
	// a real one.
	Case string `json:"case,omitempty"`
	// DatasetVersion is the version of the corpus this run belongs to, so that a
	// battery can be read against what it ran and not against the corpus as it is by
	// then. Zero is a battery recorded before versions, which has no pin and is not
	// given one: inventing which version it ran would be worse than admitting that
	// nobody knows.
	DatasetVersion int64 `json:"dataset_version,omitempty"`
	// Experiment names the experiment this simulated run belongs to, and is what keeps it
	// from ever counting as a battery, whatever its configuration (NT-015).
	Experiment       string            `json:"experiment,omitempty"`
	ExperimentConfig *ExperimentConfig `json:"experiment_config,omitempty"`
	// ExperimentRepetitions is how many times the experiment runs each case. Recorded on
	// every run with the rest of the intention, so a retry can read what the first attempt
	// asked for from any run it opened, and run that rather than whatever it asks today.
	ExperimentRepetitions int `json:"experiment_repetitions,omitempty"`
	// Judge marks a judge run and names the judgment it belongs to (NT-016). Known to
	// every reader and worker one release before anything writes it.
	Judge *JudgeOpening `json:"judge,omitempty"`
	// Rehearsal marks a live rehearsal: a simulated run of a candidate on one case
	// the author typed (NT-018). It carries everything a battery run does, so this
	// mark is what keeps it from counting as one. Known to every reader one release
	// before anything writes it.
	Rehearsal bool `json:"rehearsal,omitempty"`
	// SealID names the candidate this simulated run executes, an agent_seals id
	// (NT-018 phase 2). Honoured only on an experiment's or a rehearsal's
	// simulated run; any other run naming one fails before the model is called.
	// Known to every reader one release before anything writes it.
	SealID string `json:"seal_id,omitempty"`
	// AuthoringThread is the workbench thread a rehearsal came from, so that
	// erasing the thread reaches the runs it opened.
	AuthoringThread string `json:"authoring_thread,omitempty"`

	// Origin is where the ask came from, when it came from a conversation.
	Origin *RunOrigin `json:"origin,omitempty"`
	// Ticket is the platform-owned support request this run may advance. It is
	// sealed here so neither model arguments nor a later configuration read can
	// change the requester or revision behind an approved effect.
	Ticket *TicketContext `json:"ticket,omitempty"`
	// ContextArtifacts is the bounded context contract an event supplied to
	// this run. It names claim-checks the platform may read through
	// $fuseone.context.read; it is not content and not an invitation to fetch
	// arbitrary source-run bytes.
	ContextArtifacts []ContextArtifact `json:"context_artifacts,omitempty"`
	// NoticeDestinations are the rooms this run may notify through
	// $fuseone.notify, as they stood when it started (NT-022). The list decides
	// what the model is offered; every notice is still checked against the
	// room's current configuration when it is queued and before it is sent.
	NoticeDestinations []NoticeDestination `json:"notice_destinations,omitempty"`
	// SourceRun names the recorded run whose input seeded this one, when an
	// operator opened it from that run (#16). By id only: the source's
	// approvals, reservations and outcome are its own, and nothing of them
	// travels here.
	SourceRun RunID `json:"source_run,omitempty"`
	// Chain is where this run stands among runs events opened one after
	// another, when an event opened it (#203). Absent on every other run,
	// which is the root of any chain its events start.
	Chain *EventChain `json:"chain,omitempty"`
	// WorkItem is the card this run is attributed to by how it was opened
	// (#204, slice 3): attribution only, never a claim. See RunWorkItem.
	WorkItem *RunWorkItem `json:"work_item,omitempty"`
}

/*
RunOrigin is the conversation an ask arrived in, sealed on the opening step.

It is here and not in the content because it is what the run *is*, not what the
run is about: a reply belongs to the message that asked, and a reply addressed
from anywhere else is the platform choosing a recipient. Sealed once, at the
start, so the reach of a reply is fixed by provenance rather than by a rule
somebody has to remember to write (NT-005 §3).

Without it the answer to "why did this agent do that" is a screenshot. With it
the trail names the conversation, the message and the thread, and an auditor
reading it a year later can go and find what somebody typed — or find that it
was erased, which is also an answer.
*/
type RunOrigin struct {
	// Channel is the configured connection, never the vendor.
	Channel      string `json:"channel"`
	Conversation string `json:"conversation"`
	// Message is what the channel called the message that asked.
	Message string `json:"message,omitempty"`
	// Thread is where a reply belongs: the parent when the ask came inside
	// one, and the message itself when it started one.
	Thread string `json:"thread,omitempty"`
}

type PlannedPayload struct {
	Node        string `json:"node"`
	ProposalRef string `json:"proposal_ref,omitempty"`
	// Provider and Model are the pair this planning call requested, which is
	// not always the agent's: a step may name its own. ServedModel records a
	// provider or gateway substitution and is omitted when the response agrees
	// with the request. Cost and price provenance belong to the served model's
	// configured rate, falling back to the requested rate when it is unknown.
	Provider    string `json:"provider,omitempty"`
	Model       string `json:"model,omitempty"`
	ServedModel string `json:"servedModel,omitempty"`
	Effort      string `json:"effort,omitempty"`
	// Price says whether this planning call had an installation rate behind the
	// tokens it recorded. Cost.Micros stays the accounting number; this is the
	// provenance that lets a screen distinguish "unknown price" from "configured
	// zero" and "rounded below one micro".
	Price *ModelPriceUse `json:"price,omitempty"`
	// Prompt describes what the platform put in front of the model for this
	// planning call. It is measured while assembling the request, before the
	// provider tokenises it, so the unit is content bytes rather than tokens.
	// Cost remains the provider-reported token and money record.
	Prompt *PromptInputBreakdown `json:"prompt,omitempty"`
	// UnavailableTools is the envelope tools the worker could not describe to
	// the model for this call — their server was removed or disabled. The
	// model was told the same thing, so a run that proceeded without part of
	// its pack says so here rather than only in its own prose.
	UnavailableTools []string `json:"unavailableTools,omitempty"`
	// ClosedTools is what forward movement had put behind this planning call:
	// tools reachable only in steps before the one the run is at. An envelope
	// narrowed by advancement reads exactly like an outage to anyone the
	// trail does not tell (#152).
	ClosedTools []string `json:"closedTools,omitempty"`
	// AwaitingRuling is the envelope tools withheld from this planning call
	// because nobody has classified them, or their ruling went stale
	// (NT-023). Separate from UnavailableTools, whose server is gone: a
	// ruling brings these back, and the Curator's panel counts runs by it.
	AwaitingRuling []string `json:"awaitingRuling,omitempty"`
}

const (
	ModelPriceMissing    = "missing"
	ModelPriceConfigured = "configured"
)

type ModelPriceUse struct {
	Status string `json:"status"`
	// NonZeroApplied is true when at least one token class used by this planning
	// call had a non-zero configured rate. If Cost.Micros is still zero, the
	// explanation is precision rather than a missing or deliberately zero rate.
	NonZeroApplied bool `json:"non_zero_applied,omitempty"`
}

// PromptInputBreakdown is the model input's composition by source.
//
// This is measurement, not accounting: fields are content bytes the platform
// itself assembled, and no field is converted to money. The provider's usage
// remains the only source of token counts.
type PromptInputBreakdown struct {
	Unit string `json:"unit"`

	Instructions int64 `json:"instructions,omitempty"`
	Platform     int64 `json:"platform,omitempty"`
	Input        int64 `json:"input,omitempty"`
	Notes        int64 `json:"notes,omitempty"`
	ToolSchemas  int64 `json:"tool_schemas,omitempty"`

	ToolArguments int64 `json:"tool_arguments,omitempty"`
	ToolResults   int64 `json:"tool_results,omitempty"`

	ToolArgumentsByTool map[ToolID]int64 `json:"tool_arguments_by_tool,omitempty"`
	ToolResultsByTool   map[ToolID]int64 `json:"tool_results_by_tool,omitempty"`

	// ToolResultsElided is what compaction removed before these results were
	// sent, in content bytes, counted at the cut. It is not part of Total:
	// Total is what the model received, and adding what it did not receive
	// would make the composition describe a prompt that was never sent.
	ToolResultsElided int64 `json:"tool_results_elided,omitempty"`
	// ToolResultsElidedByTool names which tool the saving came from, so
	// compacting the next one is a decision rather than a guess.
	ToolResultsElidedByTool map[ToolID]int64 `json:"tool_results_elided_by_tool,omitempty"`

	Total int64 `json:"total,omitempty"`

	// Digests fingerprint the tools and stable system blocks as they went on
	// the wire.
	Digests *PromptDigests `json:"digests,omitempty"`
}

type GateDecidedPayload struct {
	Tool    ToolID  `json:"tool"`
	Effect  Effect  `json:"effect"`
	Verdict Verdict `json:"verdict"`
	Rule    string  `json:"rule,omitempty"`
	// Reason is a message key resolved through i18n, never a localised string.
	Reason string `json:"reason,omitempty"`
	// PolicyCode names which authored rule produced this. Without it every
	// policy decision records "policy" and nobody can count what one rule did
	// or tell two of them apart.
	PolicyCode string `json:"policy_code,omitempty"`
	// Guarded names the declaration a guarded write qualified under (NT-022).
	// Absent for every other call, and on a step decided before it was
	// recorded.
	Guarded ToolID `json:"guarded,omitempty"`
	// Monitored are rules that matched while watching. They changed nothing,
	// and the trail says so — otherwise a screen shows a rule denying things
	// beside a run that carried on, and somebody spends an afternoon on it.
	Monitored []MonitoredPolicy `json:"monitored,omitempty"`
	// Duplicate names the earlier step that recorded the same semantic effect.
	// It is only present when the platform knows the source; older per-run
	// idempotency can still recognise a duplicate without a cross-run pointer.
	Duplicate *DuplicateEffect `json:"duplicate,omitempty"`

	// Stage is how far the agent was trusted when this was decided. Recorded
	// because it is state beside the specification rather than in it: it
	// changes on an afternoon, and a decision replayed under today's trust is
	// not the decision that was made (PRD AU-07).
	Stage Stage `json:"stage,omitempty"`

	// ToolScope is where the tool belonged when this was decided (NT-019).
	// Recorded for the same reason as Stage: a server can move or go, and a
	// replay must ask the question the run asked. Absent on a step decided
	// before the Gate judged scope.
	ToolScope *RecordedScope `json:"tool_scope,omitempty"`
	// ToolShared are the areas the tool was shared with when this was decided
	// (NT-020), so a replay rebuilds the reach the run was judged on. Ids
	// only; absent when the tool was shared with none.
	ToolShared []RecordedScope `json:"tool_shared,omitempty"`
	// Builtin names the built-in checks that ruled, apart from the authored
	// set PolicyHash names: a replay under other checks is not a replay.
	// Absent on a step decided before it was recorded.
	Builtin string `json:"builtin,omitempty"`

	// Labels is the taint the arguments carried, and ArgsDigest identifies
	// them without holding them.
	//
	// Recorded because a decision is only re-evaluable if its inputs were
	// written down (AU-08): a record of the outcome alone can be replayed and
	// never re-decided. The arguments themselves are deliberately not copied
	// here — they carry whatever the case carries, and creating a second copy
	// of personal data to enable a reporting feature is the wrong trade. What
	// that costs is exact: a policy reading argument content cannot be
	// re-evaluated against a past decision, and the replay says so rather
	// than reporting it unchanged.
	Labels     Labels `json:"labels,omitempty"`
	ArgsDigest string `json:"args_digest,omitempty"`
	// ContractDigest identifies server-owned execution configuration that was
	// not part of the model's arguments, such as a registered SQL template.
	ContractDigest string `json:"contract_digest,omitempty"`

	// Budget is recorded only when the budget check blocks. "Budget" covers
	// money, tokens, calls, steps and wall clock; without the dimension and
	// numbers the trail says "ceiling" beside R$0.00 and sends the operator
	// to the wrong screen.
	Budget    *Consumption `json:"budget,omitempty"`
	Committed *Consumption `json:"committed,omitempty"`
	Estimate  *Consumption `json:"estimate,omitempty"`
	Projected *Consumption `json:"projected,omitempty"`
	Breached  string       `json:"breached,omitempty"`
}

type DuplicateEffect struct {
	RunID RunID `json:"run_id,omitempty"`
	Seq   int64 `json:"seq,omitempty"`
}

type BudgetReservedPayload struct {
	Micros int64 `json:"micros,omitempty"`
	Tokens int64 `json:"tokens,omitempty"`
}

// BudgetReconciledPayload releases a reservation. Current runs record the
// tool's spent Cost on tool_returned so a crash before reconciliation does not
// erase the spend; these fields hold what is being given back.
type BudgetReconciledPayload struct {
	ReleasedMicros int64 `json:"released_micros,omitempty"`
	ReleasedTokens int64 `json:"released_tokens,omitempty"`
}

type ToolCalledPayload struct {
	Tool    ToolID `json:"tool"`
	Effect  Effect `json:"effect"`
	ArgsRef string `json:"args_ref,omitempty"`
	// ArgsDigest lets an auditor prove which arguments were used without the
	// ledger holding them.
	ArgsDigest string `json:"args_digest,omitempty"`
	// ContractDigest pins server-owned execution configuration at the call.
	ContractDigest string `json:"contract_digest,omitempty"`
}

type ToolReturnedPayload struct {
	Tool      ToolID `json:"tool"`
	ResultRef string `json:"result_ref,omitempty"`
	// ResultDigest and ResultBytes identify the complete result returned by the
	// tool, before an installation content limit may retain only a prefix.
	// They do so without putting its contents in the ledger, and let supervision
	// distinguish a refined investigation from calls that produced no new evidence.
	ResultDigest string `json:"result_digest,omitempty"`
	ResultBytes  int64  `json:"result_bytes,omitempty"`
	Failed       bool   `json:"failed,omitempty"`
	ErrorCode    string `json:"error_code,omitempty"`
	// Cached says this run received a stored result instead of reaching the
	// tool server. The fresh ResultRef belongs to this run; the source fields
	// identify where the bytes first came from.
	Cached        bool  `json:"cached,omitempty"`
	CachedFromRun RunID `json:"cached_from_run,omitempty"`
	CachedFromSeq int64 `json:"cached_from_seq,omitempty"`
	// Context is present when the result came from the platform-owned context
	// reader. It links the use back to the source run and artifact digest.
	Context *ContextArtifact `json:"context,omitempty"`
	// PullRequest is the pull request a trusted create_pull_request answer named, and where from (#204).
	PullRequest *PullRequestStamp `json:"pull_request,omitempty"`
	// ForSeq is the tool_called step this result returns for, when steps stand between
	// them: a rehearsal's world_awaited and world_supplied (NT-018 phase 4). Absent, the
	// result returns for the step just before it, as every result written before did.
	ForSeq int64 `json:"for_seq,omitempty"`
	// Replayed is the position, from one, of the world entry this result handed back to a
	// replayed case (NT-018 phase 5). Absent, the result did not come from a world.
	Replayed int `json:"replayed,omitempty"`
}

// EffectReconciledPayload records the final truth learned after a write whose
// immediate outcome was unknown. It names the original call because this is
// an audit correction, not another model-visible tool return or another state
// transition in the run.
type EffectReconciledPayload struct {
	Tool         ToolID `json:"tool"`
	ForSeq       int64  `json:"for_seq"`
	ResultRef    string `json:"result_ref"`
	ResultDigest string `json:"result_digest"`
	ResultBytes  int64  `json:"result_bytes"`
	Failed       bool   `json:"failed,omitempty"`
	ErrorCode    string `json:"error_code,omitempty"`
}

type ApprovalRequestedPayload struct {
	Tool ToolID `json:"tool"`
	// Rule is the stable key of the check that demanded a human. The trail and
	// the inbox render it localised; Reason stays developer-facing English.
	Rule      string    `json:"rule,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	ExpiresAt time.Time `json:"expires_at,omitzero"`

	// What the approver is actually deciding about. Asking someone to
	// authorise a call without showing its arguments, its effect and what it
	// will cost is asking them to sign a blank page — and the record of the
	// decision would not say what was decided either.
	//
	// The arguments themselves stay in the content store: they carry whatever
	// the case carries, including personal data, and the ledger is kept for
	// years and read by people who have no business seeing it (AU-04).
	Effect         Effect      `json:"effect,omitempty"`
	ArgsRef        string      `json:"args_ref,omitempty"`
	ArgsDigest     string      `json:"args_digest,omitempty"`
	ContractDigest string      `json:"contract_digest,omitempty"`
	Estimate       Consumption `json:"estimate,omitzero"`
	// Labels are the taint the arguments carry. The approver needs to know
	// that a field came from an untrusted source, which is usually the whole
	// reason the call was escalated (SE-06).
	Labels Labels `json:"labels,omitempty"`
	// Evidence is a safe, erasable snapshot inspected by a platform-owned
	// tool before this decision was requested. Only its reference and digest
	// belong in the long-lived ledger; the snapshot may contain personal data.
	Evidence *ApprovalEvidence `json:"evidence,omitempty"`
}

// ApprovalEvidence binds a human decision to inspected content outside the
// ledger. Kind selects the fixed decoder used at a trusted edge; it is never
// a model-authored media type or schema name.
type ApprovalEvidence struct {
	Kind   string    `json:"kind"`
	Ticket TicketRef `json:"ticket"`
	Ref    string    `json:"ref"`
	Digest string    `json:"digest"`
}

func (e ApprovalEvidence) Empty() bool {
	return e.Kind == "" && !e.Ticket.Valid() && e.Ref == "" && e.Digest == ""
}

func (e ApprovalEvidence) Valid() bool {
	return e.Kind != "" && e.Ticket.Valid() && e.Ref != "" && e.Digest != ""
}

type ApprovalDecidedPayload struct {
	Approved bool   `json:"approved"`
	By       UserID `json:"by"`
	Note     string `json:"note,omitempty"`
	// AtSeq is the request this decision answers.
	//
	// Absent on steps written before it existed, and those stay readable: a
	// decision that names no request could only have meant the one that was
	// open when somebody wrote it. Everything written now names one, so a
	// decision arriving about a question the run has moved past can be told
	// apart from the one it is waiting on.
	AtSeq int64 `json:"at_seq,omitempty"`
	// StandingGrant is the standing approval that gave this decision on a
	// person's behalf (#192), set only by the engine. By is then the grant
	// owner and the note is free text, so this field is the one structural
	// mark of where the decision came from. Empty on a person's decision
	// and on standing decisions written before it existed.
	StandingGrant string `json:"standing_grant,omitempty"`
}

/*
ApprovalDecisionKey names one decision about one request.

The ledger already refuses a repeated idempotency key, in both the store and
the fake, so a decision that carries one is unique by the guarantee that
already exists rather than by a second rule beside it — no expression index
over JSON, no migration, and nothing else to teach the fake.

Readable rather than hashed. A key an auditor can read tells them which request
a row answered without decoding anything, and there is nothing here worth
hiding: the run and the step are already columns.

Decisions written before this carry no key. That is correct and not a gap — an
immutable ledger earns a reader that understands its older rows, never a
rewrite of them.
*/
func ApprovalDecisionKey(run RunID, atSeq int64) string {
	return fmt.Sprintf("approval_decision:%s:%d", run, atSeq)
}

// ResumedPayload records a person returning a parked run to the queue.
//
// Parking withdraws a run because retrying will not help until somebody does
// something — raise a ceiling, fix an upstream, widen a pack. This is that
// somebody saying they have. It is deliberately not automatic: a ceiling
// raised across a company would otherwise restart every run that ever hit it,
// including the ones people have since dealt with by hand.
type ResumedPayload struct {
	By UserID `json:"by"`
	// Note is what changed, in the words of whoever changed it. The trail
	// otherwise records a run that resumed for no stated reason.
	Note string `json:"note,omitempty"`
}

// AbandonedPayload records a person deciding a run cannot go on.
//
// It is never written by the loop. Parking is the machine saying it is stuck;
// this is somebody saying it is over, which is a different fact and belongs to
// a different actor (PRD SE-08).
type AbandonedPayload struct {
	By     UserID `json:"by"`
	Reason string `json:"reason"`
	// Compensate is whether to undo what the run left standing. False is a
	// legitimate answer — sometimes the world should keep what happened — and
	// it is recorded so the trail shows it was chosen, not forgotten.
	Compensate bool `json:"compensate"`
}

// CompensationStartedPayload is the durable boundary before an undo leaves
// the process. If there is no following CompensatedPayload, the remote outcome
// is unknown and a generic tool must not be called again automatically.
type CompensationStartedPayload struct {
	Tool   ToolID `json:"tool"`
	ForSeq int64  `json:"for_seq"`
}

type CompensatedPayload struct {
	Tool      ToolID `json:"tool"`
	ForSeq    int64  `json:"for_seq"`
	Succeeded bool   `json:"succeeded"`
	// BeforeInvoke is factual proof that no external effect left the process.
	// It is omitted for historical records, whose failure must remain
	// conservative because they cannot distinguish refusal from a lost reply.
	BeforeInvoke bool `json:"before_invoke,omitempty"`
}

type FailedPayload struct {
	Code      string `json:"code"`
	Message   string `json:"message,omitempty"`
	Retryable bool   `json:"retryable"`
}

// FailureSummary is the small, stable part of a failure that an operator can
// act on. The raw error text stays out of the ledger payload: provider bodies
// are diagnostic material, not an audit field to render forever.
type FailureSummary struct {
	Code      string `json:"code"`
	Provider  string `json:"provider,omitempty"`
	Status    int    `json:"status,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	Retryable bool   `json:"retryable,omitempty"`
}

// InvestigationSummary explains why repeated reads stopped being useful.
// It contains no arguments or result content: those remain in the content
// store under their ordinary access and retention rules.
type InvestigationSummary struct {
	Tool         ToolID `json:"tool"`
	Calls        int    `json:"calls"`
	ResultBytes  int64  `json:"result_bytes,omitempty"`
	CachedCalls  int    `json:"cached_calls,omitempty"`
	ResultDigest string `json:"result_digest,omitempty"`
}

// ParkedPayload records a run stopped awaiting human intervention. Parking is
// resumable by design: a budget ceiling raise or a fixed upstream continues
// the run from the exact step it stopped at (PRD FO-04, NF-14).
type ParkedPayload struct {
	Reason        string                `json:"reason"`
	Attempts      int                   `json:"attempts,omitempty"`
	Failure       *FailureSummary       `json:"failure,omitempty"`
	Investigation *InvestigationSummary `json:"investigation,omitempty"`
}

type RunFinishedReason string

const (
	// RunFinishedByFinishTool means the planner called the platform-owned
	// finish action. Finishing is an act, not the absence of a tool call.
	RunFinishedByFinishTool RunFinishedReason = "finish_tool"
	// RunFinishedNoToolCall means the planner returned text without a next
	// tool proposal. Runs before explicit finish used that as the closing
	// convention; new runs should not write it.
	RunFinishedNoToolCall RunFinishedReason = "no_tool_call"
	// RunFinishedJudgeUnparseable and RunFinishedJudgeOversized close a judge run
	// whose answer was not a verdict (NT-016): a failed judgment, never a score.
	// They say what went wrong with the judge, not what it thought.
	RunFinishedJudgeUnparseable RunFinishedReason = "judge_unparseable"
	RunFinishedJudgeOversized   RunFinishedReason = "judge_oversized"
)

type RunFinishedPayload struct {
	// Outcome is the model's closing answer, and is written only by runs
	// recorded before it moved to the content store. The chain is immutable,
	// so those runs keep it inline for ever; nothing writes it now.
	//
	// It restates whatever the agent read on the way — a name, an address, the
	// body of a ticket — and run_steps has no UPDATE and no DELETE, so an
	// erasure request could never reach it. That is why it moved.
	Outcome string `json:"outcome,omitempty"`
	// OutcomeRef and OutcomeDigest are where it lives now: the bytes in the
	// content store, under the same retention and the same erasure as a tool's
	// arguments, and a digest so an auditor can prove which answer was given
	// without the answer surviving to prove it.
	OutcomeRef    string `json:"outcome_ref,omitempty"`
	OutcomeDigest string `json:"outcome_digest,omitempty"`
	// JudgmentRef and JudgmentDigest are a judge run's sealed verdict (NT-016): salted,
	// of one fixed size, in the content store. Only the engine writes them, and only on
	// a run whose opening names a judge.
	JudgmentRef    string `json:"judgment_ref,omitempty"`
	JudgmentDigest string `json:"judgment_digest,omitempty"`
	// Artifacts are named claim-checks this run published for event listeners.
	// They share context by reference; the bytes stay in the content store and
	// carry their labels forward to any listener that reads them.
	Artifacts []ContextArtifact `json:"artifacts,omitempty"`
	// Reason names what made the engine close the run. Optional because older
	// runs did not record it; absence is "unknown", not a value to infer.
	Reason RunFinishedReason `json:"reason,omitempty"`
	// StoppedBy is the step's declared exception, when that is why the run
	// ended here. The author's own words, recorded verbatim.
	//
	// It says the agent asserted the exception happened, and never that
	// anything checked: the condition is a sentence about the world and the
	// platform has no way to evaluate one. A trail that read as verified
	// would be claiming more than was done.
	StoppedBy string `json:"stopped_by,omitempty"`
	// HeadlineRef and HeadlineDigest locate the one line a channel shows for
	// this run's answer, when the model declared one through the finish tool;
	// the reporter then carries the full answer in that line's thread. In the
	// content store for the same reason the outcome moved there: it is
	// model-authored text that may restate what the run read, and the chain
	// is immutable — inline, an erasure request could never reach it (#165).
	HeadlineRef    string `json:"headline_ref,omitempty"`
	HeadlineDigest string `json:"headline_digest,omitempty"`
	// EventsWithheld says this run's declared events will not be published,
	// and why — so a listener that never started has a recorded reason (#203).
	EventsWithheld *EventsWithheld `json:"events_withheld,omitempty"`
}

/*
NotEvidence is whether a simulated run, opened like a battery run, says nothing
about the agent as it is: an experiment may have run it on a model it would never
use (NT-015), and a rehearsal is one case the author typed, run on a candidate
(NT-018). Neither lets an agent leave Draft, counts as a battery, or resets the
clock the drift sweep reads.
*/
func (p RunStartedPayload) NotEvidence() bool {
	return p.Experiment != "" || p.Rehearsal
}

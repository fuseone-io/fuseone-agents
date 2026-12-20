package engine

import (
	"context"
	"time"

	"github.com/fuseone/agents/internal/dedupe"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/gate"
)

// The ports the loop needs. All declared here, by the consumer, so no adapter
// package ever imports engine.

// Planner asks the model what to do next. It is the only non-deterministic
// component in the loop, which is why its output is a Proposal — something the
// Gate rules on — and never an instruction the loop obeys.
type Planner interface {
	Plan(ctx context.Context, in PlanInput) (Proposal, error)
}

// RuntimeMetrics observes aggregate efficiency facts. Implementations must
// keep run, agent, tool and user identifiers out of metric labels.
type RuntimeMetrics interface {
	Planning(domain.PromptInputBreakdown, domain.Cost)
	CanonicalDuplicate()
	InvestigationStalled()
}

// PlanInput is what the model sees. It deliberately excludes the capability
// pack's full tool list: the model is offered only the tools it may call, so
// an unavailable tool cannot be proposed in the first place.
type PlanInput struct {
	State State
	// Transcript is the conversation rebuilt from the ledger — the model's
	// entire view of the run. It is reconstructed every turn rather than kept
	// in memory, so a worker that picks up a half-finished run sees exactly
	// what its predecessor saw.
	Transcript []Turn
	Budget     domain.Budget
	// Ceiling is the agent's own per-run ceiling, before the scope narrowed it
	// into Budget. It is what the prompt's stable prefix shows: the narrowed
	// figure falls with every call any agent in the scope makes, and written
	// into the prefix it made every call a cache miss.
	Ceiling domain.Budget
	// Model and Effort are the step's, when it named its own. A planner that
	// ignores them runs the agent's, which is the correct reading of a
	// provider that cannot switch model per call.
	Model  string
	Effort string
	// Remaining is shown to the model so it can pace itself rather than being
	// cut off mid-thought.
	Remaining domain.Consumption
	Tools     []domain.ToolID
	// Unavailable is the envelope tools this worker cannot describe because
	// their server was removed or disabled. Told to the model so its account
	// of the run is fact rather than inference. A server that is merely
	// disconnected never reaches here — the turn refuses to run instead.
	Unavailable []domain.ToolID
	// AwaitingRuling is the envelope tools nobody has classified yet, or whose
	// ruling went stale (NT-023). They are withheld from the model, not
	// described and not offered, and named to it so the run can say why. The
	// Gate still refuses a call to one under contract: withholding only saves
	// the turn.
	AwaitingRuling []domain.ToolID
	// MemoryLearning is the version-pinned policy that decides whether the
	// platform-owned suggestion tool may record anything. The tool can appear in
	// a legacy pack, but only this policy turns learning on.
	MemoryLearning domain.MemoryLearningPolicy

	// Step is where the run is, in the author's words, and StopsWhen is the
	// exception that step declared. Both empty for an agent with no steps.
	//
	// The exception is told to the model because somebody has to judge it and
	// nothing else can: it is a sentence about the world — "não encontrar o
	// cliente" — and the platform has no way to evaluate one. Stopping takes
	// no effect, so a run that stops early does nothing a run that carried on
	// would not have, which is what makes this safe to leave to the model
	// while every effect stays the Gate's.
	Step      string
	StopsWhen string
}

// Proposal is what the model wants to do next. Nothing here has happened.
type Proposal struct {
	Tool domain.ToolID
	Args []byte
	// contractDigest is derived by the runner from the tool layer. A planner
	// cannot author it, and every pass through act recomputes it.
	contractDigest string
	// toolScope is where the tool belongs, read once from the catalogue so
	// the Gate rules on the scope the ledger then records (NT-019).
	toolScope domain.Scope
	// toolShared are the areas the tool's origin shares it with (NT-020),
	// read with toolScope and recorded beside it.
	toolShared []domain.Scope
	// approvalEvidence is read from a trusted tool boundary or a sealed
	// approval step. A planner cannot author it.
	approvalEvidence domain.ApprovalEvidence
	// approvalAtSeq is the approval_requested step that cleared this proposal.
	// Zero means this proposal did not arrive through an approval.
	approvalAtSeq int64
	decidedBy     domain.UserID
	// Estimate is the worst-case consumption of the call, used to reserve
	// budget before spending it.
	Estimate domain.Consumption
	// Cost is what the planning call itself consumed.
	Cost domain.Cost
	// Prompt is the composition of the input the planner sent to the model.
	// It is measured by the planner because only the planner knows the final
	// wire shape: system text, tool schemas and transcript all meet there.
	Prompt domain.PromptInputBreakdown
	// Provider and Model are the pair the planner requested. ServedModel is
	// populated only when the provider says it served a different model, so the
	// step can preserve both the request and the financial attribution.
	Provider    string
	Model       string
	ServedModel string
	// Price is the rate provenance for this planning call. Cost is accounting;
	// this is only the explanation for zero and precision.
	Price domain.ModelPriceUse
	// Unavailable is stamped by the runner from the same check that fed the
	// planner, so the planned step records what could not be offered. A
	// planner cannot author it.
	Unavailable []domain.ToolID
	// AwaitingRuling is stamped with Unavailable, from the same planning (NT-023).
	AwaitingRuling []domain.ToolID
	// Closed is what the steps behind the run held that this turn did not
	// offer, judged against the surface the same planning offered (#152,
	// NT-023), so the trail never names closed a read the prompt held.
	Closed []domain.ToolID
	// Done reports that the agent considers the run complete.
	Done    bool
	Outcome string
	// Artifacts are named pieces of the final answer the run publishes by
	// reference for listeners. Empty means the run only has its ordinary
	// closing answer.
	Artifacts map[string]string
	Node      string
	// StoppedBy is the step's declared exception, when that is why the run is
	// stopping. Recorded verbatim: the trail says the model asserted it, and
	// nobody should read it as having been verified.
	StoppedBy string
	// Headline is the one line a channel shows for this run's answer, when
	// the model declared one through the finish tool; the full answer hangs
	// in its thread. Empty announces exactly as before (#165).
	Headline string
	// Verbatim is the closing answer exactly as the provider returned it, before the
	// adapter trimmed or cleaned anything. Only a Closer reads it (NT-016): a judge's
	// answer is refused for a space the normalised fields no longer show.
	Verbatim Verbatim
}

// Verbatim is a finish call's arguments as the provider sent them, the text the model
// wrote beside the call, and how many tool calls the response held, the finish included,
// in any order. FinishArgs is nil when the model did not finish.
type Verbatim struct {
	FinishArgs []byte
	Text       string
	Calls      int
}

// Tools invokes a registered tool, normally an MCP server.
type Tools interface {
	// Reserve is called before a ToolCalled step is recorded. An operational
	// refusal here means the effect has not left the worker, so the run can
	// retry without the trail claiming a call happened.
	Reserve(ctx context.Context, call Call) error
	Invoke(ctx context.Context, call Call) (ToolResult, error)
}

// ApprovalBinder is an optional capability for tools whose server-owned
// execution contract is not present in model-authored arguments. Its digest
// travels with an approval so changing that contract cannot reuse a decision
// made about the earlier one.
type ApprovalBinder interface {
	ApprovalBinding(call Call) string
}

// ApprovalEvidencer optionally binds an approval to content a trusted tool
// inspected before the model proposed the effect. A zero value means that the
// tool needs no evidence beyond its arguments and server-owned contract.
type ApprovalEvidencer interface {
	ApprovalEvidence(ctx context.Context, call Call) (domain.ApprovalEvidence, error)
}

type Call struct {
	// RunID and Seq locate the call in the ledger. The tool layer needs them
	// to file bulky results in the content store under a stable key.
	RunID domain.RunID
	// Rehearsal marks a live rehearsal's call, copied from Start by the engine
	// and never from the model (NT-018 phase 4). The engine parks such a call
	// before any tool layer sees it; a layer that still receives one refuses it.
	Rehearsal bool
	Seq       int64
	Scope     domain.Scope
	// AgentID is the agent whose pack proposed the call. Platform-owned tools
	// use it to scope their own state; the model never supplies it.
	AgentID domain.AgentID

	Tool domain.ToolID
	Args []byte
	// ContractDigest binds server-owned execution configuration to the Gate
	// decision. It is empty for tools whose complete act is already in Args.
	ContractDigest string
	// ApprovalEvidence is copied from the approval_requested step when an
	// approved call executes. The model cannot author or replace it.
	ApprovalEvidence domain.ApprovalEvidence
	// ApprovalAtSeq names the exact approval request that cleared this call.
	// Native effects use it as a compare-and-set input, never as model data.
	ApprovalAtSeq int64
	// DecidedBy is the person who cleared ApprovalAtSeq. It is audit identity,
	// distinct from the requester and from the run's delegated principal.
	DecidedBy domain.UserID
	// OnBehalfOf is the human delegation the run is using. Tool transports use
	// it only to choose the credential owned by that human; the Gate has
	// already decided whether the call may happen at all.
	OnBehalfOf domain.UserID
	// IdemKey is carried through to the tool so an adapter that supports
	// idempotency natively can deduplicate on its own side too.
	IdemKey string
	// ContextArtifacts is the event-supplied contract this run may retrieve
	// through the platform-owned context reader.
	ContextArtifacts []domain.ContextArtifact
	// NoticeDestinations are the rooms sealed when the run started, the only
	// names $fuseone.notify resolves (NT-022).
	NoticeDestinations []domain.NoticeDestination
	// Ticket is the platform-sealed support request revision this effect may
	// advance. It is a value so a tool cannot mutate the runner's folded state.
	Ticket domain.TicketContext
	// At is the engine clock instant for this call. Native tools that persist
	// platform state record this rather than reading the wall clock themselves.
	At time.Time
	// Labels is the run's accumulated origin at the moment of the call.
	// Platform-owned tools that persist derived records use it to keep AU-17
	// mechanical: labels are copied from the run, never supplied by the model.
	Labels domain.Labels
	// MemoryLearning is the version-pinned policy for platform-owned memory
	// suggestions. Tool arguments never carry this permission.
	MemoryLearning domain.MemoryLearningPolicy
}

type ToolResult struct {
	// ResultRef points at the payload in object storage. Results routinely
	// carry personal data and never belong inline in the ledger (PRD AU-04).
	ResultRef string
	// ResultDigest and ResultBytes describe all bytes returned by the tool,
	// before the content store may apply its installation limit. The
	// ledger uses them to detect repeated reads that add no new evidence while
	// the content itself remains erasable outside the ledger.
	ResultDigest string
	ResultBytes  int64
	// Labels is the taint of the result. A tool reading external content
	// returns LabelUntrusted, and it propagates from here.
	Labels        domain.Labels
	Cost          domain.Cost
	Failed        bool
	ErrorCode     string
	Cached        bool
	CachedFromRun domain.RunID
	CachedFromSeq int64
	Context       *domain.ContextArtifact
	Provenance    domain.ToolProvenance // what the catalogue established about the server (#204)
}

// Catalog resolves a tool's effect classification, set centrally by the
// Curator at registration time (PRD DE-12).
type Catalog interface {
	Effect(domain.ToolID) (domain.Effect, bool)
	Dedupe(domain.ToolID) (domain.ToolDedupe, bool)
	// Scope is where a tool belongs: the runtime scope of the server or
	// connector instance that declares it, or the installation's for the
	// platform's own tools. Each layer answers for the ids it serves, and false
	// for one it does not know, which the runner reads as the zero scope.
	Scope(domain.ToolID) (domain.Scope, bool)
}

// Schemas resolves what a tool looks like to the model — the same resolution
// the planner performs, which silently skips a tool it cannot describe. The
// runner consults it so a pack tool missing from this worker's catalogue is
// a recorded fact rather than a quiet omission (#148).
type Schemas interface {
	Schema(id domain.ToolID) (name, description string, input map[string]any, ok bool)
}

// Servers tells a missing tool's server apart from a removed one. A server
// that is configured and enabled is expected to be connected, so its tools
// being undescribable is an outage to back off from, not a decision to
// respect.
//
// An expected server can also be waiting for a person: only a person can
// discover it, and nobody has connected an account to discover it as. That
// will not end by backing off, so the turn is refused for good (#483,
// delivery 3b). Asked only of a server already expected and missing.
type Servers interface {
	Expected(ctx context.Context, server string) (bool, error)
	AwaitingPerson(ctx context.Context, server string) (bool, error)
}

// Connections names the MCP server a tool is registered under on this
// worker and whether that server holds a live session. Schema presence
// cannot answer it: the catalogue deliberately keeps a dead session's
// entries until the reconciler replaces them, and it hides a live server's
// tools the Curator took off the surface. Ownership is declared by
// registration, never inferred from the ID's prefix — a native connector's
// "sql.app-x.run" must not answer for an MCP server that happens to be
// called "sql" — so anything outside the MCP catalogue is owned by nobody.
type Connections interface {
	Session(id domain.ToolID) (server string, live, owned bool)
	// Connected reports liveness by name, for a tool nobody owns any more:
	// its prefix is the one signal left, and a live server that merely
	// stopped offering the tool is a decision, not an outage.
	Connected(server string) bool
}

// DedupeStore coordinates semantic effect idempotency across runs of the same
// agent and scope. The Gate never talks to this store; the engine resolves the
// boolean evidence first and passes that evidence into the Gate.
type DedupeStore interface {
	Lookup(ctx context.Context, key dedupe.Key, now time.Time) (dedupe.Record, bool, error)
	Reserve(ctx context.Context, key dedupe.Key, runID domain.RunID, pendingTTL time.Duration, now time.Time) (dedupe.Record, error)
	Confirm(ctx context.Context, key dedupe.Key, runID domain.RunID, seq int64, window time.Duration, now time.Time) error
	Release(ctx context.Context, key dedupe.Key, runID domain.RunID) error
}

// Gate is the deterministic checkpoint every action crosses.
type Gate interface {
	Evaluate(ctx context.Context, r gate.Request) (domain.Decision, error)
}

// Clock is injectable so runs are reproducible in tests. Business logic never
// calls time.Now directly.
type Clock interface {
	Now() time.Time
}

// SystemClock is the one every real deployment uses. It lives here so the
// wiring in cmd and in tests does not each redeclare the same three lines.
type SystemClock struct{}

func (SystemClock) Now() time.Time { return time.Now() }

// Start is everything needed to begin or resume a run. It is passed on every
// Advance because a worker picking up an existing run has no memory of it —
// the ledger holds the state, the caller holds the configuration.
type Start struct {
	RunID      domain.RunID
	Scope      domain.Scope
	AgentID    domain.AgentID
	VersionID  domain.VersionID
	OnBehalfOf domain.UserID
	Pack       gate.Pack

	// Steps are the envelopes a run advances through, in order, as data rather
	// than as spec types: the dependencies point inward, and engine cannot
	// import the package that parses definitions. Empty means one envelope
	// holding the whole pack.
	Steps  []Envelope
	Budget domain.Budget
	// Ceiling is the agent's own per-run ceiling, kept beside Budget when the
	// scope narrows it: Budget is what is enforced, Ceiling what the prompt's
	// stable prefix may show. Zero shows no ceiling.
	Ceiling domain.Budget
	// Stage is how far this agent is trusted to act alone. It is state beside
	// the specification rather than in it — promotion is not a new version —
	// so it arrives with the run rather than with the definition.
	Stage   domain.Stage
	Trigger string
	// LeaseEpoch is the fencing token of the claim this turn runs under.
	// Non-zero makes every append and every outgoing effect conditional on
	// the lease still being current; zero — a caller that holds no lease —
	// keeps the head condition alone.
	LeaseEpoch int64
	// MemoryLearning is versioned with the agent definition. A run pinned to an
	// older version does not begin learning because somebody published a later
	// toggle.
	MemoryLearning domain.MemoryLearningPolicy
	// StandingApprovals is versioned with the definition too. Forbidden means
	// no grant given ahead of time may release a call of this run: every park
	// waits for a person (#192).
	StandingApprovals domain.StandingPolicy
	// PublishesEvents says the definition declares events. A run at the end
	// of an event chain records on its closing step that they will not be
	// published (#203); one that declares none has nothing to withhold.
	PublishesEvents bool
	// Closer, when set, seals the closing answer itself (NT-016): a judge run's.
	Closer Closer
	// Rehearsal is a live rehearsal (NT-018 phase 4), copied from the run's opening by
	// the worker, never from the model: its calls wait for the author to answer for the
	// world instead of reaching any tool.
	Rehearsal bool
	// World is the world of the case this run replays (NT-018 phase 5), loaded by the worker
	// from the dataset version the run's opening names, never from the model. Set, every call
	// is answered from it by the engine and none reaches a tool layer.
	World *domain.CaseWorld
}

// Status is the outcome of one Advance.
type Status struct {
	Phase Phase
	Seq   int64
	Done  bool
}

// Envelope is one declared step: what it reaches, and what it is called.
//
// The name travels with it because the ledger records which step a proposal
// came from, and an auditor reading that trail in two years is better served
// by "Responder" than by "2".
type Envelope struct {
	Name    string
	Reaches []domain.ToolID

	// StopsWhen is the exception, in the author's own words: the condition on
	// which the run gives up here rather than carrying on. Nothing evaluates
	// it — it is told to the model, which may answer that it happened.
	StopsWhen string

	// Model and Effort are what this step is worth spending on. Empty means
	// the agent's own, which is what almost every step uses: the lever exists
	// because one step reasons and another classifies, and paying the
	// reasoning price for both is how an agent becomes expensive for nothing
	// (PRD FO-10, FO-11).
	Model  string
	Effort string
}

// StandingGrant is a human approval given ahead of time: the person's name,
// the mandate's id, and the reason they wrote when they granted it.
type StandingGrant struct {
	ID     string
	By     domain.UserID
	Reason string
}

/*
StandingApprovals answers whether a standing human grant covers a parked
call, consuming one of the grant's daily uses when it does.

Claim is the whole contract: covering and spending are one atomic question,
so two runs cannot spend the same slot. The engine releases the park with
the grant owner's name exactly as a hand click would; a port error means
nobody covers, and the park stands for a human — the grant path fails
closed in every direction (PRD SE-06 names exactly one exception to the
taint rule, and it is a human's approval; this is that approval, durable).
*/
type StandingApprovals interface {
	Claim(ctx context.Context, tool domain.ToolID, agent domain.AgentID,
		scope domain.Scope, run domain.RunID, at time.Time) (StandingGrant, bool, error)
}

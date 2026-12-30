// Package httpapi implements the OpenAPI contract in api/openapi.yaml.
//
// The interface it satisfies is generated from that file, so an endpoint that
// drifts from the contract fails to compile rather than failing in a customer
// integration.
package httpapi

import (
	"context"
	"time"

	"github.com/fuseone/agents/internal/audit"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	memstore "github.com/fuseone/agents/internal/memory"
	"github.com/fuseone/agents/internal/notify"
	"github.com/fuseone/agents/internal/trigger"
)

const defaultLimit = 50

// Store is the read side this package needs: the ledger plus enough listing to
// build projections. Declared here, by the consumer.
type Store interface {
	Read(ctx context.Context, runID domain.RunID, fromSeq int64) ([]domain.Step, error)
	Append(ctx context.Context, s domain.Step) (domain.Step, error)
	// AppendIfHead seals a step only onto the head it was decided against.
	// Reading state, deciding and writing are three moments; between the first
	// and the third somebody else can answer the same question or the run can
	// be abandoned, and a check the caller made cannot see that.
	AppendIfHead(ctx context.Context, head domain.StepRef, s domain.Step) (domain.Step, error)
	Runs(ctx context.Context) ([]domain.RunID, error)
	// Stats, ListRuns and CostRollup answer questions about many runs at once.
	// They are separate from Runs and Read because answering them by folding
	// every run in the ledger does not survive an installation's second year —
	// and an append-only record is guaranteed to have one.
	Stats(ctx context.Context, filter domain.RunFilter) (domain.RunStats, error)
	Throughput(ctx context.Context, filter domain.RunFilter) ([]domain.ThroughputBucket, error)
	RuntimeHealth(ctx context.Context, filter domain.RunFilter) (domain.RuntimeHealth, error)
	Decisions(ctx context.Context, filter domain.RunFilter, limit int) ([]domain.RecordedDecision, error)
	// WithheldTools counts the runs each tool awaiting a ruling was withheld from (NT-023).
	WithheldTools(ctx context.Context, filter domain.RunFilter) ([]domain.WithheldTool, error)
	// RunByIdemKey answers what a caller retrying a start already started.
	RunByIdemKey(ctx context.Context, key string) (domain.RunID, error)
	// AppendFirstWithInput opens a run and keeps its input in one act (#432): every door
	// that opens a run with an input opens it through this, and a store without it is
	// not one a door can be built on.
	AppendFirstWithInput(ctx context.Context, run domain.RunID, input []byte, build func(ref, digest string) domain.Step) (domain.Step, error)
	ListRuns(ctx context.Context, filter domain.RunFilter, phase string, limit int) ([]domain.RunSummary, error)
	CostRollup(ctx context.Context, filter domain.RunFilter, groupBy string) ([]domain.CostBucket, error)
	AgentActivity(ctx context.Context, filter domain.RunFilter) ([]domain.AgentActivity, error)
	VersionAgreement(ctx context.Context, filter domain.RunFilter) ([]domain.VersionAgreement, error)
	VersionGateBlocks(ctx context.Context, filter domain.RunFilter) ([]domain.VersionGateBlocks, error)
	// SimulationRuns finds the runs one simulation opened. The report is a
	// fold of them, like every other projection here.
	SimulationRuns(ctx context.Context, simulation string) ([]domain.RunID, error)
	// HasSimulation is the gate on an agent leaving Draft (FU-10).
	HasSimulation(ctx context.Context, agent domain.AgentID) (bool, error)
	// Experiments are an agent's experiments, newest first, at most limit of them.
	Experiments(ctx context.Context, agent domain.AgentID, limit int) ([]domain.ExperimentListing, error)
}

// Server implements openapi.StrictServerInterface.
type Server struct {
	store           Store
	serviceAccounts ServiceAccounts
	version         string

	// curator and tools back the administration area. Both are optional: an
	// installation running on the in-memory ledger has no administration
	// store, and the endpoints answer empty rather than failing.
	curator         Curator
	tools           Tools
	toolDefinitions ToolDefinitions
	integrations    Integrations
	connectors      ConnectorInstances
	agents          Agents
	ceilings        Ceilings
	content         Content
	// memoryEvidence is what a memory is proved against when it is brought
	// back. Nil is an installation that cannot reactivate, which is a refusal.
	memoryEvidence *memstore.Resolver
	webhooks       trigger.Webhooks
	audit          audit.Reader
	health         Health
	policies       Policies
	standing       StandingApprovals
	standingEvents StandingEvents
	// workItems reads a card's trail (#204). Nil answers every trail empty.
	workItems WorkItems
	// trailGrants is where the trail's caller holds a permission;
	// auth.VisibleScopes when nil (see grantsFor).
	trailGrants func(context.Context, domain.Permission) []domain.Scope
	areas       Areas
	authoring   Authoring
	assistants  Assistants
	// tokenisers answer how large an instruction is to the model that will
	// read it, since nothing on this side can compute that.
	tokenisers Tokenisers
	// providerNames is which model providers this installation configures,
	// asked when a definition names one as its fallback.
	providerNames ProviderNames
	// known is what the platform ships about servers other people publish:
	// the first proposal a Curator confirms, never a classification.
	known       Suggesters
	spend       Spend
	planning    PlanningSpend
	rates       Rates
	pauses      Pauses
	retirements Retirements
	// drafts is the workbench's drafts (NT-018 1b). Optional: unwired, the
	// draft routes answer as for an agent with no draft.
	drafts Drafts
	// mcpSignIn is a person signing in to a remote MCP server from their
	// browser. Optional: unwired, the door answers 404.
	mcpSignIn *MCPSignInConfig
	// candidates lists and reads sealed candidates (NT-018 phase 2). Optional.
	candidates Candidates
	// activations makes a candidate or a published version current (NT-018 phase 2).
	// Optional.
	activations Activations
	// turnModels is the installation's model registry as a turn needs it:
	// a completer, a configured price, and the providers of a scope.
	turnModels  TurnModels
	definitions Definitions
	// stops are the switches wider than one agent (PRD FO-06).
	stops Stoppers
	// marks are the budget thresholds each scope has crossed (PRD FO-05).
	marks Marks
	// replays re-derive a run's decisions from what was recorded (PRD AU-07).
	replays Replays
	// composition is the graph of who triggers whom (PRD SE-10).
	composition Composition
	stages      trigger.Stages
	promotions  Promotions
	// noticeRooms are the rooms a run may notify (NT-022). Optional.
	noticeRooms NoticeRooms
	// notices is what became of each notice a run queued (NT-022). Optional.
	notices notify.Deliveries
	// cases is where an uploaded simulation set is filed. Optional, like the
	// rest of the authoring area.
	cases Cases
	// identity and signIn administer how people sign in: the stored
	// configuration and the live registry the sign-in routes read from.
	identity Identity
	signIn   SignIn
	// people is the directory of who exists and what each one holds, and
	// accounts is the half of it that signs in with a password.
	people   People
	eligible EligibleApprovers
	// eligibleAskers answers the people a conversation's askers picker offers (NT-026).
	eligibleAskers EligibleAskers
	accounts       Accounts
	// regressions is the corpus a future version is checked against, and
	// batteries is where the last run of it against a version is found.
	regressions Regressions
	batteries   LastBattery
	memory      Memory
	// retention and erasures decide whether content survives.
	retention      Retention
	money          Money
	branding       Branding
	brandAssets    BrandAssets
	channels       ChannelAdmin
	companies      CompanyAdmin
	channelListing Lister
	announcer      Announcer
	erasures       Erasures
	// signing is the key exports are sealed with.
	signing   Signing
	publisher Publisher
	// stdioEgressNetworkPolicyDeclared is an operator assertion: the cluster
	// applies network policy around workers. The API cannot infer that from
	// rendered YAML, because a CNI can ignore NetworkPolicy entirely.
	stdioEgressNetworkPolicyDeclared bool
	// clock is injectable so a run's opening instant is a fact of the request
	// rather than of whichever machine happened to serve it.
	clock Clock
}

// Clock is the time the API stamps its one write with.
type Clock interface {
	Now() time.Time
}

// WithClock replaces the wall clock, which is what makes the opening instant
// assertable in a test.
func (s *Server) WithClock(clock Clock) *Server {
	s.clock = clock
	return s
}

func NewServer(store Store, version string) *Server {
	return &Server{store: store, version: version}
}

// WithStdioEgressNetworkPolicyDeclared records the operator's statement that
// the deployment prevents stdio MCP processes from bypassing the local proxy.
func (s *Server) WithStdioEgressNetworkPolicyDeclared(declared bool) *Server {
	s.stdioEgressNetworkPolicyDeclared = declared
	return s
}

// WithAdministration returns the server with the administration area wired.
// Separate from the constructor because the API serves runs whether or not an
// operator can configure anything from it.
func (s *Server) WithAdministration(curator Curator, tools Tools, integrations Integrations) *Server {
	s.curator, s.tools, s.integrations = curator, tools, integrations
	return s
}

func (s *Server) WithConnectorInstances(connectors ConnectorInstances) *Server {
	s.connectors = connectors
	return s
}

// WithAgents wires the registry of published versions.
func (s *Server) WithAgents(agents Agents) *Server {
	s.agents = agents
	return s
}

// WithCeilings wires the budgets configured per scope.
func (s *Server) WithCeilings(ceilings Ceilings) *Server {
	s.ceilings = ceilings
	return s
}

// Health is what the platform observed about the systems it connects to,
// declared here by the consumer. The API only reads: observing is the worker's
// act, because it is the one that connects.
type Health interface {
	All(ctx context.Context) (map[string]domain.IntegrationHealth, error)
}

// WithStages wires how far each agent is trusted to act alone.
func (s *Server) WithStages(stages trigger.Stages) *Server {
	s.stages = stages
	return s
}

// Pauses is whether agents may start, declared here by the consumer.
//
// Wider than the trigger's own reading of it: opening a run asks about one
// agent, and a screen listing twenty asks about all of them at once — which
// is the difference between one query and twenty.
type Pauses interface {
	trigger.Pauses
	Paused(ctx context.Context) (map[domain.AgentID]bool, error)
}

// WithPauses wires whether an agent is allowed to start.
func (s *Server) WithPauses(pauses Pauses) *Server {
	s.pauses = pauses
	return s
}

// WithStops wires the switches wider than one agent (PRD FO-06).
func (s *Server) WithStops(stops Stoppers) *Server {
	s.stops = stops
	return s
}

// WithMarks wires the budget thresholds already crossed.
func (s *Server) WithMarks(marks Marks) *Server {
	s.marks = marks
	return s
}

// WithReplays wires what a faithful replay needs: the policy set each decision
// was made under, and the pack of the version that ran.
func (s *Server) WithReplays(replays Replays) *Server {
	s.replays = replays
	return s
}

// WithComposition wires the graph of who triggers whom.
func (s *Server) WithComposition(composition Composition) *Server {
	s.composition = composition
	return s
}

// WithHealth wires the observations beside the configuration.
func (s *Server) WithHealth(health Health) *Server {
	s.health = health
	return s
}

var _ openapi.StrictServerInterface = (*Server)(nil)

func (s *Server) Health(context.Context, openapi.HealthRequestObject) (openapi.HealthResponseObject, error) {
	return openapi.Health200JSONResponse{Status: openapi.Ok, Version: s.version}, nil
}

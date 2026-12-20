package engine

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/gate"
)

/*
NT-023 decision 2: a read stays reachable after its step.

Steps close behind a run so that a run which has replied cannot look the
customer up and reply again. That is a guarantee about effects, and a read
has none: closing a lookup behind the run refused the agent a second look at
data it had already seen, spent a turn on the refusal, and protected nothing.
Writes, destructive and financial tools keep the forward-only rule.
*/

// passedHarness is a run whose first step reaches a read and a write, and
// whose second step reaches a read of its own. The catalogue is the
// harness's map, so a test can reclassify a tool mid-run the way an
// administrator's ruling would.
func passedHarness(t *testing.T, planner Planner) (*harness, Start, staticCatalog) {
	t.Helper()
	h := newHarness(t)
	h.runner.deps.Planner = planner
	catalog := staticCatalog{
		"crm.lookup": domain.EffectRead,
		"crm.note":   domain.EffectWrite,
		"kb.search":  domain.EffectRead,
	}
	h.runner.deps.Catalog = catalog
	start := h.start(t, generousBudget())
	start.Pack = gate.NewPack("crm.lookup", "crm.note", "kb.search")
	start.Stage = domain.StageAutonomous
	start.Steps = []Envelope{
		{Name: "identify", Reaches: []domain.ToolID{"crm.lookup", "crm.note"}},
		{Name: "research", Reaches: []domain.ToolID{"kb.search"}},
	}
	return h, start, catalog
}

// turnPlanner answers each turn from a script and keeps what it was offered.
// before runs as each turn is planned, after the offer was made: the moment
// an administrator's ruling can land between planning and acting.
type turnPlanner struct {
	script []Proposal
	inputs []PlanInput
	before func(turn int)
}

func (p *turnPlanner) Plan(_ context.Context, in PlanInput) (Proposal, error) {
	turn := len(p.inputs)
	p.inputs = append(p.inputs, in)
	if p.before != nil {
		p.before(turn)
	}
	if turn < len(p.script) {
		return p.script[turn], nil
	}
	return Proposal{Done: true, Outcome: "completed"}, nil
}

func call(tool domain.ToolID) Proposal {
	return Proposal{Tool: tool, Args: []byte(`{"id":"42"}`)}
}

func advanceTurns(t *testing.T, h *harness, start Start, turns int) {
	t.Helper()
	for i := range turns {
		if _, err := h.runner.Advance(context.Background(), start); err != nil {
			t.Fatalf("Advance %d: %v", i+1, err)
		}
	}
}

func (h *harness) decisions(t *testing.T) []domain.GateDecidedPayload {
	t.Helper()
	var out []domain.GateDecidedPayload
	for _, step := range h.stepsOf(t, "run-1", domain.StepGateDecided) {
		var d domain.GateDecidedPayload
		if err := json.Unmarshal(step.Payload, &d); err != nil {
			t.Fatalf("decode: %v", err)
		}
		out = append(out, d)
	}
	return out
}

func TestPlan_aReadFromAPassedStep_isOfferedAndRuns(t *testing.T) {
	t.Parallel()

	planner := &turnPlanner{script: []Proposal{call("kb.search"), call("crm.lookup")}}
	h, start, _ := passedHarness(t, planner)

	advanceTurns(t, h, start, 2)

	offered := planner.inputs[1].Tools
	if !slices.Contains(offered, "crm.lookup") {
		t.Errorf("offered %v after the step moved on, want the read still there", offered)
	}
	if slices.Contains(offered, "crm.note") {
		t.Errorf("offered %v, want the passed step's write gone", offered)
	}
	if !slices.Equal(h.tools.invocations, []domain.ToolID{"kb.search", "crm.lookup"}) {
		t.Errorf("invocations = %v, want the read to have run", h.tools.invocations)
	}
}

func TestPlan_afterAPassedRead_theRunStaysAtItsStep(t *testing.T) {
	t.Parallel()

	// Looking back is not going back: the read does not reopen the step
	// whose write the run has left behind.
	planner := &turnPlanner{script: []Proposal{call("kb.search"), call("crm.lookup")}}
	h, start, _ := passedHarness(t, planner)

	advanceTurns(t, h, start, 3)

	var p domain.PlannedPayload
	if err := h.lastPayloadOf(t, domain.StepPlanned, &p); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if p.Node != "research" {
		t.Errorf("node = %q, want research: a read from a passed step moved the run", p.Node)
	}
	if slices.Contains(planner.inputs[2].Tools, "crm.note") {
		t.Errorf("offered %v, want the write still closed after the read", planner.inputs[2].Tools)
	}
}

func TestPlan_aPassedStepsRead_isNotNamedClosed(t *testing.T) {
	t.Parallel()

	planner := &turnPlanner{script: []Proposal{call("kb.search")}}
	h, start, _ := passedHarness(t, planner)

	advanceTurns(t, h, start, 2)

	var p domain.PlannedPayload
	if err := h.lastPayloadOf(t, domain.StepPlanned, &p); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if !slices.Equal(p.ClosedTools, []string{"crm.note"}) {
		t.Errorf("closedTools = %v, want the write alone: the trail must not call an offered read closed", p.ClosedTools)
	}
}

func TestAct_aWriteFromAPassedStep_isRefusedNamingTheStep(t *testing.T) {
	t.Parallel()

	planner := &turnPlanner{script: []Proposal{call("kb.search"), call("crm.note")}}
	h, start, _ := passedHarness(t, planner)

	advanceTurns(t, h, start, 2)

	refused := h.decisions(t)[1]
	if refused.Verdict != domain.VerdictBlock || refused.Rule != gate.RuleCapability {
		t.Fatalf("decision = %v by %q, want block by capability", refused.Verdict, refused.Rule)
	}
	if !strings.Contains(refused.Reason, `step "identify", which this run has passed`) {
		t.Errorf("reason = %q, want the step the run has passed", refused.Reason)
	}
	if slices.Contains(h.tools.invocations, "crm.note") {
		t.Error("a write from a passed step ran")
	}
}

func TestAct_aReadReclassifiedAsAWriteAfterItWasOffered_isRefused(t *testing.T) {
	t.Parallel()

	// The window the reviewer named: planning saw a read and offered it, an
	// administrator then ruled it a write, and the run acts on the proposal.
	// The Gate must rule on the write it is now, not the read it was.
	planner := &turnPlanner{script: []Proposal{call("kb.search"), call("crm.lookup")}}
	h, start, catalog := passedHarness(t, planner)
	planner.before = func(turn int) {
		if turn == 1 {
			catalog["crm.lookup"] = domain.EffectWrite
		}
	}

	advanceTurns(t, h, start, 2)

	if !slices.Contains(planner.inputs[1].Tools, "crm.lookup") {
		t.Fatalf("offered %v, want the read offered before the ruling", planner.inputs[1].Tools)
	}
	refused := h.decisions(t)[1]
	if refused.Verdict != domain.VerdictBlock || refused.Rule != gate.RuleCapability || refused.Effect != domain.EffectWrite {
		t.Errorf("decision = %v by %q on %v, want a capability block on the write", refused.Verdict, refused.Rule, refused.Effect)
	}
	if slices.Contains(h.tools.invocations, "crm.lookup") {
		t.Error("a tool ruled a write ran from a step the run had passed")
	}
}

func TestPlan_anUnclassifiedToolOnlyInAPassedStep_isClosedNotAwaiting(t *testing.T) {
	t.Parallel()

	// A ruling could make it a read, and then it would come back; until
	// then the step is why it is out of reach, so the trail says closed and
	// the console's waiting list does not promise a ruling alone brings it.
	planner := &turnPlanner{script: []Proposal{call("kb.search")}}
	h, start, catalog := passedHarness(t, planner)
	h.runner.deps.Schemas = describing{"crm.lookup": true, "crm.note": true, "kb.search": true}
	delete(catalog, "crm.note")

	advanceTurns(t, h, start, 2)

	in := planner.inputs[1]
	if slices.Contains(in.Tools, "crm.note") || slices.Contains(in.AwaitingRuling, "crm.note") {
		t.Errorf("tools %v, awaiting %v: want crm.note in neither", in.Tools, in.AwaitingRuling)
	}
	var p domain.PlannedPayload
	if err := h.lastPayloadOf(t, domain.StepPlanned, &p); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if !slices.Contains(p.ClosedTools, "crm.note") {
		t.Errorf("closedTools = %v, want crm.note", p.ClosedTools)
	}
}

func TestPlan_aPassedStepsToolRuledARead_comesBackOnTheNextTurn(t *testing.T) {
	t.Parallel()

	planner := &turnPlanner{script: []Proposal{call("kb.search"), call("kb.search")}}
	h, start, catalog := passedHarness(t, planner)
	delete(catalog, "crm.note")

	advanceTurns(t, h, start, 2)
	catalog["crm.note"] = domain.EffectRead
	advanceTurns(t, h, start, 1)

	if !slices.Contains(planner.inputs[2].Tools, "crm.note") {
		t.Errorf("offered %v, want the tool back once it was ruled a read", planner.inputs[2].Tools)
	}
}

func TestPlan_aPlatformToolInAPassedStep_isNotReopenedAsARead(t *testing.T) {
	t.Parallel()

	// A platform tool's reach has its own conditions — context.read needs
	// artifacts, the notice a room — and a passed step classified read in
	// the catalogue is no way around them.
	planner := &turnPlanner{script: []Proposal{call("kb.search"), {Tool: domain.ToolContextRead, Args: []byte(`{}`)}}}
	h, start, catalog := passedHarness(t, planner)
	catalog[domain.ToolContextRead] = domain.EffectRead
	start.Pack = gate.NewPack("crm.lookup", "crm.note", "kb.search", domain.ToolContextRead)
	start.Steps[0].Reaches = append(start.Steps[0].Reaches, domain.ToolContextRead)

	advanceTurns(t, h, start, 2)

	if slices.Contains(planner.inputs[1].Tools, domain.ToolContextRead) {
		t.Errorf("offered %v, want no platform tool reopened by a passed step", planner.inputs[1].Tools)
	}
	if refused := h.decisions(t)[1]; refused.Verdict != domain.VerdictBlock {
		t.Errorf("decision = %v by %q, want the call refused", refused.Verdict, refused.Rule)
	}
}

func TestOfferedFor_anAgentWithoutSteps_isItsWholePack(t *testing.T) {
	t.Parallel()

	start := Start{Pack: gate.NewPack("crm.lookup", "crm.note")}
	read := func(domain.ToolID) domain.Effect { return domain.EffectRead }

	got := offeredFor(start, State{Called: []domain.ToolID{"crm.note"}}, read)

	if !slices.Equal(got.Tools(), start.Pack.Tools()) {
		t.Errorf("offered %v, want the whole pack %v", got.Tools(), start.Pack.Tools())
	}
	if step := passedStep(start, State{Called: []domain.ToolID{"crm.note"}}, "crm.lookup"); step.Valid() {
		t.Errorf("passedStep = %v, want none without steps", step)
	}
}

func TestAct_aPassedStepWithoutAName_stillKeepsReadsAndClosesWrites(t *testing.T) {
	t.Parallel()

	// Studio lets an author leave a step unnamed. The Gate must know the
	// tool is behind the run by its position, not by a name that may be
	// empty: keyed on the name, the read was offered and then refused as
	// outside the pack, and the write lost the reason naming its step.
	for _, one := range []struct {
		tool    domain.ToolID
		allowed bool
	}{{"crm.lookup", true}, {"crm.note", false}} {
		t.Run(string(one.tool), func(t *testing.T) {
			t.Parallel()
			planner := &turnPlanner{script: []Proposal{call("kb.search"), call(one.tool)}}
			h, start, _ := passedHarness(t, planner)
			start.Steps[0].Name = ""

			advanceTurns(t, h, start, 2)

			d := h.decisions(t)[1]
			if one.allowed && (d.Verdict != domain.VerdictAllow || !slices.Contains(h.tools.invocations, one.tool)) {
				t.Errorf("decision = %v (%s), want the passed read to run", d.Verdict, d.Reason)
			}
			if !one.allowed && (d.Verdict != domain.VerdictBlock || !strings.Contains(d.Reason, "belongs to step 1, which this run has passed")) {
				t.Errorf("decision = %v (%s), want a refusal naming step 1", d.Verdict, d.Reason)
			}
		})
	}
}

// rulingDuringPlanning reclassifies crm.lookup as unknown the moment the
// planning asks for its schema: a ruling landing mid-planning.
type rulingDuringPlanning struct{ catalog staticCatalog }

func (s rulingDuringPlanning) Schema(id domain.ToolID) (string, string, map[string]any, bool) {
	if id == "crm.lookup" {
		s.catalog[id] = domain.EffectUnknown
	}
	return string(id), "available", map[string]any{}, true
}

func TestPlan_aRulingLandingMidPlanning_isReadOnceForTheWholeTurn(t *testing.T) {
	t.Parallel()

	// One planning reads each tool's classification once. Read twice, a
	// passed step's read could be offered under the first answer and named
	// awaiting a ruling under the second — a tool the run has put behind it
	// counted on the Tools waiting panel.
	planner := &turnPlanner{script: []Proposal{call("kb.search"), call("kb.search")}}
	h, start, catalog := passedHarness(t, planner)
	h.runner.deps.Schemas = describing{"crm.lookup": true, "crm.note": true, "kb.search": true}
	advanceTurns(t, h, start, 1)
	h.runner.deps.Schemas = rulingDuringPlanning{catalog}

	for turn := 1; turn <= 2; turn++ {
		advanceTurns(t, h, start, 1)
		var p domain.PlannedPayload
		if err := h.lastPayloadOf(t, domain.StepPlanned, &p); err != nil {
			t.Fatalf("payload: %v", err)
		}
		if slices.Contains(p.AwaitingRuling, "crm.lookup") {
			t.Errorf("turn %d: awaiting %v, want no passed step's tool in it", turn+1, p.AwaitingRuling)
		}
		if turn == 2 && !slices.Contains(p.ClosedTools, "crm.lookup") {
			t.Errorf("turn 3: closed %v, want the tool closed once ruled unknown", p.ClosedTools)
		}
	}
}

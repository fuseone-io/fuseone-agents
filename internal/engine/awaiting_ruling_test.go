package engine

import (
	"context"
	"testing"

	"github.com/fuseone/agents/internal/domain"
)

// A tool nobody has classified used to be offered with its full schema, and
// the Gate refused every call to it: a turn spent per run, for ever, with
// nobody told. NT-023 decision 1 withholds it from the model, names it, and
// leaves the Gate's contract check exactly where it was.

func describedCRM() describing {
	return describing{"crm.lookup": true, "crm.note": true, "crm.refund": true}
}

func TestPlan_anUnclassifiedPackTool_isWithheldNamedAndRecorded(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	planner := &capturingPlanner{}
	h.runner.deps.Planner = planner
	h.runner.deps.Schemas = describedCRM()
	h.runner.deps.Catalog = staticCatalog{"crm.lookup": domain.EffectRead, "crm.note": domain.EffectUnknown, "crm.refund": domain.EffectFinancial}

	if _, err := h.runner.Advance(context.Background(), h.start(t, generousBudget())); err != nil {
		t.Fatalf("Advance: %v", err)
	}

	in := planner.inputs[0]
	if len(in.AwaitingRuling) != 1 || in.AwaitingRuling[0] != "crm.note" {
		t.Errorf("AwaitingRuling = %v, want the unclassified tool", in.AwaitingRuling)
	}
	if len(in.Unavailable) != 0 {
		t.Errorf("Unavailable = %v; a tool waiting for a ruling is not an unavailable one", in.Unavailable)
	}
	var p domain.PlannedPayload
	if err := h.payloadOf(t, domain.StepPlanned, &p); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if len(p.AwaitingRuling) != 1 || p.AwaitingRuling[0] != "crm.note" {
		t.Errorf("recorded %v, want the trail to name the tool held back", p.AwaitingRuling)
	}
}

func TestPlan_aToolNeverInTheCatalogue_isWithheldLikeAnUnclassifiedOne(t *testing.T) {
	t.Parallel()

	// Discovery stores a tool before anyone rules on it, and a stale ruling
	// reads as no effect at all: absence from the effect view is unknown.
	h := newHarness(t)
	planner := &capturingPlanner{}
	h.runner.deps.Planner = planner
	h.runner.deps.Schemas = describedCRM()
	h.runner.deps.Catalog = staticCatalog{"crm.lookup": domain.EffectRead, "crm.refund": domain.EffectFinancial}

	if _, err := h.runner.Advance(context.Background(), h.start(t, generousBudget())); err != nil {
		t.Fatalf("Advance: %v", err)
	}

	if got := planner.inputs[0].AwaitingRuling; len(got) != 1 || got[0] != "crm.note" {
		t.Errorf("AwaitingRuling = %v, want crm.note", got)
	}
}

func TestPlan_aRemovedServersUnclassifiedTool_isUnavailableNotAwaiting(t *testing.T) {
	t.Parallel()

	// The precedence NT-023 fixes: a tool whose server is gone is reported as
	// gone, whatever its classification, so no list claims a ruling would
	// bring it back.
	h := newHarness(t)
	planner := &capturingPlanner{}
	h.runner.deps.Planner = planner
	h.runner.deps.Schemas = describing{"crm.lookup": true, "crm.refund": true}
	h.runner.deps.Catalog = staticCatalog{"crm.lookup": domain.EffectRead, "crm.refund": domain.EffectFinancial}
	h.runner.deps.Connections = holding{}
	h.runner.deps.Servers = &expecting{servers: map[string]bool{}}

	if _, err := h.runner.Advance(context.Background(), h.start(t, generousBudget())); err != nil {
		t.Fatalf("Advance: %v", err)
	}

	in := planner.inputs[0]
	if len(in.Unavailable) != 1 || in.Unavailable[0] != "crm.note" {
		t.Errorf("Unavailable = %v, want crm.note", in.Unavailable)
	}
	if len(in.AwaitingRuling) != 0 {
		t.Errorf("AwaitingRuling = %v, want nothing: the server is gone", in.AwaitingRuling)
	}
}

func TestPlan_aPlatformToolWithNoCatalogueEffect_isNeverWithheld(t *testing.T) {
	t.Parallel()

	// Platform tools are served by the platform and classified by it; the
	// harness's catalogue knows none of them but context read.
	h := newHarness(t)
	planner := &capturingPlanner{}
	h.runner.deps.Planner = planner
	h.runner.deps.Schemas = describedCRM()
	start := h.start(t, generousBudget())
	start.MemoryLearning = domain.MemoryLearningPolicy{Mode: domain.MemoryLearningReview}

	if _, err := h.runner.Advance(context.Background(), start); err != nil {
		t.Fatalf("Advance: %v", err)
	}

	for _, id := range planner.inputs[0].AwaitingRuling {
		if id.PlatformOwned() {
			t.Errorf("platform tool %s was withheld", id)
		}
	}
}

// rulingMidRun proposes one read, and lands a ruling for crm.note while it
// does: the classification sync reaching the worker during a run.
type rulingMidRun struct {
	catalog staticCatalog
	inputs  []PlanInput
}

func (p *rulingMidRun) Plan(_ context.Context, in PlanInput) (Proposal, error) {
	p.inputs = append(p.inputs, in)
	if len(p.inputs) == 1 {
		p.catalog["crm.note"] = domain.EffectWrite
		return Proposal{Tool: "crm.lookup", Args: []byte(`{}`)}, nil
	}
	return Proposal{Done: true, Outcome: "completed"}, nil
}

func TestPlan_aRulingThatLandsMidRun_isOfferedAtTheNextPlanning(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	catalog := staticCatalog{"crm.lookup": domain.EffectRead, "crm.refund": domain.EffectFinancial}
	planner := &rulingMidRun{catalog: catalog}
	h.runner.deps.Planner = planner
	h.runner.deps.Schemas = describedCRM()
	h.runner.deps.Catalog = catalog

	start := h.start(t, generousBudget())
	for turn := 0; turn < 2; turn++ {
		if _, err := h.runner.Advance(context.Background(), start); err != nil {
			t.Fatalf("Advance turn %d: %v", turn, err)
		}
	}

	if len(planner.inputs) < 2 {
		t.Fatalf("planned %d times, want a second planning after the ruling", len(planner.inputs))
	}
	if got := planner.inputs[0].AwaitingRuling; len(got) != 1 {
		t.Fatalf("first planning AwaitingRuling = %v, want crm.note held back", got)
	}
	if got := planner.inputs[1].AwaitingRuling; len(got) != 0 {
		t.Errorf("second planning AwaitingRuling = %v, want the ruled tool offered", got)
	}
}

func TestAct_aWithheldToolCalledByName_isStillRefusedUnderContract(t *testing.T) {
	t.Parallel()

	// Withholding saves a turn; it is not the control. A model that writes
	// the name anyway meets the same Gate check as before.
	h := newHarness(t, Proposal{Tool: "crm.note", Args: []byte(`{}`)}, Proposal{Done: true, Outcome: "completed"})
	h.runner.deps.Schemas = describedCRM()
	h.runner.deps.Catalog = staticCatalog{"crm.lookup": domain.EffectRead, "crm.refund": domain.EffectFinancial}

	if _, err := h.runner.Advance(context.Background(), h.start(t, generousBudget())); err != nil {
		t.Fatalf("Advance: %v", err)
	}

	var d domain.GateDecidedPayload
	if err := h.payloadOf(t, domain.StepGateDecided, &d); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if d.Rule != "contract" || d.Verdict.Executable() {
		t.Errorf("decision = %s/%v, want a contract refusal", d.Rule, d.Verdict)
	}
	if len(h.tools.invocations) != 0 {
		t.Errorf("the tool ran %d times", len(h.tools.invocations))
	}
}

package engine

import (
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/gate"
)

// A notice a policy sends to a person is bound to the room its name resolves
// to among the sealed ones (NT-022), so both the binding and the evidence the
// approver reads are computed with the rooms the run was sealed with.
func TestAct_noticeEscalatedByAPolicy_bindsTheApprovalToTheSealedRoom(t *testing.T) {
	t.Parallel()
	h := newHarness(t, Proposal{Tool: domain.ToolNotify, Args: []byte(`{"destination":"#sec-ops","text":"Done"}`)})
	start := h.start(t, generousBudget())
	start.Pack = gate.NewPack(domain.ToolNotify)
	start.Stage = domain.StageCopilot
	h.runner.deps.Catalog = staticCatalog{domain.ToolNotify: domain.EffectWrite}
	h.runner.deps.Gate = gate.New().WithPolicies(gate.Policies{Set: []domain.Policy{{
		Code: "P", Enabled: true, Resource: string(domain.ToolNotify),
		Effect: domain.PolicyEscalate, Reach: domain.ReachInstallation,
	}}})
	step := domain.Step{
		RunID: start.RunID, Seq: domain.FirstSeq, Kind: domain.StepRunStarted, Scope: start.Scope,
		AgentID: start.AgentID, VersionID: start.VersionID, At: h.runner.deps.Clock.Now(),
		Payload: mustJSON(domain.RunStartedPayload{Trigger: "cron", NoticeDestinations: []domain.NoticeDestination{noticeRoom}}),
	}
	if _, err := h.ledger.Append(t.Context(), step); err != nil {
		t.Fatal(err)
	}

	advance(t, h, start, 1)

	if len(h.tools.bindingCalls) != 1 || len(h.tools.evidenceCalls) != 1 {
		t.Fatalf("steps = %v; want one binding and one evidence call", h.kinds(t))
	}
	binding, evidence := h.tools.bindingCalls[0], h.tools.evidenceCalls[0]
	if len(binding.NoticeDestinations) != 1 || binding.NoticeDestinations[0] != noticeRoom {
		t.Errorf("binding saw %+v, want the sealed room", binding.NoticeDestinations)
	}
	if len(evidence.NoticeDestinations) != 1 || evidence.NoticeDestinations[0] != noticeRoom {
		t.Errorf("evidence saw %+v, want the sealed room", evidence.NoticeDestinations)
	}
}

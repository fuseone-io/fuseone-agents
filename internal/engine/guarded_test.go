package engine

import (
	"encoding/json"
	"testing"

	"github.com/fuseone/agents/internal/domain"
)

// The trail says why a write passed after an untrusted read: the claim's
// decision names the declaration that waived it (NT-022), and the ordinary
// write beside it, which parked, names none.
func TestAdvance_guardedClaim_decisionNamesTheDeclarationThatWaivedIt(t *testing.T) {
	t.Parallel()
	h, start := claimHarness(t,
		claimProposal(claimedCard),
		Proposal{Tool: "crm.note", Args: []byte(`{"id":"42","note":"on it"}`)},
	)
	advance(t, h, start, 2)

	guarded := map[domain.ToolID]domain.ToolID{}
	for _, st := range h.stepsOf(t, "run-1", domain.StepGateDecided) {
		var d domain.GateDecidedPayload
		if err := json.Unmarshal(st.Payload, &d); err != nil {
			t.Fatalf("decode gate_decided: %v", err)
		}
		guarded[d.Tool] = d.Guarded
	}
	if guarded[domain.ToolWorkItemClaim] != domain.ToolWorkItemClaim || guarded["crm.note"] != "" {
		t.Fatalf("guarded by tool = %v, want the claim alone to name its declaration", guarded)
	}
}

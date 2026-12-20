package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/ledger"
)

// approvalOfNotice is a run sealed with #sec-ops, waiting for a person to
// decide on a notice to it, with the arguments' digest as the engine wrote it
// or, when tampered, another one.
func approvalOfNotice(t *testing.T, tampered bool) *Server {
	t.Helper()
	store, content := ledger.NewMemory(), engine.NewMemoryContent()
	scope := domain.Scope{Company: "acme", Area: "cx"}
	args := []byte(`{"destination":"#sec-ops","text":"Two IPs blocked."}`)
	ref, err := content.Put(t.Context(), "run-notice", 2, args)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(args)
	digest := "sha256:" + hex.EncodeToString(sum[:])[:16]
	if tampered {
		digest = "sha256:0000000000000000"
	}
	room := domain.NoticeDestination{Name: "#sec-ops", Channel: "slack-main", Conversation: "C0OPS"}
	for _, step := range []domain.Step{
		{RunID: "run-notice", Kind: domain.StepRunStarted, Scope: scope, AgentID: "triage", VersionID: "v1",
			Payload: mustPayload(t, domain.RunStartedPayload{NoticeDestinations: []domain.NoticeDestination{room}})},
		{RunID: "run-notice", Kind: domain.StepApprovalRequested, Scope: scope, AgentID: "triage", VersionID: "v1",
			Payload: mustPayload(t, domain.ApprovalRequestedPayload{
				Tool: domain.ToolNotify, Effect: domain.EffectWrite, ArgsRef: ref, ArgsDigest: digest,
			})},
	} {
		if _, err := store.Append(t.Context(), step); err != nil {
			t.Fatalf("append %s: %v", step.Kind, err)
		}
	}
	return NewServer(store, "test").WithContent(content)
}

// An approver deciding on a notice sees the connection and conversation the
// room's name was bound to when the run started (NT-022), not only the name.
func TestGetApprovalEvidence_aNotice_showsTheRoomItIsBoundTo(t *testing.T) {
	t.Parallel()
	resp, err := approvalOfNotice(t, false).GetApprovalEvidence(inArea("cx", domain.RoleApprover),
		openapi.GetApprovalEvidenceRequestObject{RunId: "run-notice", AtSeq: 2})
	if err != nil {
		t.Fatalf("GetApprovalEvidence: %v", err)
	}
	got, ok := resp.(openapi.GetApprovalEvidence200JSONResponse)
	if !ok || got.Kind != openapi.ApprovalEvidenceDetailKindNotice || got.Notice == nil {
		t.Fatalf("response = %#v (%T), want the notice's room", resp, resp)
	}
	want := openapi.NoticeApprovalEvidence{Destination: "#sec-ops", Connection: "slack-main", Conversation: "C0OPS"}
	if *got.Notice != want {
		t.Fatalf("notice evidence = %+v, want %+v", *got.Notice, want)
	}
}

// Arguments that are not the ones the request recorded bind to nothing, and
// a notice whose room cannot be shown cannot be approved.
func TestGetApprovalEvidence_aNoticeWithAlteredArguments_isUnavailable(t *testing.T) {
	t.Parallel()
	resp, err := approvalOfNotice(t, true).GetApprovalEvidence(inArea("cx", domain.RoleApprover),
		openapi.GetApprovalEvidenceRequestObject{RunId: "run-notice", AtSeq: 2})
	if err != nil {
		t.Fatalf("GetApprovalEvidence: %v", err)
	}
	if _, ok := resp.(openapi.GetApprovalEvidence409ApplicationProblemPlusJSONResponse); !ok {
		t.Fatalf("response = %T, want unavailable", resp)
	}
}

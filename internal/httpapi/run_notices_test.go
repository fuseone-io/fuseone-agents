package httpapi

import (
	"testing"
	"time"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/notify"
)

// runWithNotices is a run in acme/cx that queued two notices, one posted and
// one given up on because its room stopped taking them.
func runWithNotices(t *testing.T) *Server {
	t.Helper()
	store, queue := ledger.NewMemory(), notify.NewMemory()
	scope := domain.Scope{Company: "acme", Area: "cx"}
	if _, err := store.Append(t.Context(), domain.Step{RunID: "run-n", Kind: domain.StepRunStarted, Scope: scope, AgentID: "triage", VersionID: "v1"}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	room := domain.NoticeDestination{Name: "#sec-ops", Channel: "slack-main", Conversation: "C0OPS"}
	for i, key := range []string{"run-n/3", "run-n/5"} {
		e := notify.Entry{Run: "run-n", Key: key, Agent: "triage", Scope: scope, Room: room,
			TextRef: "ref", TextDigest: "sha256:x", QueuedAt: at.Add(time.Duration(i) * time.Second)}
		if _, err := queue.Enqueue(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	if err := queue.Posted(t.Context(), "run-n", "run-n/3", "ts", at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := queue.Stopped(t.Context(), "run-n", "run-n/5", notify.CodeRoomRevoked, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	return NewServer(store, "test").WithNotices(queue)
}

// The run shows what became of each notice it queued, apart from the outcome
// of its work: a posted one, and one given up on with the reason (NT-022).
func TestListRunNotices_showsEachNoticesDelivery(t *testing.T) {
	t.Parallel()
	resp, err := runWithNotices(t).ListRunNotices(inArea("cx", domain.RoleAuthor), openapi.ListRunNoticesRequestObject{RunId: "run-n"})
	if err != nil {
		t.Fatalf("ListRunNotices: %v", err)
	}
	got, ok := resp.(openapi.ListRunNotices200JSONResponse)
	if !ok || len(got.Items) != 2 {
		t.Fatalf("response = %#v (%T), want both notices", resp, resp)
	}
	posted, stopped := got.Items[0], got.Items[1]
	if posted.State != openapi.Posted || posted.Destination != "#sec-ops" || posted.SettledAt == nil {
		t.Errorf("first = %+v, want posted to #sec-ops", posted)
	}
	if stopped.State != openapi.Stopped || stopped.Code == nil || *stopped.Code != notify.CodeRoomRevoked {
		t.Errorf("second = %+v, want stopped as the room was revoked", stopped)
	}
}

// A run the caller cannot read has no notices to show, as it has no trail.
func TestListRunNotices_aRunInAnotherArea_isNotFound(t *testing.T) {
	t.Parallel()
	resp, err := runWithNotices(t).ListRunNotices(inArea("finance", domain.RoleAuthor), openapi.ListRunNoticesRequestObject{RunId: "run-n"})
	if err != nil {
		t.Fatalf("ListRunNotices: %v", err)
	}
	if _, ok := resp.(openapi.ListRunNotices404ApplicationProblemPlusJSONResponse); !ok {
		t.Fatalf("response = %T, want not found", resp)
	}
}

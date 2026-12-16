package httpapi

import (
	"encoding/json"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
)

// holds is a worker saying which definition of cx-jira's search it was given.
func (w classifyWorld) holds(t *testing.T, worker, digest string) {
	t.Helper()
	if err := w.curator.HoldToolOffers(t.Context(), worker, []domain.ToolEntry{{
		ID: "cx-jira.search", Server: "cx-jira", Digest: digest,
		InputSchema: json.RawMessage(`{"type":"object"}`),
	}}); err != nil {
		t.Fatalf("HoldToolOffers: %v", err)
	}
}

func (w classifyWorld) rule(t *testing.T, effect openapi.Effect, digest string, also ...string) string {
	t.Helper()
	req := classifyAt(openapi.RulingLevelOwner, "cx-jira.search", effect)
	req.Body.Digest = ptr(digest)
	if also != nil {
		req.Body.AlsoJudged = &also
	}
	resp, err := w.api.ClassifyTool(grantedAt(domain.RoleCurator, cx), req)
	if err != nil {
		t.Fatalf("ClassifyTool: %v", err)
	}
	got, _ := classifyStatus(t, resp)
	return got
}

// The reviewer is shown every version in use and settles them in one ruling.
func TestClassifyTool_twoVersionsInUse_oneReviewShowsAndSettlesBoth(t *testing.T) {
	w := newClassifyWorld(t)
	w.api.WithToolDefinitions(w.curator)
	w.redefine(t)
	w.offer(t, "def-3", "Search issues, faster")
	w.holds(t, "w1", "def-2")
	w.holds(t, "w2", "def-3")

	resp, err := w.api.GetToolDefinition(grantedAt(domain.RoleCurator, cx), changeOf("cx-jira.search", "def-3"))
	if err != nil {
		t.Fatalf("GetToolDefinition: %v", err)
	}
	shown, ok := resp.(openapi.GetToolDefinition200JSONResponse)
	if !ok || shown.Others == nil || len(*shown.Others) != 1 || (*shown.Others)[0].Digest != "def-2" {
		t.Fatalf("answer = %#v, want def-2 beside def-3", resp)
	}
	if got := w.rule(t, openapi.EffectRead, "def-3", "def-2"); got != "204" {
		t.Fatalf("ruling on both = %s", got)
	}
	listed, err := w.curator.Tools(t.Context())
	if err != nil {
		t.Fatalf("Tools: %v", err)
	}
	for _, tool := range listed {
		if tool.ID == "cx-jira.search" && tool.Stale {
			t.Errorf("tool = %+v, want nothing left to review", tool)
		}
	}
}

// Naming a version nobody runs would approve something nobody was shown.
func TestClassifyTool_aVersionNotOnOffer_isRefused(t *testing.T) {
	w := newClassifyWorld(t)
	w.redefine(t)
	if got := w.rule(t, openapi.EffectRead, "def-2", "def-9"); got != "409" {
		t.Errorf("ruling on an unseen version = %s, want 409", got)
	}
}

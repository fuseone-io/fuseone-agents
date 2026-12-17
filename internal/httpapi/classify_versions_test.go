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

/*
A tool nobody ever ruled on, offered in two versions from the start.

It is not `stale`, having no ruling to overtake, so it was answered with a
refusal and the screen showed one version: every such tool took two reviews.
*/
func TestClassifyTool_neverRuledWithTwoVersionsInUse_oneReviewShowsAndSettlesBoth(t *testing.T) {
	w := newClassifyWorld(t)
	w.api.WithToolDefinitions(w.curator)
	w.offer(t, "def-1", "Search issues")
	w.offer(t, "def-2", "Search issues, faster")
	w.holds(t, "w1", "def-1")
	w.holds(t, "w2", "def-2")

	shown := w.compared(t, "def-2")
	if shown.Judged != nil || shown.Offered == nil || shown.Offered.Digest != "def-2" {
		t.Fatalf("answer = %+v, want def-2 on offer and nothing judged", shown)
	}
	if shown.Others == nil || len(*shown.Others) != 1 || (*shown.Others)[0].Description != "Search issues" {
		t.Fatalf("others = %+v, want def-1 defined", shown.Others)
	}
	if got := w.rule(t, openapi.EffectRead, "def-2", "def-1"); got != "204" {
		t.Fatalf("ruling on both = %s", got)
	}
	rulings, err := w.curator.List(t.Context(), domain.Scope{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, r := range rulings {
		if r.Tool == "cx-jira.search" && r.Judged("def-1") && r.Judged("def-2") {
			return
		}
	}
	t.Errorf("rulings = %+v, want one that judged both versions", rulings)
}

// Two people open the same first review. The one still reading is told that
// the other answered, rather than writing over the answer.
func TestGetToolDefinition_firstReviewedBySomebodyElse_isRefused(t *testing.T) {
	w := newClassifyWorld(t)
	w.api.WithToolDefinitions(w.curator)
	w.offer(t, "def-1", "Search issues")
	w.offer(t, "def-2", "Search issues, faster")
	w.holds(t, "w1", "def-1")
	w.holds(t, "w2", "def-2")
	if got := w.rule(t, openapi.EffectWrite, "def-2", "def-1"); got != "204" {
		t.Fatalf("ruling on both = %s", got)
	}

	resp, err := w.api.GetToolDefinition(grantedAt(domain.RoleCurator, cx), changeOf("cx-jira.search", "def-2"))
	if err != nil {
		t.Fatalf("GetToolDefinition: %v", err)
	}
	if _, ok := resp.(openapi.GetToolDefinition409ApplicationProblemPlusJSONResponse); !ok {
		t.Errorf("answer = %#v, want 409", resp)
	}
}

func (w classifyWorld) compared(t *testing.T, offered string) openapi.GetToolDefinition200JSONResponse {
	t.Helper()
	resp, err := w.api.GetToolDefinition(grantedAt(domain.RoleCurator, cx), changeOf("cx-jira.search", offered))
	if err != nil {
		t.Fatalf("GetToolDefinition: %v", err)
	}
	shown, ok := resp.(openapi.GetToolDefinition200JSONResponse)
	if !ok {
		t.Fatalf("answer = %#v, want the definitions", resp)
	}
	return shown
}

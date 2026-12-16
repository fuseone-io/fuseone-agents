package httpapi

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
)

// redefine has cx-jira's search published, ruled on by its owner, and
// replaced by its server.
func (w classifyWorld) redefine(t *testing.T) {
	t.Helper()
	offer := func(digest, description string) {
		var generation domain.PublishedServer
		generation.Name = "cx-jira"
		if err := w.pool.QueryRow(t.Context(),
			`select updated_at from settings where kind = 'mcp_server' and name = 'cx-jira'`,
		).Scan(&generation.Generation); err != nil {
			t.Fatalf("read the server: %v", err)
		}
		if err := w.curator.Publish(t.Context(), domain.ToolPublication{
			Servers: []domain.PublishedServer{generation},
			Entries: []domain.ToolEntry{{
				ID: "cx-jira.search", Server: "cx-jira", Digest: digest, Description: description,
				InputSchema: json.RawMessage(`{"type":"object"}`), OnSurface: true,
			}},
		}); err != nil {
			t.Fatalf("Publish: %v", err)
		}
	}
	offer("def-1", "Search issues")
	req := classifyAt(openapi.RulingLevelOwner, "cx-jira.search", openapi.EffectRead)
	req.Body.Digest = ptr("def-1")
	resp, err := w.api.ClassifyTool(grantedAt(domain.RoleCurator, cx), req)
	if err != nil {
		t.Fatalf("ClassifyTool: %v", err)
	}
	if got, detail := classifyStatus(t, resp); got != "204" {
		t.Fatalf("ClassifyTool = %s %s", got, detail)
	}
	offer("def-2", "Search and close issues")
}

// The owner reads both sides of the change, through the real store.
func TestGetToolDefinition_aRedefinedTool_answersWhatWasJudgedAndWhatIsOffered(t *testing.T) {
	w := newClassifyWorld(t)
	w.api.WithToolDefinitions(w.curator)
	w.redefine(t)

	resp, err := w.api.GetToolDefinition(grantedAt(domain.RoleCurator, cx),
		openapi.GetToolDefinitionRequestObject{ToolId: "cx-jira.search"})
	if err != nil {
		t.Fatalf("GetToolDefinition: %v", err)
	}
	got, ok := resp.(openapi.GetToolDefinition200JSONResponse)
	if !ok || got.Judged == nil || got.Offered == nil {
		t.Fatalf("answer = %#v, want both definitions", resp)
	}
	if got.Judged.Description != "Search issues" || got.Offered.Description != "Search and close issues" {
		t.Errorf("judged %q, offered %q", got.Judged.Description, got.Offered.Description)
	}
}

// Whoever may not rule on the tool hears the same as for one that does not
// exist, and whoever rules nowhere is refused.
func TestGetToolDefinition_outOfReach_doesNotConfirmTheTool(t *testing.T) {
	w := newClassifyWorld(t)
	w.api.WithToolDefinitions(w.curator)
	for _, one := range []struct {
		name   string
		caller context.Context
		tool   string
		want   string
	}{
		{"a sibling area's curator", grantedAt(domain.RoleCurator, cx), "fin-jira.search", "404"},
		{"an area's curator, the platform's tool", grantedAt(domain.RoleCurator, cx), "github.search", "404"},
		{"a tool nobody published", grantedAt(domain.RoleCurator, cx), "cx-jira.nope", "404"},
		{"an author of the same area", grantedAt(domain.RoleAuthor, cx), "cx-jira.search", "403"},
		{"the platform's curator", as(domain.RoleCurator), "fin-jira.search", "200"},
	} {
		resp, err := w.api.GetToolDefinition(one.caller, openapi.GetToolDefinitionRequestObject{ToolId: one.tool})
		if err != nil {
			t.Fatalf("%s: %v", one.name, err)
		}
		got := "other"
		switch resp.(type) {
		case openapi.GetToolDefinition200JSONResponse:
			got = "200"
		case openapi.GetToolDefinition403ApplicationProblemPlusJSONResponse:
			got = "403"
		case openapi.GetToolDefinition404ApplicationProblemPlusJSONResponse:
			got = "404"
		}
		if got != one.want {
			t.Errorf("%s = %s, want %s", one.name, got, one.want)
		}
	}
}

package admin_test

import (
	"encoding/json"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/testdb"
)

func definedTool(id domain.ToolID, server, digest, description, schema string) domain.ToolEntry {
	return domain.ToolEntry{
		ID: id, Server: server, Digest: digest, Description: description,
		InputSchema: json.RawMessage(schema), OnSurface: true,
	}
}

/*
What a ruling judged is still readable after the server replaced it.

The ruling keeps only a digest, so without the definition behind it nobody can
say what changed, and the second look is a guess.
*/
func TestPublish_aDefinitionReplacedByTheServer_staysReadableByItsDigest(t *testing.T) {
	curator := admin.NewCurator(testdb.Isolated(t))
	publish(t, curator, standalone([]domain.ToolEntry{
		definedTool("crm.lookup", "crm", "def-old", "Look a customer up", `{"type":"object"}`),
	}))
	publish(t, curator, standalone([]domain.ToolEntry{
		definedTool("crm.lookup", "crm", "def-new", "Look up and close", `{"type":"object","required":["force"]}`),
	}))

	got, err := curator.Definitions(t.Context(), "def-old", "def-new", "def-never-seen")
	if err != nil {
		t.Fatalf("Definitions: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("definitions = %v, want the two published and nothing for the third", got)
	}
	if old := got["def-old"]; old.Description != "Look a customer up" || string(old.InputSchema) != `{"type":"object"}` {
		t.Errorf("the judged definition = %+v", old)
	}
	if now := got["def-new"]; now.Description != "Look up and close" {
		t.Errorf("the offered definition = %+v", now)
	}
}

// A schema may legally carry an escaped NUL, which jsonb refuses. One tool's
// odd default must not stop the whole catalogue from being published.
func TestPublish_aSchemaWithAnEscapedNul_isStoredRatherThanStoppingTheCatalogue(t *testing.T) {
	curator := admin.NewCurator(testdb.Isolated(t))
	schema := `{"default":"a\u0000b"}`
	publish(t, curator, standalone([]domain.ToolEntry{definedTool("crm.odd", "crm", "def-nul", "Odd", schema)}))

	got, err := curator.Definitions(t.Context(), "def-nul")
	if err != nil {
		t.Fatalf("Definitions: %v", err)
	}
	if string(got["def-nul"].InputSchema) != schema {
		t.Errorf("schema = %s, want it as it was offered", got["def-nul"].InputSchema)
	}
}

// The listing says which definition was judged, which is what a reader asks
// Definitions for.
func TestTools_aStaleRuling_namesTheDefinitionItJudged(t *testing.T) {
	curator := admin.NewCurator(testdb.Isolated(t))
	lapse(t, curator, "crm.lookup", "def-a", "def-b")

	got := toolNamed(t, curator, "crm.lookup")
	if !got.Stale || got.RuledDigest != "def-a" || got.Digest != "def-b" {
		t.Errorf("stale=%v ruled=%q offered=%q, want the ruling on def-a overtaken by def-b",
			got.Stale, got.RuledDigest, got.Digest)
	}
}

// lapse publishes a tool, rules on it, and has its server replace it.
func lapse(t *testing.T, curator *admin.Curator, tool domain.ToolID, judged, now string) {
	t.Helper()
	publish(t, curator, standalone([]domain.ToolEntry{definedTool(tool, "crm", judged, "before", `{}`)}))
	if err := curator.Classify(t.Context(), domain.Scope{}, domain.ToolClassification{
		Tool: tool, Effect: domain.EffectRead, By: "usr_ana", Digest: judged,
	}); err != nil {
		t.Fatalf("Classify: %v", err)
	}
	publish(t, curator, standalone([]domain.ToolEntry{definedTool(tool, "crm", now, "after", `{}`)}))
}

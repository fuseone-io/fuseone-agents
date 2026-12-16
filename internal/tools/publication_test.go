package tools_test

import (
	"context"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/tools"
)

// A server that answered with no tools has still answered: the publication
// names it, so its earlier tools are dropped rather than left on offer. A
// server that was removed is no longer this catalogue's to speak for.
func TestPublication_namesEveryConnectedServer_evenOneOfferingNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := tools.NewCatalog(engine.NewMemoryContent())
	t.Cleanup(func() { _ = c.Close() })
	for name, list := range map[string][]*mcp.Tool{
		"crm":    {{Name: "lookup"}},
		"github": nil,
		"gone":   {{Name: "anything"}},
	} {
		if err := c.AddServer(ctx, name, &fakeServer{list: list}, nil); err != nil {
			t.Fatalf("AddServer %s: %v", name, err)
		}
	}
	if err := c.RemoveServer("gone"); err != nil {
		t.Fatalf("RemoveServer: %v", err)
	}

	pub := c.Publication()

	if !slices.Equal(pub.ServerNames(), []string{"crm", "github"}) {
		t.Fatalf("Servers = %v, want the two connected, including the one offering nothing", pub.Servers)
	}
	if len(pub.Entries) != 1 || pub.Entries[0].ID != "crm.lookup" {
		t.Fatalf("Entries = %+v, want crm.lookup alone", pub.Entries)
	}
}

// A publication carries the whole schema a ruling judges, envelope included:
// the administration keeps it, and has no other way to learn it.
func TestPublication_carriesTheWholeSchemaBehindTheDigest(t *testing.T) {
	t.Parallel()
	c := tools.NewCatalog(engine.NewMemoryContent())
	t.Cleanup(func() { _ = c.Close() })
	if err := c.AddServer(t.Context(), "crm", &fakeServer{list: []*mcp.Tool{{
		Name: "lookup", InputSchema: map[string]any{"type": "object", "required": []any{"id"}},
	}}}, nil); err != nil {
		t.Fatalf("AddServer: %v", err)
	}

	got := string(c.Publication().Entries[0].InputSchema)
	if want := `{"required":["id"],"type":"object"}`; got != want {
		t.Errorf("schema = %s, want %s", got, want)
	}
}

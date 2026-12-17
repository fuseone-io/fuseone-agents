package main

import (
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/testdb"
	"github.com/fuseone/agents/internal/tools"
)

/*
A server answering from two versions at once, as it happened in production:
two workers started seconds apart and were given different definitions, and
every approval left one of them refusing the tool.
*/
func TestToolVersions_twoWorkersGivenDifferentOnes_bothRunOnceBothAreApproved(t *testing.T) {
	pool := testdb.Isolated(t)
	curator := admin.NewCurator(pool)
	first := workerGiven(t, curator, "worker-1", "Searches ~454 operations")
	second := workerGiven(t, curator, "worker-2", "Searches ~465 operations")

	approve := func() {
		t.Helper()
		if err := curator.Classify(t.Context(), domain.Scope{}, domain.ToolClassification{
			Tool: "jira.discover", Effect: domain.EffectRead, By: "usr_ana", Digest: lookupEntry(t, curator).Digest,
		}); err != nil {
			t.Fatalf("Classify: %v", err)
		}
	}
	approve()
	if got := lookupEntry(t, curator); !got.Stale {
		t.Fatalf("one version approved and the screen says it is settled: %+v", got)
	}
	approve()

	for name, worker := range map[string]*tools.Catalog{"worker-1": first, "worker-2": second} {
		if _, err := worker.Sync(t.Context(), curator, domain.Scope{}); err != nil {
			t.Fatalf("Sync: %v", err)
		}
		if got := worker.Entries()[0]; got.Stale || got.Effect != domain.EffectRead {
			t.Errorf("%s refuses the tool: %+v", name, got)
		}
	}
	if got := lookupEntry(t, curator); got.Stale {
		t.Errorf("still awaiting review: %+v", got)
	}
}

func workerGiven(t *testing.T, curator *admin.Curator, name, description string) *tools.Catalog {
	t.Helper()
	catalog := tools.NewCatalog(engine.NewMemoryContent())
	t.Cleanup(func() { _ = catalog.Close() })
	if err := catalog.AddServer(t.Context(), "jira", &redefiningServer{offers: []*mcp.Tool{{
		Name: "discover", Description: description, InputSchema: map[string]any{"type": "object"},
	}}}, nil); err != nil {
		t.Fatalf("AddServer: %v", err)
	}
	pub := catalog.Publication()
	pub.Servers[0].Unmanaged, pub.Holder = true, name
	if err := curator.Publish(t.Context(), pub); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	holdToolOffers(t.Context(), catalog, curator, name)
	return catalog
}

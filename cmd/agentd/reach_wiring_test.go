package main

import (
	"testing"

	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

/*
The reach of a shared connector tool reaches the engine through every layer
the worker stacks on the connector layer (NT-020). A layer that answered Scope
and not Reach would hide the shared areas, and the Gate would stop every run
of an area the tool is shared with.
*/
func TestWorkerCatalog_aSharedConnectorTool_carriesItsSharedAreasToTheEngine(t *testing.T) {
	t.Parallel()
	native := connectortools.New(nil, nil, engine.NewMemoryContent(), nil)
	if err := native.SetInstances([]connectortools.Instance{{
		Name: "logs", Connector: "elasticsearch", Enabled: true,
		Scope: domain.Scope{Company: "acme", Area: "cx"}, SharedWith: []domain.AreaID{"fin"},
	}}); err != nil {
		t.Fatalf("SetInstances: %v", err)
	}
	catalog := (&workerParts{native: native}).deps(nil, nil).Catalog

	reach, ok := engine.ReachThrough(catalog, "elasticsearch.logs.top_ips")
	if !ok || !reach.Reaches(domain.Scope{Company: "acme", Area: "fin"}) {
		t.Errorf("reach through the worker's catalogue = %+v, %v; want it shared with fin", reach, ok)
	}
}

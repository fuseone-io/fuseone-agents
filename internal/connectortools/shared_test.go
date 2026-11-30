package connectortools

import (
	"context"
	"errors"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

// An instance shares only from an area and only within its company: a list on
// a company's or the installation's instance, or naming its own area, adds
// nothing, whatever wrote it (NT-020).
func TestInstanceReach_sharesOnlyFromAnAreaWithinItsCompany(t *testing.T) {
	t.Parallel()
	shared := []domain.AreaID{"fin", "cx", ""}
	fin := domain.Scope{Company: "acme", Area: "fin"}
	cases := map[string]struct {
		scope   domain.Scope
		reaches map[domain.Scope]bool
	}{
		"an area's instance": {domain.Scope{Company: "acme", Area: "cx"}, map[domain.Scope]bool{
			{Company: "acme", Area: "cx"}: true, fin: true, {Company: "acme", Area: "ops"}: false,
		}},
		"a company's instance": {domain.Scope{Company: "acme"}, map[domain.Scope]bool{
			fin: true, {Company: "other", Area: "fin"}: false,
		}},
		"the installation's instance": {domain.Scope{Company: domain.Installation}, map[domain.Scope]bool{fin: true}},
	}
	for name, c := range cases {
		reach := Instance{Scope: c.scope, SharedWith: shared}.Reach()
		for run, want := range c.reaches {
			if got := reach.Reaches(run); got != want {
				t.Errorf("%s: Reaches(%v) = %v, want %v", name, run, got, want)
			}
		}
	}
	if got := (Instance{Scope: domain.Scope{Company: "acme"}, SharedWith: shared}).Reach().Shared; len(got) != 0 {
		t.Errorf("a company's instance shared with %v, want nothing added", got)
	}
}

// The layer answers a tool's reach, and reserves a call from an area the
// instance is shared with as from its own (NT-020). The Gate and the layer
// judge the same reach, so neither allows what the other refuses.
func TestLayer_aSharedInstance_reachesAndReservesFromItsSharedAreas(t *testing.T) {
	t.Parallel()
	cx := domain.Scope{Company: "acme", Area: "cx"}
	layer := New(nil, nil, engine.NewMemoryContent(), &vaultSpy{})
	if err := layer.SetInstances([]Instance{{
		Name: "logs", Connector: "elasticsearch", Enabled: true, Scope: cx,
		SharedWith: []domain.AreaID{"fin"},
	}}); err != nil {
		t.Fatalf("SetInstances: %v", err)
	}
	tool := domain.ToolID("elasticsearch.logs.top_ips")

	reach, ok := layer.Reach(tool)
	if !ok || reach.Origin != cx || !reach.Reaches(domain.Scope{Company: "acme", Area: "fin"}) {
		t.Fatalf("Reach = %+v, %v; want cx shared with fin", reach, ok)
	}
	for run, inReach := range map[domain.Scope]bool{
		{Company: "acme", Area: "fin"}: true, {Company: "acme", Area: "ops"}: false,
	} {
		err := layer.Reserve(context.Background(), engine.Call{Tool: tool, Scope: run})
		if got := !errors.Is(err, ErrOutOfScope); got != inReach {
			t.Errorf("Reserve from %v = %v, want in reach %v", run, err, inReach)
		}
	}
}

// A Vault is never shared: a list stored on one adds nothing (NT-020).
func TestInstanceReach_aVault_isNeverShared(t *testing.T) {
	t.Parallel()
	reach := Instance{Connector: "vault", Scope: domain.Scope{Company: "acme", Area: "cx"},
		SharedWith: []domain.AreaID{"fin"}}.Reach()
	if len(reach.Shared) != 0 {
		t.Errorf("a vault shared with %v, want nothing", reach.Shared)
	}
}

// The catalogue entries of a shared instance carry the areas it is shared
// with, for publication and the tool listing to read (NT-020).
func TestToolEntries_ofASharedInstance_carryItsSharedAreas(t *testing.T) {
	t.Parallel()
	got := toolEntriesFor([]Instance{{
		Name: "logs", Connector: "elasticsearch", Enabled: true,
		Scope: domain.Scope{Company: "acme", Area: "cx"}, SharedWith: []domain.AreaID{"fin"},
	}})
	if len(got) == 0 {
		t.Fatal("no entries")
	}
	for _, e := range got {
		if len(e.Shared) != 1 || e.Shared[0] != (domain.Scope{Company: "acme", Area: "fin"}) {
			t.Errorf("%s shared with %v, want acme/fin", e.ID, e.Shared)
		}
	}
}

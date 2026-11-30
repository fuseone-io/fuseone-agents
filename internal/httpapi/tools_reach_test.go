package httpapi

import (
	"testing"

	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

// The tools a target offers include those shared with it (NT-020), as the
// agent editor of that area needs to see them.
func TestToolsInReach_keepsATargetsSharedTools(t *testing.T) {
	t.Parallel()
	shared := domain.ToolEntry{
		ID: "elasticsearch.logs.top_ips", Scope: domain.Scope{Company: "acme", Area: "cx"},
		Shared: []domain.Scope{{Company: "acme", Area: "fin"}},
	}
	for target, kept := range map[domain.Scope]bool{
		{Company: "acme", Area: "fin"}: true, {Company: "acme", Area: "ops"}: false,
	} {
		keep := func(runtime domain.Scope) bool { return runtime.Contains(target) }
		if got := len(toolsInReach([]domain.ToolEntry{shared}, keep)) == 1; got != kept {
			t.Errorf("kept for %v = %v, want %v", target, got, kept)
		}
	}
}

// The curators of an area an instance is shared with see it, read-only, so
// they know where their tools come from (NT-020). A sibling it is not shared
// with sees nothing of it.
func TestConnectorListing_anAreaItIsSharedWith_seesItReadOnly(t *testing.T) {
	t.Parallel()
	instance := connectortools.ConfiguredInstance{
		Instance: connectortools.Instance{
			Name: "logs", Connector: "elasticsearch", Enabled: true,
			Scope: domain.Scope{Company: "acme", Area: "cx"}, SharedWith: []domain.AreaID{"fin"},
		},
		ScopeKind: settings.ScopeArea,
	}
	curatorOf := func(area domain.AreaID) domain.Principal {
		return domain.Principal{ID: "usr", Kind: domain.PrincipalUser, Grants: []domain.Grant{
			{Scope: domain.Scope{Company: "acme", Area: area}, Role: domain.RoleCurator},
		}}
	}
	for area, want := range map[domain.AreaID][2]bool{
		"fin": {true, false}, "ops": {false, false}, "cx": {true, true},
	} {
		listed, editable := connectorListing(curatorOf(area), instance)
		if listed != want[0] || editable != want[1] {
			t.Errorf("curator of %s: listed %v editable %v, want %v %v", area, listed, editable, want[0], want[1])
		}
	}
}

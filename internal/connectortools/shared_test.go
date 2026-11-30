package connectortools

import (
	"testing"

	"github.com/fuseone/agents/internal/domain"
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

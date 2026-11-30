package domain_test

import (
	"testing"

	"github.com/fuseone/agents/internal/domain"
)

/*
Where a tool may be used (NT-020): its origin, and the areas it is shared with.
With no shared areas it is exactly its origin, as before; a shared area reaches
that area and nothing beside it, and never the company above it.
*/

func TestToolReach_reachesItsOriginAndItsSharedAreas_andNothingBeside(t *testing.T) {
	t.Parallel()
	cx := domain.Scope{Company: "acme", Area: "cx"}
	reach := domain.ToolReach{Origin: cx, Shared: []domain.Scope{{Company: "acme", Area: "fin"}}}
	for run, want := range map[domain.Scope]bool{
		cx:                              true,
		{Company: "acme", Area: "fin"}:  true,
		{Company: "acme", Area: "ops"}:  false,
		{Company: "acme"}:               false,
		{Company: "other", Area: "fin"}: false,
		{Company: domain.Installation}:  false,
	} {
		if got := reach.Reaches(run); got != want {
			t.Errorf("Reaches(%v) = %v, want %v", run, got, want)
		}
	}
}

func TestToolReach_withNoSharedAreas_isItsOrigin(t *testing.T) {
	t.Parallel()
	for _, origin := range []domain.Scope{
		{Company: domain.Installation}, {Company: "acme"}, {Company: "acme", Area: "cx"},
	} {
		reach := domain.ReachOf(origin)
		for _, run := range []domain.Scope{{Company: "acme", Area: "cx"}, {Company: "acme", Area: "fin"}, {Company: "other"}} {
			if reach.Reaches(run) != origin.Contains(run) {
				t.Errorf("ReachOf(%v).Reaches(%v) = %v, want Contains", origin, run, reach.Reaches(run))
			}
		}
	}
}

// The zero reach reaches nothing, as the zero scope does.
func TestToolReach_zero_reachesNothing(t *testing.T) {
	t.Parallel()
	if (domain.ToolReach{}).Reaches(domain.Scope{Company: "acme", Area: "cx"}) {
		t.Error("the zero reach reached a run")
	}
}

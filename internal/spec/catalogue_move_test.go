package spec_test

import (
	"context"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/domain"
)

/*
An agent whose current version moved to another area is listed there and only there.

The current version is chosen first and the scope filters it second. Filtered first, the old
area kept listing the version it no longer runs, and a caller that judged permission on that
listing judged the wrong area (NT-026).
*/
func TestList_anAgentMovedToAnotherArea_isListedOnlyWhereItsCurrentVersionLives(t *testing.T) {
	r := openRegistry(t)
	ctx := context.Background()
	if err := r.Publish(ctx, published(t, definition), "usr_ana", "acme"); err != nil {
		t.Fatalf("publish in cx: %v", err)
	}
	moved := strings.Replace(definition, "area: cx", "area: finance", 1)
	if err := r.Publish(ctx, published(t, moved), "usr_ana", "acme"); err != nil {
		t.Fatalf("publish in finance: %v", err)
	}

	for area, want := range map[domain.AreaID]int{"cx": 0, "finance": 1} {
		agents, err := r.List(ctx, domain.Scope{Company: "acme", Area: area}, false)
		if err != nil {
			t.Fatalf("List %s: %v", area, err)
		}
		if len(agents) != want {
			t.Errorf("List %s = %v, want %d", area, agents, want)
		}
	}
}

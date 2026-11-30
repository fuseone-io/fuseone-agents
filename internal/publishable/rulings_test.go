package publishable

import (
	"context"
	"testing"

	"github.com/fuseone/agents/internal/domain"
)

type entries []domain.ToolEntry

func (e entries) Tools(context.Context) ([]domain.ToolEntry, error) { return e, nil }

// An agent of an area a connector is shared with may name its tools, and one
// of an area it is not shared with may not (NT-020): publication reads the
// same reach the Gate judges.
func TestRulings_aToolSharedWithTheAgentsArea_isOffered(t *testing.T) {
	t.Parallel()
	cx := domain.Scope{Company: "acme", Area: "cx"}
	c := Checker{Tools: entries{{
		ID: "elasticsearch.logs.top_ips", OnSurface: true, Scope: cx,
		Shared: []domain.Scope{{Company: "acme", Area: "fin"}},
	}}}
	for scope, offered := range map[domain.Scope]bool{
		cx: true, {Company: "acme", Area: "fin"}: true, {Company: "acme", Area: "ops"}: false,
	} {
		rulings, err := c.Rulings(context.Background(), scope)
		if err != nil {
			t.Fatalf("Rulings: %v", err)
		}
		if _, got := rulings["elasticsearch.logs.top_ips"]; got != offered {
			t.Errorf("offered to %v = %v, want %v", scope, got, offered)
		}
	}
}

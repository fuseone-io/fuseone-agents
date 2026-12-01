package httpapi

import (
	"context"
	"slices"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/scope"
	"github.com/fuseone/agents/internal/testdb"
)

/*
The areas an instance stored at an area may be shared with (NT-020): the other
areas of its company, for whoever configures connectors at that area. An area's
administrator holds no grant in its siblings, and still chooses among them.
*/
func TestListShareableAreas_offersTheSiblingsToWhoeverConfiguresTheArea(t *testing.T) {
	pool := testdb.Isolated(t)
	if _, err := pool.Exec(context.Background(), `
		insert into companies (company_id, name) values ('acme', 'Acme'), ('globex', 'Globex') on conflict do nothing;
		insert into scopes (company_id, area_id, label) values
			('acme', 'cx', 'CX'), ('acme', 'finance', 'Finance'), ('acme', 'ops', 'Ops'), ('globex', 'lab', 'Lab')
		on conflict do nothing`); err != nil {
		t.Fatalf("register the areas: %v", err)
	}
	server := NewServer(ledger.NewMemory(), "test").WithAreas(scope.NewStore(pool))
	list := func(caller context.Context, area string) openapi.ListShareableAreasResponseObject {
		t.Helper()
		resp, err := server.ListShareableAreas(caller, openapi.ListShareableAreasRequestObject{
			Params: openapi.ListShareableAreasParams{Company: "acme", Area: area},
		})
		if err != nil {
			t.Fatalf("ListShareableAreas: %v", err)
		}
		return resp
	}

	resp, ok := list(grantedAt(domain.RoleAdmin, cx), "cx").(openapi.ListShareableAreas200JSONResponse)
	if !ok {
		t.Fatalf("the area's admin = %T, want 200", resp)
	}
	var got []string
	for _, item := range resp.Items {
		got = append(got, item.Area)
	}
	if !slices.Equal(got, []string{"finance", "ops"}) {
		t.Errorf("areas = %v, want finance and ops: the siblings, not the area itself nor another company's", got)
	}
	if resp.Items[0].Label == nil || *resp.Items[0].Label != "Finance" {
		t.Errorf("label = %v, want Finance", resp.Items[0].Label)
	}

	for name, caller := range map[string]context.Context{
		"an admin of a sibling area": grantedAt(domain.RoleAdmin, domain.Scope{Company: "acme", Area: "finance"}),
		"an author in the area":      grantedAt(domain.RoleAuthor, cx),
	} {
		if _, refused := list(caller, "cx").(openapi.ListShareableAreas403ApplicationProblemPlusJSONResponse); !refused {
			t.Errorf("%s was answered", name)
		}
	}
}

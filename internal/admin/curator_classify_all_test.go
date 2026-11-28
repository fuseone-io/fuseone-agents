package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
)

/*
Several rulings at once, from one confirmation (bulk classification).

All of them or none: a batch that stopped halfway would leave a curator who
confirmed forty rulings with some recorded and some not, and nothing on the
screen to say which. Each ruling is still its own act in the trail, attributed
to whoever made it, never one event standing for the lot.
*/

func TestClassifyAll_recordsEveryRuling_eachWithItsOwnEvent(t *testing.T) {
	pool, c := ownedWorld(t)
	ctx := context.Background()
	owner, err := admin.OwnerRuling(ownerOf(t, c, "cx-jira.search"), domain.ToolClassification{
		Tool: "cx-jira.search", Effect: domain.EffectRead, By: "usr_cx",
	})
	if err != nil {
		t.Fatalf("OwnerRuling: %v", err)
	}
	if err := c.ClassifyAll(ctx, []admin.RulingWrite{
		owner,
		admin.PlatformRuling(platform, domain.ToolClassification{Tool: "github.search", Effect: domain.EffectRead, By: "usr_cx"}),
	}); err != nil {
		t.Fatalf("ClassifyAll: %v", err)
	}

	if got := rulingRows(t, pool, "cx-jira.search"); len(got) != 1 || got[0] != "area/acme/cx" {
		t.Errorf("cx-jira.search rulings at %v, want area/acme/cx", got)
	}
	if got := rulingRows(t, pool, "github.search"); len(got) != 1 || got[0] != "installation//" {
		t.Errorf("github.search rulings at %v, want the installation", got)
	}
	var events int
	if err := pool.QueryRow(ctx, `select count(*) from admin_events
		where action = 'tool.classified' and principal_id = 'usr_cx' and target in ('cx-jira.search', 'github.search')`,
	).Scan(&events); err != nil {
		t.Fatalf("count events: %v", err)
	}
	if events != 2 {
		t.Errorf("events = %d, want one per ruling", events)
	}
}

func TestClassifyAll_oneRulingRefused_recordsNone(t *testing.T) {
	cases := map[string]func(t *testing.T, c *admin.Curator) admin.RulingWrite{
		"an effect nobody may claim": func(*testing.T, *admin.Curator) admin.RulingWrite {
			return admin.PlatformRuling(platform, domain.ToolClassification{Tool: "flagged.search", By: "usr_cx"})
		},
	}
	for name, refused := range cases {
		t.Run(name, func(t *testing.T) {
			pool, c := ownedWorld(t)
			err := c.ClassifyAll(context.Background(), []admin.RulingWrite{
				admin.PlatformRuling(platform, domain.ToolClassification{Tool: "github.search", Effect: domain.EffectRead, By: "usr_cx"}),
				refused(t, c),
			})
			if !errors.Is(err, admin.ErrNotClassifiable) {
				t.Errorf("ClassifyAll = %v, want ErrNotClassifiable", err)
			}
			if got := rulingRows(t, pool, "github.search"); len(got) != 0 {
				t.Errorf("github.search rulings at %v, want none: the batch is all or nothing", got)
			}
		})
	}
}

// An owner's ruling whose server moved since the door read it takes the
// whole batch down with it, the platform's rulings beside it included: one
// on a tool written before it, acme.search, and one after it.
func TestClassifyAll_aServerMovedSinceTheLookup_recordsNone(t *testing.T) {
	pool, c := ownedWorld(t)
	ctx := context.Background()
	owner, err := admin.OwnerRuling(ownerOf(t, c, "cx-jira.search"), domain.ToolClassification{
		Tool: "cx-jira.search", Effect: domain.EffectRead, By: "usr_cx",
	})
	if err != nil {
		t.Fatalf("OwnerRuling: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		delete from settings where kind = 'mcp_server' and name = 'cx-jira';
		insert into settings (scope_kind, company_id, area_id, kind, name, value, enabled, updated_by)
		values ('area', 'acme', 'finance', 'mcp_server', 'cx-jira', '{"transport":"http"}', true, 'usr_fin')`); err != nil {
		t.Fatalf("move the server: %v", err)
	}

	err = c.ClassifyAll(ctx, []admin.RulingWrite{
		admin.PlatformRuling(platform, domain.ToolClassification{Tool: "github.search", Effect: domain.EffectRead, By: "usr_cx"}),
		owner,
		admin.PlatformRuling(platform, domain.ToolClassification{Tool: "acme.search", Effect: domain.EffectRead, By: "usr_cx"}),
	})
	if !errors.Is(err, admin.ErrMCPServerUnknown) {
		t.Errorf("ClassifyAll = %v, want ErrMCPServerUnknown", err)
	}
	for _, tool := range []string{"acme.search", "github.search", "cx-jira.search"} {
		if got := rulingRows(t, pool, tool); len(got) != 0 {
			t.Errorf("%s rulings at %v, want none", tool, got)
		}
	}
}

func TestOwnerRuling_aToolOfAnotherServer_isRefused(t *testing.T) {
	_, c := ownedWorld(t)
	if _, err := admin.OwnerRuling(ownerOf(t, c, "cx-jira.search"), domain.ToolClassification{
		Tool: "github.search", Effect: domain.EffectRead, By: "usr_cx",
	}); err == nil {
		t.Error("OwnerRuling accepted a tool of another server")
	}
}

func TestClassifyAll_theSameToolTwice_isRefused(t *testing.T) {
	pool, c := ownedWorld(t)
	read := domain.ToolClassification{Tool: "github.search", Effect: domain.EffectRead, By: "usr_cx"}
	write := read
	write.Effect = domain.EffectWrite
	err := c.ClassifyAll(context.Background(), []admin.RulingWrite{
		admin.PlatformRuling(platform, read), admin.PlatformRuling(platform, write),
	})
	if !errors.Is(err, admin.ErrRulingRepeated) {
		t.Errorf("ClassifyAll = %v, want ErrRulingRepeated", err)
	}
	if got := rulingRows(t, pool, "github.search"); len(got) != 0 {
		t.Errorf("rulings at %v, want none", got)
	}
}

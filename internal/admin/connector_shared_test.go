package admin_test

import (
	"context"
	"slices"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

/*
Release 1 of NT-020 reads the areas an instance is shared with, and keeps them
through every write it makes, though it cannot change them yet. That is what
makes it a floor: a writer from release 2 stores the list, and an edit made by
release 1 afterwards must not drop it.
*/

func TestPutConnectorInstance_keepsTheAreasItIsSharedWith(t *testing.T) {
	instances, _, pool := newConnectorInstances(t)
	ctx := context.Background()
	cx := domain.Scope{Company: "acme", Area: "cx"}
	token := "cf-token"
	instance := cloudflareInstance()
	instance.Name = "prod"
	if err := instances.PutConnectorInstance(ctx, "usr_ana", platform, settings.ScopeArea, cx, instance, &token, false); err != nil {
		t.Fatalf("PutConnectorInstance: %v", err)
	}
	// What a release 2 writer stores, written here directly.
	if _, err := pool.Exec(ctx, `update settings set value = value || '{"sharedWith":["fin","ops"]}'
		where kind = 'connector_instance' and name = 'prod'`); err != nil {
		t.Fatalf("share the instance: %v", err)
	}

	instance.Cloudflare.ProtectedRanges = []string{"198.51.100.0/24"}
	if err := instances.PutConnectorInstance(ctx, "usr_ana", platform, settings.ScopeArea, cx, instance, nil, false); err != nil {
		t.Fatalf("PutConnectorInstance edit: %v", err)
	}

	var shared []string
	if err := pool.QueryRow(ctx, `select coalesce(array(select jsonb_array_elements_text(value->'sharedWith')), '{}')
		from settings where kind = 'connector_instance' and name = 'prod'`).Scan(&shared); err != nil {
		t.Fatalf("read the stored list: %v", err)
	}
	if !slices.Equal(shared, []string{"fin", "ops"}) {
		t.Errorf("stored sharedWith = %v, want the list kept through the edit", shared)
	}
	all, err := instances.ConnectorInstances(ctx)
	if err != nil || len(all) != 1 {
		t.Fatalf("ConnectorInstances = %+v, %v", all, err)
	}
	if got := all[0].SharedWith; !slices.Equal(got, []domain.AreaID{"fin", "ops"}) {
		t.Errorf("read sharedWith = %v, want fin and ops", got)
	}
}

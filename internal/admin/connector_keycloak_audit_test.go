package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/settings"
)

type keycloakAudit struct {
	ClientPrefixes    []string       `json:"clientPrefixes"`
	ExcludedClientIDs []string       `json:"excludedClientIds"`
	PrefixesAdded     []string       `json:"prefixesAdded"`
	PrefixesRemoved   []string       `json:"prefixesRemoved"`
	ExclusionsAdded   []string       `json:"exclusionsAdded"`
	ExclusionsRemoved []string       `json:"exclusionsRemoved"`
	Mandates          map[string]int `json:"mandates"`
}

func lastKeycloakAudit(t *testing.T, pool *pgxpool.Pool) keycloakAudit {
	t.Helper()
	var raw []byte
	if err := pool.QueryRow(context.Background(), `
		select detail from admin_events
		where action = 'connector_instance.configured' and target = 'sso'
		order by event_id desc limit 1`).Scan(&raw); err != nil {
		t.Fatalf("read the event: %v", err)
	}
	var detail struct {
		Keycloak keycloakAudit `json:"keycloak"`
	}
	if err := json.Unmarshal(raw, &detail); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return detail.Keycloak
}

// A reach change names what it moved: the prefixes and exclusions added and
// removed, beside the reach as it stands (NT-021, "the reach widens a
// mandate"). Names compare byte for byte, as Keycloak compares clientIds.
func TestWriteConnectorInstance_keycloakReachChange_recordsWhatCameAndWent(t *testing.T) {
	instances, pool := sharedFixture(t)
	secret := "kc-secret"
	if err := writeKeycloak(t, instances, keycloakInstance(), &secret); err != nil {
		t.Fatalf("first write: %v", err)
	}
	first := lastKeycloakAudit(t, pool)
	if !slices.Equal(first.PrefixesAdded, []string{"portal"}) || len(first.PrefixesRemoved) != 0 ||
		!slices.Equal(first.ExclusionsAdded, []string{"portal-core"}) || len(first.ExclusionsRemoved) != 0 {
		t.Fatalf("first write: %+v", first)
	}

	swapped := keycloakInstance()
	swapped.Keycloak.ClientPrefixes = []string{"Portal", "billing-"}
	swapped.Keycloak.ExcludedClientIDs = nil
	if err := writeKeycloak(t, instances, swapped, nil); err != nil {
		t.Fatalf("second write: %v", err)
	}
	second := lastKeycloakAudit(t, pool)
	if !slices.Equal(second.PrefixesAdded, []string{"Portal", "billing-"}) ||
		!slices.Equal(second.PrefixesRemoved, []string{"portal"}) ||
		len(second.ExclusionsAdded) != 0 || !slices.Equal(second.ExclusionsRemoved, []string{"portal-core"}) {
		t.Fatalf("second write: %+v", second)
	}
	if !slices.Equal(second.ClientPrefixes, []string{"Portal", "billing-"}) || len(second.ExcludedClientIDs) != 0 {
		t.Fatalf("reach = %v minus %v", second.ClientPrefixes, second.ExcludedClientIDs)
	}
}

// seedKeycloakMandates leaves three mandates that release this instance's
// writes — two on disable, one on enable — beside six a careless count accepts:
// revoked, expired, another instance, another area, another company, a read.
func seedKeycloakMandates(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	// The database outlives a run: the rows this test owns are its tools'.
	if _, err := pool.Exec(context.Background(),
		`delete from standing_approvals where tool like 'keycloak.%'`); err != nil {
		t.Fatalf("clean mandates: %v", err)
	}
	if _, err := pool.Exec(context.Background(), `
		insert into standing_approvals
			(grant_id, tool, agent_id, company_id, area_id, daily_cap, reason, status, created_by, created_at, expires_at)
		values
			('kc-g1', 'keycloak.sso.disable_client', 'agt_a', 'acme', 'cx', 5, 'r', 'active', 'usr_ana', now(), now() + interval '1 day'),
			('kc-g2', 'keycloak.sso.disable_client', 'agt_b', 'acme', 'cx', 5, 'r', 'active', 'usr_ana', now(), now() + interval '1 day'),
			('kc-g3', 'keycloak.sso.enable_client',  'agt_a', 'acme', 'cx', 5, 'r', 'active', 'usr_ana', now(), now() + interval '1 day'),
			('kc-x1', 'keycloak.sso.disable_client', 'agt_c', 'acme', 'cx', 5, 'r', 'revoked', 'usr_ana', now(), now() + interval '1 day'),
			('kc-x2', 'keycloak.sso.disable_client', 'agt_d', 'acme', 'cx', 5, 'r', 'active', 'usr_ana', now() - interval '2 days', now() - interval '1 day'),
			('kc-x3', 'keycloak.other.disable_client', 'agt_a', 'acme', 'cx', 5, 'r', 'active', 'usr_ana', now(), now() + interval '1 day'),
			('kc-x4', 'keycloak.sso.disable_client', 'agt_a', 'acme', 'ops', 5, 'r', 'active', 'usr_ana', now(), now() + interval '1 day'),
			('kc-x5', 'keycloak.sso.disable_client', 'agt_a', 'globex', 'lab', 5, 'r', 'active', 'usr_ana', now(), now() + interval '1 day'),
			('kc-x6', 'keycloak.sso.get_client', 'agt_a', 'acme', 'cx', 5, 'r', 'active', 'usr_ana', now(), now() + interval '1 day')`); err != nil {
		t.Fatalf("seed mandates: %v", err)
	}
}

// The audit counts the active mandates that will release each write tool of
// this instance.
func TestWriteConnectorInstance_keycloakDetail_countsActiveMandatesOnEachWriteTool(t *testing.T) {
	instances, pool := sharedFixture(t)
	seedKeycloakMandates(t, pool)
	secret := "kc-secret"
	if err := writeKeycloak(t, instances, keycloakInstance(), &secret); err != nil {
		t.Fatalf("write: %v", err)
	}
	got := lastKeycloakAudit(t, pool).Mandates
	if got["disable_client"] != 2 || got["enable_client"] != 1 || len(got) != 2 {
		t.Fatalf("mandates = %v, want disable_client 2 and enable_client 1", got)
	}
}

// The editor shows, beside the managed list, the count the audit records: the
// same rule, read when the instance is read (NT-021).
func TestKeycloakMandates_readsTheCountTheAuditRecords(t *testing.T) {
	instances, pool := sharedFixture(t)
	seedKeycloakMandates(t, pool)
	secret := "kc-secret"
	if err := writeKeycloak(t, instances, keycloakInstance(), &secret); err != nil {
		t.Fatalf("write: %v", err)
	}
	ctx := context.Background()
	configured, _, err := instances.ConnectorInstanceNamed(ctx, settings.ScopeArea, sharedOrigin, "sso")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	got, err := instances.KeycloakMandates(ctx, configured.Instance)
	if err != nil {
		t.Fatalf("KeycloakMandates: %v", err)
	}
	if want := (admin.KeycloakMandates{DisableClient: 2, EnableClient: 1}); got != want {
		t.Fatalf("mandates = %+v, want %+v", got, want)
	}
}

// Mandates outlive a removed instance and bind by tool id, so a new instance
// under the same name and scope inherits them. The count is read for that
// name and scope before anything is saved, while the decision is still open.
func TestKeycloakMandatesFor_recreatedName_countsTheInheritedMandatesBeforeASave(t *testing.T) {
	instances, pool := sharedFixture(t)
	seedKeycloakMandates(t, pool)
	secret := "kc-secret"
	if err := writeKeycloak(t, instances, keycloakInstance(), &secret); err != nil {
		t.Fatalf("write: %v", err)
	}
	ctx := context.Background()
	if err := instances.RemoveConnectorInstance(ctx, admin.ConnectorRemoval{
		By: "usr_ana", ScopeKind: settings.ScopeArea, Scope: sharedOrigin, Name: "sso",
	}); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, _, err := instances.ConnectorInstanceNamed(ctx, settings.ScopeArea, sharedOrigin, "sso"); !errors.Is(err, admin.ErrConnectorInstanceUnknown) {
		t.Fatalf("the instance is still stored: %v", err)
	}
	got, err := instances.KeycloakMandatesFor(ctx, settings.ScopeArea, sharedOrigin, "sso")
	if err != nil {
		t.Fatalf("KeycloakMandatesFor: %v", err)
	}
	if want := (admin.KeycloakMandates{DisableClient: 2, EnableClient: 1}); got != want {
		t.Fatalf("mandates = %+v, want %+v", got, want)
	}
}

package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

/*
Release 2 of NT-020 writes the areas an instance is shared with. The PUT takes
`sharedWith`: omitted, the stored list is kept; empty, every area is removed.
Only areas of the instance's own company, registered, written as stored, never
its own area and never twice. Removing an area where published agents name the
instance's tools is refused unless the write says it strands them.
*/

var sharedOrigin = domain.Scope{Company: "acme", Area: "cx"}

func sharedFixture(t *testing.T) (*admin.ConnectorInstances, *pgxpool.Pool) {
	t.Helper()
	instances, _, pool := newConnectorInstances(t)
	if _, err := pool.Exec(context.Background(), `
		insert into companies (company_id, name) values ('acme', 'Acme'), ('globex', 'Globex') on conflict do nothing;
		insert into scopes (company_id, area_id, label) values
			('acme', 'cx', 'CX'), ('acme', 'fin', 'Finance'), ('acme', 'ops', 'Ops'),
			('globex', 'lab', 'Lab')
		on conflict do nothing`); err != nil {
		t.Fatalf("register the areas: %v", err)
	}
	return instances, pool
}

func cloudflareInstance() connectortools.Instance {
	return connectortools.Instance{
		Name: "edge", Connector: "cloudflare", Enabled: true,
		Cloudflare: connectortools.CloudflareConfig{
			AccountID:       "0123456789abcdef0123456789abcdef",
			ListID:          "fedcba9876543210fedcba9876543210",
			ProtectedRanges: []string{"203.0.113.0/24"},
		},
	}
}

func areas(ids ...domain.AreaID) *[]domain.AreaID { return &ids }

func writeShared(
	t *testing.T, instances *admin.ConnectorInstances, shared *[]domain.AreaID, strand bool,
) error {
	t.Helper()
	token := "cf-token"
	_, err := instances.WriteConnectorInstance(context.Background(), admin.ConnectorWrite{
		By: "usr_ana", ScopeKind: settings.ScopeArea, Scope: sharedOrigin,
		Instance: cloudflareInstance(), Token: &token, SharedWith: shared, Strand: strand,
	})
	return err
}

func storedShared(t *testing.T, instances *admin.ConnectorInstances) []domain.AreaID {
	t.Helper()
	all, err := instances.ConnectorInstances(context.Background())
	if err != nil {
		t.Fatalf("ConnectorInstances: %v", err)
	}
	for _, instance := range all {
		if instance.Name == "edge" {
			return instance.SharedWith
		}
	}
	t.Fatal("the instance is not stored")
	return nil
}

func TestWriteConnectorInstance_sharedWith_omittedKeeps_emptyRemoves(t *testing.T) {
	instances, _ := sharedFixture(t)

	if err := writeShared(t, instances, areas("fin", "ops"), false); err != nil {
		t.Fatalf("share: %v", err)
	}
	if got := storedShared(t, instances); !slices.Equal(got, []domain.AreaID{"fin", "ops"}) {
		t.Fatalf("stored = %v, want fin and ops", got)
	}
	if err := writeShared(t, instances, nil, false); err != nil {
		t.Fatalf("write without the list: %v", err)
	}
	if got := storedShared(t, instances); !slices.Equal(got, []domain.AreaID{"fin", "ops"}) {
		t.Fatalf("stored = %v, want the list kept when omitted", got)
	}
	if err := writeShared(t, instances, areas(), false); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if got := storedShared(t, instances); len(got) != 0 {
		t.Fatalf("stored = %v, want every area removed by an empty list", got)
	}
}

func TestWriteConnectorInstance_sharedWith_trailRecordsAddedAndRemoved(t *testing.T) {
	instances, pool := sharedFixture(t)
	if err := writeShared(t, instances, areas("fin"), false); err != nil {
		t.Fatalf("share: %v", err)
	}
	if err := writeShared(t, instances, areas("ops"), true); err != nil {
		t.Fatalf("swap: %v", err)
	}

	var raw []byte
	if err := pool.QueryRow(context.Background(), `select detail from admin_events
		where target = 'edge' and action = 'connector_instance.configured'
		order by event_id desc limit 1`).Scan(&raw); err != nil {
		t.Fatalf("read the trail: %v", err)
	}
	var detail struct {
		SharedAdded   []string `json:"sharedAdded"`
		SharedRemoved []string `json:"sharedRemoved"`
	}
	if err := json.Unmarshal(raw, &detail); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	if !slices.Equal(detail.SharedAdded, []string{"ops"}) || !slices.Equal(detail.SharedRemoved, []string{"fin"}) {
		t.Errorf("trail = %s, want ops added and fin removed", raw)
	}
}

func TestWriteConnectorInstance_sharedWith_refusesWhatCannotBeShared(t *testing.T) {
	for name, shared := range map[string][]domain.AreaID{
		"its own area":                {"cx"},
		"an area twice":               {"fin", "fin"},
		"an area not written as kept": {"Fin"},
		"an area nobody registered":   {"legal"},
		"another company's area":      {"lab"},
		"an empty entry":              {""},
	} {
		t.Run(name, func(t *testing.T) {
			instances, _ := sharedFixture(t)
			if err := writeShared(t, instances, &shared, false); err == nil {
				t.Fatalf("sharedWith %v was accepted", shared)
			}
			all, err := instances.ConnectorInstances(context.Background())
			if err != nil || len(all) != 0 {
				t.Errorf("stored = %+v, %v; want nothing written", all, err)
			}
		})
	}
}

func TestWriteConnectorInstance_sharedWith_refusedOutsideAnAreaAndOnAVault(t *testing.T) {
	instances, _ := sharedFixture(t)
	token := "t"
	for name, w := range map[string]admin.ConnectorWrite{
		"a Vault": {
			ScopeKind: settings.ScopeArea, Scope: sharedOrigin, Instance: vaultInstance("vlt", true),
		},
		"an instance stored at the company": {
			ScopeKind: settings.ScopeCompany, Scope: domain.Scope{Company: "acme"}, Instance: cloudflareInstance(),
		},
	} {
		w.By, w.Token, w.SharedWith = "usr_ana", &token, areas("fin")
		if _, err := instances.WriteConnectorInstance(context.Background(), w); err == nil {
			t.Errorf("%s was shared", name)
		}
	}
}

func TestWriteConnectorInstance_removingAnArea_refusedWhileItsAgentsNameTheTools(t *testing.T) {
	instances, pool := sharedFixture(t)
	if err := writeShared(t, instances, areas("fin", "ops"), false); err != nil {
		t.Fatalf("share: %v", err)
	}
	inFin := plantAgent(t, pool, "acme", "fin", "cloudflare.edge.block_ip")
	plantAgent(t, pool, "acme", "cx", "cloudflare.edge.block_ip") // the origin keeps it
	plantAgent(t, pool, "acme", "fin", "cloudflare.other.block_ip")

	err := writeShared(t, instances, areas("ops"), false)
	var stranded *admin.MoveStrandsAgents
	if !errors.As(err, &stranded) {
		t.Fatalf("err = %v, want the agents it strands", err)
	}
	if len(stranded.Agents) != 1 || stranded.Agents[0].Agent != inFin {
		t.Fatalf("stranded = %+v, want %s alone", stranded.Agents, inFin)
	}
	if got := storedShared(t, instances); !slices.Equal(got, []domain.AreaID{"fin", "ops"}) {
		t.Fatalf("stored = %v, want nothing written on a refusal", got)
	}

	if err := writeShared(t, instances, areas("ops"), true); err != nil {
		t.Fatalf("remove with strand: %v", err)
	}
	if got := storedShared(t, instances); !slices.Equal(got, []domain.AreaID{"ops"}) {
		t.Fatalf("stored = %v, want fin removed", got)
	}
}

// The PUT may change the connector under the same name. An agent of a removed
// area names the stored connector's tools, and is found by those.
func TestWriteConnectorInstance_removingAnArea_findsAgentsByTheStoredConnector(t *testing.T) {
	instances, pool := sharedFixture(t)
	if err := writeShared(t, instances, areas("fin"), false); err != nil {
		t.Fatalf("share: %v", err)
	}
	inFin := plantAgent(t, pool, "acme", "fin", "cloudflare.edge.block_ip")

	token := "es-password"
	_, err := instances.WriteConnectorInstance(context.Background(), admin.ConnectorWrite{
		By: "usr_ana", ScopeKind: settings.ScopeArea, Scope: sharedOrigin, Token: &token,
		Instance: connectortools.Instance{
			Name: "edge", Connector: "elasticsearch", Enabled: true,
			Elasticsearch: connectortools.ElasticsearchConfig{
				BaseURL: "http://search.internal:9200", Username: "reader", Index: "logs-*",
			},
		},
		SharedWith: areas(),
	})
	var stranded *admin.MoveStrandsAgents
	if !errors.As(err, &stranded) || len(stranded.Agents) != 1 || stranded.Agents[0].Agent != inFin {
		t.Fatalf("err = %v, want %s, which names the stored connector's tools", err, inFin)
	}
}

// Only a non-empty list is refused where nothing is shared: an empty one asks
// for what is already true.
func TestWriteConnectorInstance_anEmptyList_isAcceptedOnAVaultAndAtTheCompany(t *testing.T) {
	instances, _ := sharedFixture(t)
	token := "t"
	for name, w := range map[string]admin.ConnectorWrite{
		"a Vault": {ScopeKind: settings.ScopeArea, Scope: sharedOrigin, Instance: vaultInstance("vlt", true)},
		"an instance stored at the company": {
			ScopeKind: settings.ScopeCompany, Scope: domain.Scope{Company: "acme"}, Instance: cloudflareInstance(),
		},
		"an instance stored at the installation": {
			ScopeKind: settings.ScopeInstallation, Instance: func() connectortools.Instance {
				i := cloudflareInstance()
				i.Name = "edge-global"
				return i
			}(),
		},
	} {
		w.By, w.Token, w.SharedWith = "usr_ana", &token, areas()
		if _, err := instances.WriteConnectorInstance(context.Background(), w); err != nil {
			t.Errorf("%s with an empty list: %v", name, err)
		}
	}
}

// The list a write keeps is judged as the list it sends. Changing a shared
// instance into a Vault with the list omitted would store it on the Vault, out
// of sight, to come back if the connector changed again.
func TestWriteConnectorInstance_becomingAVault_refusedWhileTheKeptListIsNotEmpty(t *testing.T) {
	instances, pool := sharedFixture(t)
	if err := writeShared(t, instances, areas("fin"), false); err != nil {
		t.Fatalf("share: %v", err)
	}
	var before string
	if err := pool.QueryRow(context.Background(),
		`select value::text from settings where kind = 'connector_instance' and name = 'edge'`).Scan(&before); err != nil {
		t.Fatalf("read the row: %v", err)
	}
	token := "vault-token"
	becomeVault := func(shared *[]domain.AreaID) error {
		vault := vaultInstance("edge", true)
		_, err := instances.WriteConnectorInstance(context.Background(), admin.ConnectorWrite{
			By: "usr_ana", ScopeKind: settings.ScopeArea, Scope: sharedOrigin,
			Instance: vault, Token: &token, SharedWith: shared,
		})
		return err
	}

	if err := becomeVault(nil); err == nil {
		t.Fatal("a Vault was stored with the list it kept")
	}
	var after string
	if err := pool.QueryRow(context.Background(),
		`select value::text from settings where kind = 'connector_instance' and name = 'edge'`).Scan(&after); err != nil {
		t.Fatalf("read the row: %v", err)
	}
	if after != before {
		t.Fatalf("row = %s, want it untouched: %s", after, before)
	}
	if err := becomeVault(areas()); err != nil {
		t.Fatalf("becoming a Vault with an empty list: %v", err)
	}
	if got := storedShared(t, instances); len(got) != 0 {
		t.Errorf("stored = %v, want none", got)
	}
}

// An unsettled attempt made from an area is settled by resolving the instance
// from that area. Removing the area would leave it unresolvable, so the write
// is refused, strand or not, until it settles (NT-020, release 3).
func TestWriteConnectorInstance_removingAnArea_refusedWhileItsAttemptsAreUnsettled(t *testing.T) {
	instances, pool := sharedFixture(t)
	if err := writeShared(t, instances, areas("fin", "ops"), false); err != nil {
		t.Fatalf("share: %v", err)
	}
	plantUnsettledAttempt(t, pool, "edge", "acme", "ops")
	plantUnsettledAttempt(t, pool, "edge", "acme", "fin")
	if _, err := pool.Exec(context.Background(),
		`update governed_external_attempts set settled = true, status = 'confirmed', result_ref = 'r',
		 result_digest = 'd', outcome_code = 'accepted', next_check_at = null
		 where idem_key = 'shared-write-edge-fin'`); err != nil {
		t.Fatalf("settle fin's attempt: %v", err)
	}

	if err := writeShared(t, instances, areas("ops"), true); err != nil {
		t.Fatalf("removing an area whose attempts are settled: %v", err)
	}
	err := writeShared(t, instances, areas(), true)
	var unsettled *admin.UnsettledAttempts
	if !errors.As(err, &unsettled) || unsettled.Count != 1 {
		t.Fatalf("err = %v, want one unsettled attempt", err)
	}
	if got := storedShared(t, instances); !slices.Equal(got, []domain.AreaID{"ops"}) {
		t.Fatalf("stored = %v, want ops kept", got)
	}
}

// plantUnsettledAttempt writes an attempt row alone: its ticket revision is
// beside the point, so the foreign key is not checked for this one insert.
func plantUnsettledAttempt(t *testing.T, pool *pgxpool.Pool, instance, company, area string) {
	t.Helper()
	ctx := context.Background()
	idem := "shared-write-" + instance + "-" + area
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `set local session_replication_role = replica`); err != nil {
		t.Fatalf("skip the foreign key: %v", err)
	}
	if _, err := tx.Exec(ctx, `
		insert into governed_external_attempts (
			idem_key, attempt_kind, ticket_key, revision, run_id, approval_at_seq, call_seq,
			instance_name, company_id, area_id, contract_digest, snapshot_ref, snapshot_digest,
			target_id, decided_by, next_check_at, deadline_at, created_at, updated_at
		) values ($1, 'gravitee.accept_subscription', $1, 1, 'run_x', 1, 1, $2, $3, $4,
			'c', 's', 'd', 'checkout-api', 'usr_ana', now(), now() + interval '1 day', now(), now())`,
		idem, instance, company, area); err != nil {
		t.Fatalf("plant attempt: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(ctx, `delete from governed_external_attempts where idem_key = $1`, idem); err != nil {
			t.Errorf("remove attempt: %v", err)
		}
	})
}

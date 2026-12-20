package httpapi

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/testdb"
	"github.com/fuseone/agents/internal/vault"
)

// The PUT writes the areas an instance is shared with (NT-020): omitted keeps
// what is stored, empty removes every area, and strand travels with them.
func TestPutConnectorInstance_sharedWith_reachesTheWriteAsSent(t *testing.T) {
	t.Parallel()
	for name, one := range map[string]struct {
		sent   *[]string
		strand *bool
		want   *[]domain.AreaID
	}{
		"omitted":   {nil, nil, nil},
		"empty":     {&[]string{}, nil, &[]domain.AreaID{}},
		"two areas": {&[]string{"fin", "ops"}, ptr(true), &[]domain.AreaID{"fin", "ops"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			spy := &connectorInstanceSpy{}
			resp, err := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy).
				PutConnectorInstance(as(domain.RoleCurator), sharedPut(one.sent, one.strand))
			if err != nil {
				t.Fatalf("PutConnectorInstance: %v", err)
			}
			if _, ok := resp.(openapi.PutConnectorInstance204Response); !ok {
				t.Fatalf("response = %T, want 204", resp)
			}
			if (spy.putShared == nil) != (one.want == nil) ||
				(one.want != nil && !slices.Equal(*spy.putShared, *one.want)) {
				t.Errorf("sharedWith = %v, want %v", spy.putShared, one.want)
			}
			if spy.putStrand != (one.strand != nil && *one.strand) {
				t.Errorf("strand = %v, want %v", spy.putStrand, one.strand)
			}
		})
	}
}

func TestPutConnectorInstance_strandingAgents_answers409ListingThem(t *testing.T) {
	t.Parallel()
	spy := &connectorInstanceSpy{writeErr: &admin.MoveStrandsAgents{Agents: []admin.StrandedAgent{
		{Agent: "agt_fin", Scope: domain.Scope{Company: "acme", Area: "fin"}},
	}}}
	resp, err := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy).
		PutConnectorInstance(as(domain.RoleCurator), sharedPut(&[]string{}, nil))
	if err != nil {
		t.Fatalf("PutConnectorInstance: %v", err)
	}
	conflict, ok := resp.(openapi.PutConnectorInstance409ApplicationProblemPlusJSONResponse)
	if !ok {
		t.Fatalf("response = %T, want 409", resp)
	}
	if conflict.Type == nil || *conflict.Type != string(CodeMoveStrandsAgents) {
		t.Errorf("type = %v, want %s", conflict.Type, CodeMoveStrandsAgents)
	}
	if agents := deref(conflict.Agents); len(agents) != 1 || agents[0].AgentId != "agt_fin" || agents[0].Area != "fin" {
		t.Errorf("agents = %+v, want agt_fin at acme/fin", agents)
	}
}

func TestGetConnectorInstance_answersTheAreasItIsSharedWith(t *testing.T) {
	t.Parallel()
	cxScope := domain.Scope{Company: "acme", Area: "cx"}
	spy := &connectorInstanceSpy{items: []connectortools.ConfiguredInstance{{
		Instance: connectortools.Instance{
			Name: "edge", Connector: "cloudflare", Enabled: true, Scope: cxScope,
			SharedWith: []domain.AreaID{"fin"},
		},
		ScopeKind: settings.ScopeArea,
	}}}
	resp, err := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy).
		GetConnectorInstance(as(domain.RoleCurator), openapi.GetConnectorInstanceRequestObject{
			Name: "edge",
			Params: openapi.GetConnectorInstanceParams{
				ScopeKind: openapi.ConnectorScopeKindArea, Company: ptr("acme"), Area: ptr("cx"),
			},
		})
	if err != nil {
		t.Fatalf("GetConnectorInstance: %v", err)
	}
	body, ok := resp.(openapi.GetConnectorInstance200JSONResponse)
	if !ok {
		t.Fatalf("response = %T, want 200", resp)
	}
	if got := deref(body.Body.SharedWith); !slices.Equal(got, []string{"fin"}) {
		t.Errorf("sharedWith = %v, want fin", got)
	}
}

func sharedPut(shared *[]string, strand *bool) openapi.PutConnectorInstanceRequestObject {
	return openapi.PutConnectorInstanceRequestObject{
		Name: "edge",
		Body: &openapi.PutConnectorInstanceJSONRequestBody{
			Connector: "cloudflare", ScopeKind: openapi.ConnectorScopeKindArea,
			Company: ptr("acme"), Area: ptr("cx"), Token: ptr("cf-token"),
			Cloudflare: &openapi.ConnectorCloudflareConfig{
				AccountId:       "0123456789abcdef0123456789abcdef",
				ListId:          "fedcba9876543210fedcba9876543210",
				ProtectedRanges: &[]string{"203.0.113.0/24"},
			},
			SharedWith: shared, Strand: strand,
		},
	}
}

/*
Journeyed from the handler to the database through the real admin store: the
list is written, read back, refused while an agent of a removed area names
the tools, and removed when the write strands it.
*/
func TestPutConnectorInstance_sharedWith_journeyThroughTheStore(t *testing.T) {
	pool := testdb.Isolated(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `
		insert into companies (company_id, name) values ('acme', 'Acme') on conflict do nothing;
		insert into scopes (company_id, area_id, label) values ('acme', 'cx', 'CX'), ('acme', 'fin', 'Finance')
		on conflict do nothing`); err != nil {
		t.Fatalf("register the areas: %v", err)
	}
	v, err := vault.New(make([]byte, 32), "test")
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	server := NewServer(ledger.NewMemory(), "test").
		WithConnectorInstances(admin.NewConnectorInstances(pool, settings.NewStore(pool, v)))
	put := func(shared []string, strand bool) openapi.PutConnectorInstanceResponseObject {
		t.Helper()
		resp, err := server.PutConnectorInstance(as(domain.RoleCurator), sharedPut(&shared, &strand))
		if err != nil {
			t.Fatalf("PutConnectorInstance: %v", err)
		}
		return resp
	}

	if resp := put([]string{"fin"}, false); !is204(resp) {
		t.Fatalf("share = %T %+v, want 204", resp, resp)
	}
	if got := sharedAt(t, server); !slices.Equal(got, []string{"fin"}) {
		t.Fatalf("read back = %v, want fin", got)
	}
	plantNamingAgent(t, pool, "fin", "cloudflare.edge.block_ip")
	if _, ok := put([]string{}, false).(openapi.PutConnectorInstance409ApplicationProblemPlusJSONResponse); !ok {
		t.Fatal("removing fin was not refused while its agent names the tools")
	}
	if resp := put([]string{}, true); !is204(resp) {
		t.Fatalf("strand = %T, want 204", resp)
	}
	if got := sharedAt(t, server); len(got) != 0 {
		t.Fatalf("read back = %v, want none", got)
	}
}

func is204(resp openapi.PutConnectorInstanceResponseObject) bool {
	_, ok := resp.(openapi.PutConnectorInstance204Response)
	return ok
}

func sharedAt(t *testing.T, server *Server) []string {
	t.Helper()
	resp, err := server.GetConnectorInstance(as(domain.RoleCurator), openapi.GetConnectorInstanceRequestObject{
		Name: "edge",
		Params: openapi.GetConnectorInstanceParams{
			ScopeKind: openapi.ConnectorScopeKindArea, Company: ptr("acme"), Area: ptr("cx"),
		},
	})
	if err != nil {
		t.Fatalf("GetConnectorInstance: %v", err)
	}
	body, ok := resp.(openapi.GetConnectorInstance200JSONResponse)
	if !ok {
		t.Fatalf("read = %T, want 200", resp)
	}
	return deref(body.Body.SharedWith)
}

func plantNamingAgent(t *testing.T, pool *pgxpool.Pool, area, tool string) {
	t.Helper()
	const digest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if _, err := pool.Exec(context.Background(), `
		insert into agent_version_digests (agent_id, version_id, digest) values ('agt_shared', 'v1', $1)`,
		digest); err != nil {
		t.Fatalf("claim the version: %v", err)
	}
	if _, err := pool.Exec(context.Background(), `
		insert into agent_specs (
			agent_id, version_id, company_id, area_id, name,
			provider, model, effort, tools, budget, triggers,
			instructions, source, published_by, emits, steps,
			memory_learning, approvals, digest
		) values ('agt_shared', 'v1', 'acme', $1, 'Shared tools',
			'openai', 'test-model', '', array[$2], '{}'::jsonb, '[]'::jsonb,
			'', 'shared.agent.md', 'worker', '[]'::jsonb,
			'[]'::jsonb, '{"mode":"off"}'::jsonb, '{}'::jsonb, $3)`,
		area, tool, digest); err != nil {
		t.Fatalf("plant agent: %v", err)
	}
}

/*
The console changes the areas by sending back the detail it read, with the
list (NT-020). That holds only if the detail, round-tripped through JSON as a
browser does, is a PUT body the store reads as unchanged: for every connector
the dialog offers, with its own token or bound to a Vault, the revision does
not move.
*/
func TestPutConnectorInstance_theDetailSentBack_isUnchanged(t *testing.T) {
	pool := testdb.Isolated(t)
	v, err := vault.New(make([]byte, 32), "test")
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	server := NewServer(ledger.NewMemory(), "test").
		WithConnectorInstances(admin.NewConnectorInstances(pool, settings.NewStore(pool, v)))
	at := func(body openapi.PutConnectorInstanceJSONRequestBody) openapi.PutConnectorInstanceJSONRequestBody {
		body.ScopeKind, body.Company, body.Area = openapi.ConnectorScopeKindArea, ptr("acme"), ptr("cx")
		return body
	}
	// In order: the Gravitee instance is bound to the Vault before it.
	for _, one := range []struct {
		name string
		body openapi.PutConnectorInstanceJSONRequestBody
	}{
		{"secrets", at(openapi.PutConnectorInstanceJSONRequestBody{
			Connector: "vault", Token: ptr("vault-token"),
			Vault: &openapi.ConnectorVaultConfig{
				Address: "https://vault.example", Mount: "secret",
				AllowedPathPrefixes: []string{"integrations"},
			},
		})},
		{"edge", *sharedPut(nil, nil).Body},
		{"apim", at(openapi.PutConnectorInstanceJSONRequestBody{Connector: "gravitee", Gravitee: graviteeBody()})},
		{"orders", at(openapi.PutConnectorInstanceJSONRequestBody{Connector: "sql", Sql: sqlBoundTo("secrets")})},
		{"logs", at(openapi.PutConnectorInstanceJSONRequestBody{
			Connector: "elasticsearch", Token: ptr("es-password"),
			Elasticsearch: &openapi.ConnectorElasticsearchConfig{
				BaseUrl: "http://search.internal:9200", Username: "reader",
				Index: "logs-*", PathField: ptr("url.path"), MaxWindowDays: ptr(14),
			},
		})},
		{"events", at(openapi.PutConnectorInstanceJSONRequestBody{
			Connector: "evidence", Token: ptr("evidence-token"), Evidence: evidenceAPIConfig(t),
		})},
	} {
		if resp, err := server.PutConnectorInstance(as(domain.RoleCurator),
			openapi.PutConnectorInstanceRequestObject{Name: one.name, Body: &one.body}); err != nil || !is204(resp) {
			t.Fatalf("create %s = %T %+v, %v", one.name, resp, resp, err)
		}
	}

	for _, name := range []string{"edge", "apim", "orders", "logs", "events"} {
		read, err := server.GetConnectorInstance(as(domain.RoleCurator), openapi.GetConnectorInstanceRequestObject{
			Name:   name,
			Params: openapi.GetConnectorInstanceParams{ScopeKind: openapi.ConnectorScopeKindArea, Company: ptr("acme"), Area: ptr("cx")},
		})
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		detail := read.(openapi.GetConnectorInstance200JSONResponse)
		raw, err := json.Marshal(detail.Body)
		if err != nil {
			t.Fatal(err)
		}
		var back openapi.PutConnectorInstanceJSONRequestBody
		if err := json.Unmarshal(raw, &back); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
		back.SharedWith = &[]string{}
		resp, err := server.PutConnectorInstance(as(domain.RoleCurator), openapi.PutConnectorInstanceRequestObject{
			Name: name, Body: &back, Params: openapi.PutConnectorInstanceParams{IfMatch: ptr(openapi.IfMatch(detail.Headers.ETag))},
		})
		if err != nil {
			t.Fatalf("send %s back: %v", name, err)
		}
		written, ok := resp.(openapi.PutConnectorInstance204Response)
		if !ok {
			t.Fatalf("send %s back = %T %+v, want 204", name, resp, resp)
		}
		if written.Headers.ETag != detail.Headers.ETag {
			t.Errorf("%s: revision moved from %s to %s: the detail is not what is stored", name, detail.Headers.ETag, written.Headers.ETag)
		}
	}
}

func sqlBoundTo(vault string) *openapi.ConnectorSQLInput {
	body := sqlBody()
	body.CredentialSource.VaultInstance = vault
	return body
}

func TestPutConnectorInstance_unsettledAttempts_answers409CountingThem(t *testing.T) {
	t.Parallel()
	spy := &connectorInstanceSpy{writeErr: &admin.UnsettledAttempts{Count: 2}}
	resp, err := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy).
		PutConnectorInstance(as(domain.RoleCurator), sharedPut(&[]string{}, ptr(true)))
	if err != nil {
		t.Fatalf("PutConnectorInstance: %v", err)
	}
	conflict, ok := resp.(openapi.PutConnectorInstance409ApplicationProblemPlusJSONResponse)
	if !ok {
		t.Fatalf("response = %T, want 409", resp)
	}
	if conflict.Type == nil || *conflict.Type != string(CodeUnsettledAttempts) || deref(conflict.Attempts) != 2 {
		t.Errorf("conflict = %+v, want %s counting 2", conflict, CodeUnsettledAttempts)
	}
}

// The listing says which areas an instance is shared with, so the console can
// show it under an area it reaches through sharing (NT-020) — but only the
// areas the reader configures: a curator of one area learns nothing of the
// siblings it is also shared with.
func TestListConnectorInstances_sharedWith_onlyTheAreasTheReaderConfigures(t *testing.T) {
	t.Parallel()
	spy := &connectorInstanceSpy{items: []connectortools.ConfiguredInstance{{
		Instance: connectortools.Instance{
			Name: "logs", Connector: "elasticsearch", Enabled: true,
			Scope: domain.Scope{Company: "acme", Area: "cx"}, SharedWith: []domain.AreaID{"fin", "ops"},
		},
		ScopeKind: settings.ScopeArea,
	}}}
	server := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy)
	curatorOf := func(scope domain.Scope) context.Context {
		return auth.WithPrincipal(context.Background(), domain.Principal{
			ID: "usr", Kind: domain.PrincipalUser,
			Grants: []domain.Grant{{Scope: scope, Role: domain.RoleCurator}},
		})
	}
	for name, tc := range map[string]struct {
		ctx  context.Context
		want []string
	}{
		"a curator of fin":  {curatorOf(domain.Scope{Company: "acme", Area: "fin"}), []string{"fin"}},
		"a curator of acme": {curatorOf(domain.Scope{Company: "acme"}), []string{"fin", "ops"}},
		"the platform":      {as(domain.RoleCurator), []string{"fin", "ops"}},
	} {
		resp, err := server.ListConnectorInstances(tc.ctx, openapi.ListConnectorInstancesRequestObject{})
		if err != nil {
			t.Fatalf("%s: ListConnectorInstances: %v", name, err)
		}
		items := resp.(openapi.ListConnectorInstances200JSONResponse).Items
		if len(items) != 1 {
			t.Fatalf("%s: listed %d instances, want 1", name, len(items))
		}
		if got := deref(items[0].SharedWith); !slices.Equal(got, tc.want) {
			t.Errorf("%s: sharedWith = %v, want %v", name, got, tc.want)
		}
	}
}

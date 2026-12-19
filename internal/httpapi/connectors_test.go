package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/settings"
)

type connectorInstanceSpy struct {
	items      []connectortools.ConfiguredInstance
	listCalls  int
	putBy      domain.UserID
	putKind    settings.ScopeKind
	putScope   domain.Scope
	put        connectortools.Instance
	putToken   *string
	clearToken bool
	putShared  *[]domain.AreaID
	putStrand  bool
	writeErr   error
	moved      admin.ConnectorMove
	moveErr    error
	deleted    string
	mandates   admin.KeycloakMandates
	counted    []string
	previewed  []string
}

// KeycloakMandatesFor answers the seeded count for a name not stored yet.
func (s *connectorInstanceSpy) KeycloakMandatesFor(
	_ context.Context, kind settings.ScopeKind, scope domain.Scope, name string,
) (admin.KeycloakMandates, error) {
	s.previewed = append(s.previewed, string(kind)+"/"+string(scope.Company)+"/"+string(scope.Area)+"/"+name)
	return s.mandates, nil
}

// KeycloakMandates answers the seeded count and remembers whose it read.
func (s *connectorInstanceSpy) KeycloakMandates(
	_ context.Context, instance connectortools.Instance,
) (admin.KeycloakMandates, error) {
	s.counted = append(s.counted, instance.Name)
	return s.mandates, nil
}

func (s *connectorInstanceSpy) MoveConnectorInstance(_ context.Context, m admin.ConnectorMove) (domain.Revision, error) {
	if s.moveErr != nil {
		return "", s.moveErr
	}
	s.moved = m
	return fakeRevision, nil
}

func (s *connectorInstanceSpy) ConnectorInstances(context.Context) ([]connectortools.ConfiguredInstance, error) {
	s.listCalls++
	return s.items, nil
}

// ConnectorInstanceNamed finds an instance the way the store keys one: by name, scope kind
// and the scope that kind names.
func (s *connectorInstanceSpy) ConnectorInstanceNamed(
	_ context.Context, kind settings.ScopeKind, scope domain.Scope, name string,
) (connectortools.ConfiguredInstance, domain.Revision, error) {
	s.listCalls++
	for _, item := range s.items {
		if item.Name == name && item.ScopeKind == kind && item.Scope == scope {
			return item, fakeRevision, nil
		}
	}
	return connectortools.ConfiguredInstance{}, "", admin.ErrConnectorInstanceUnknown
}

func (s *connectorInstanceSpy) WriteConnectorInstance(_ context.Context, w admin.ConnectorWrite) (domain.Revision, error) {
	s.putBy, s.putKind, s.putScope = w.By, w.ScopeKind, w.Scope
	s.put, s.putToken, s.clearToken = w.Instance, w.Token, w.ClearToken
	s.putShared, s.putStrand = w.SharedWith, w.Strand
	if s.writeErr != nil {
		return "", s.writeErr
	}
	return fakeRevision, nil
}

func (s *connectorInstanceSpy) RemoveConnectorInstance(_ context.Context, r admin.ConnectorRemoval) error {
	s.putBy, s.putKind, s.putScope, s.deleted = r.By, r.ScopeKind, r.Scope, r.Name
	return nil
}

func TestListConnectorInstances_reportsTokenPresenceNotTokenMaterial(t *testing.T) {
	t.Parallel()

	spy := &connectorInstanceSpy{items: []connectortools.ConfiguredInstance{{
		Instance: connectortools.Instance{
			Name: "prod", Connector: "vault", Enabled: true,
			Scope: domain.Scope{Company: "acme", Area: "platform"},
			Vault: connectortools.VaultConfig{
				Address: "https://vault.example", Mount: "secret",
				AllowedPathPrefixes: []string{"certs"},
			},
		},
		ScopeKind: settings.ScopeArea, HasToken: true, UpdatedBy: "usr_ana",
	}}}
	resp, err := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy).
		ListConnectorInstances(as(domain.RoleCurator), openapi.ListConnectorInstancesRequestObject{})
	if err != nil {
		t.Fatalf("ListConnectorInstances: %v", err)
	}
	body := resp.(openapi.ListConnectorInstances200JSONResponse)
	if len(body.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(body.Items))
	}
	item := body.Items[0]
	if !item.HasToken || item.Vault == nil || item.Vault.Address != "https://vault.example" {
		t.Fatalf("item = %+v, want non-secret config and token presence", item)
	}
}

func TestPutConnectorInstance_mapsScopeAndTokenPatch(t *testing.T) {
	t.Parallel()

	spy := &connectorInstanceSpy{}
	token := "vault-token"
	resp, err := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy).
		PutConnectorInstance(as(domain.RoleCurator), openapi.PutConnectorInstanceRequestObject{
			Name: "prod",
			Body: &openapi.PutConnectorInstanceJSONRequestBody{
				Connector: "vault", ScopeKind: openapi.ConnectorScopeKindArea,
				Company: ptr("acme"), Area: ptr("platform"), Token: &token,
				Vault: &openapi.ConnectorVaultConfig{
					Address: "https://vault.example", Mount: "secret",
					AllowedPathPrefixes: []string{"certs"},
				},
			},
		})
	if err != nil {
		t.Fatalf("PutConnectorInstance: %v", err)
	}
	if _, ok := resp.(openapi.PutConnectorInstance204Response); !ok {
		t.Fatalf("response = %T, want 204", resp)
	}
	if spy.putBy != "usr_ana" || spy.putKind != settings.ScopeArea ||
		spy.putScope != (domain.Scope{Company: "acme", Area: "platform"}) {
		t.Fatalf("put by=%s kind=%s scope=%s", spy.putBy, spy.putKind, spy.putScope)
	}
	if spy.put.Name != "prod" || spy.put.Connector != "vault" ||
		spy.putToken == nil || *spy.putToken != token {
		t.Fatalf("put = %+v token=%v", spy.put, spy.putToken)
	}
}

func TestDeleteConnectorInstance_requiresTheConfiguredScopeKey(t *testing.T) {
	t.Parallel()

	spy := &connectorInstanceSpy{}
	resp, err := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy).
		DeleteConnectorInstance(as(domain.RoleCurator), openapi.DeleteConnectorInstanceRequestObject{
			Name: "prod",
			Params: openapi.DeleteConnectorInstanceParams{
				ScopeKind: openapi.ConnectorScopeKindCompany, Company: ptr("acme"),
			},
		})
	if err != nil {
		t.Fatalf("DeleteConnectorInstance: %v", err)
	}
	if _, ok := resp.(openapi.DeleteConnectorInstance204Response); !ok {
		t.Fatalf("response = %T, want 204", resp)
	}
	if spy.deleted != "prod" || spy.putKind != settings.ScopeCompany ||
		spy.putScope != (domain.Scope{Company: "acme"}) {
		t.Fatalf("deleted=%s kind=%s scope=%s", spy.deleted, spy.putKind, spy.putScope)
	}
}

func sqlBody() *openapi.ConnectorSQLInput {
	return &openapi.ConnectorSQLInput{
		Driver: openapi.ConnectorSQLInputDriverPostgres,
		Host:   "db.internal", Port: 5432, Database: "appx",
		CredentialSource: openapi.ConnectorCredentialSource{
			Kind: openapi.VaultDatabaseRole, VaultInstance: "prod",
			Mount: "database", Role: "app-x-readonly",
		},
		Templates: []openapi.ConnectorSQLTemplate{{
			Id: "orders_by_customer", Sql: "select id from orders where customer_id = $1",
			Parameters: []openapi.ConnectorSQLParameter{
				{Name: "customer_id", Type: openapi.Text},
			},
			TimeoutSeconds: 10, MaxRows: 200, MaxBytes: 65536,
		}},
	}
}

/*
What the API accepts is what the validator requires.

The driver and the templates became required in the same commit that added
them to the domain, and the contract did not carry either — so every SQL
configuration sent to this endpoint was refused for a field the caller had no
way to send. Nothing caught it because no test crossed the boundary.
*/
func TestPutConnectorInstance_carriesTheDriverAndTheRegisteredTemplates(t *testing.T) {
	t.Parallel()

	spy := &connectorInstanceSpy{}
	resp, err := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy).
		PutConnectorInstance(as(domain.RoleCurator), openapi.PutConnectorInstanceRequestObject{
			Name: "app-x",
			Body: &openapi.PutConnectorInstanceJSONRequestBody{
				Connector: "sql", ScopeKind: openapi.ConnectorScopeKindArea,
				Company: ptr("acme"), Area: ptr("platform"), Sql: sqlBody(),
			},
		})
	if err != nil {
		t.Fatalf("PutConnectorInstance: %v", err)
	}
	if _, ok := resp.(openapi.PutConnectorInstance204Response); !ok {
		t.Fatalf("response = %T, want 204", resp)
	}
	stored := spy.put.SQL
	if stored.Driver != connectortools.SQLDriverPostgres {
		t.Fatalf("driver = %q, want postgres", stored.Driver)
	}
	if len(stored.Templates) != 1 || stored.Templates[0].ID != "orders_by_customer" ||
		stored.Templates[0].MaxRows != 200 {
		t.Fatalf("templates = %+v, want the registered query", stored.Templates)
	}
	if len(stored.Templates[0].Parameters) != 1 ||
		stored.Templates[0].Parameters[0].Type != connectortools.SQLParamText {
		t.Fatalf("parameters = %+v, want the declared type", stored.Templates[0].Parameters)
	}
}

/*
Listing reports what a template is, never what it says, and not a digest of it
either.

Listing connector instances needs only tool:read, and a registered query names
the tables, columns and filters of a customer database. A digest does not hide
one: queries are low-entropy and an attacker guesses offline until a hash
matches, which discloses the same thing more slowly. Reading the text back
belongs to a detailed read restricted to configurers.
*/
func TestListConnectorInstances_publishesNeitherTheQueryNorADigestOfIt(t *testing.T) {
	t.Parallel()

	const query = "select id from orders where customer_id = $1"
	spy := &connectorInstanceSpy{items: []connectortools.ConfiguredInstance{{
		Instance: connectortools.Instance{
			Name: "app-x", Connector: "sql", Enabled: true,
			Scope: domain.Scope{Company: "acme", Area: "platform"},
			SQL: connectortools.SQLConfig{
				Driver: connectortools.SQLDriverPostgres,
				Host:   "db.internal", Port: 5432, Database: "appx",
				Templates: []connectortools.SQLTemplate{{
					ID: "orders_by_customer", SQL: query,
					Parameters:     []connectortools.SQLParameter{{Name: "customer_id", Type: connectortools.SQLParamText}},
					TimeoutSeconds: 10, MaxRows: 200, MaxBytes: 65536,
				}},
			},
		},
		ScopeKind: settings.ScopeArea,
	}}}
	resp, err := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy).
		ListConnectorInstances(as(domain.RoleCurator), openapi.ListConnectorInstancesRequestObject{})
	if err != nil {
		t.Fatalf("ListConnectorInstances: %v", err)
	}
	body := resp.(openapi.ListConnectorInstances200JSONResponse)
	rendered, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(rendered), "customer_id = $1") {
		t.Fatalf("the listing published the query: %s", rendered)
	}
	sql := body.Items[0].Sql
	if sql == nil || len(sql.Templates) != 1 {
		t.Fatalf("sql = %+v, want the template summary", sql)
	}
	if digest := fmt.Sprintf("%x", sha256.Sum256([]byte(query))); strings.Contains(string(rendered), digest) {
		t.Fatalf("the listing published a digest of the query: %s", rendered)
	}
	if sql.Templates[0].Id != "orders_by_customer" || sql.Templates[0].MaxRows != 200 {
		t.Fatalf("summary = %+v, want the template's shape and bounds", sql.Templates[0])
	}
}

func TestGetConnectorInstance_returnsAuthoredSQLOnlyToAConfigurer(t *testing.T) {
	t.Parallel()

	const query = "select id from orders where customer_id = $1"
	spy := &connectorInstanceSpy{items: []connectortools.ConfiguredInstance{{
		Instance: connectortools.Instance{
			Name: "app-x", Connector: "sql", Enabled: true,
			Scope: domain.Scope{Company: "acme", Area: "platform"},
			SQL: connectortools.SQLConfig{
				Driver: connectortools.SQLDriverPostgres,
				Host:   "db.internal", Port: 5432, Database: "appx",
				CredentialSource: connectortools.CredentialSource{
					Kind:          connectortools.CredentialVaultDatabaseRole,
					VaultInstance: "prod", Mount: "database", Role: "app-x-readonly",
				},
				Templates: []connectortools.SQLTemplate{{
					ID: "orders_by_customer", SQL: query,
					Parameters: []connectortools.SQLParameter{{
						Name: "customer_id", Type: connectortools.SQLParamText,
					}},
					TimeoutSeconds: 10, MaxRows: 200, MaxBytes: 65536,
				}},
			},
		},
		ScopeKind: settings.ScopeArea,
	}}}
	req := openapi.GetConnectorInstanceRequestObject{
		Name: "app-x",
		Params: openapi.GetConnectorInstanceParams{
			ScopeKind: openapi.ConnectorScopeKindArea,
			Company:   ptr("acme"), Area: ptr("platform"),
		},
	}
	server := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy)
	resp, err := server.GetConnectorInstance(as(domain.RoleCurator), req)
	if err != nil {
		t.Fatalf("GetConnectorInstance: %v", err)
	}
	body := resp.(openapi.GetConnectorInstance200JSONResponse).Body
	if body.Sql == nil || len(body.Sql.Templates) != 1 || body.Sql.Templates[0].Sql != query {
		t.Fatalf("sql = %+v, want the complete authored template", body.Sql)
	}

	forbidden, err := server.GetConnectorInstance(as(domain.RoleAuditor), req)
	if err != nil {
		t.Fatalf("GetConnectorInstance as auditor: %v", err)
	}
	if _, ok := forbidden.(openapi.GetConnectorInstance403ApplicationProblemPlusJSONResponse); !ok {
		t.Fatalf("auditor response = %T, want 403", forbidden)
	}
	if spy.listCalls != 1 {
		t.Fatalf("store reads = %d, want only the configurer's read", spy.listCalls)
	}
}

func TestGetConnectorInstance_selectsTheExactScope(t *testing.T) {
	t.Parallel()

	configured := func(area, query string) connectortools.ConfiguredInstance {
		return connectortools.ConfiguredInstance{
			Instance: connectortools.Instance{
				Name: "app-x", Connector: "sql", Enabled: true,
				Scope: domain.Scope{Company: "acme", Area: domain.AreaID(area)},
				SQL: connectortools.SQLConfig{Templates: []connectortools.SQLTemplate{{
					ID: "report", SQL: query,
				}}},
			},
			ScopeKind: settings.ScopeArea,
		}
	}
	spy := &connectorInstanceSpy{items: []connectortools.ConfiguredInstance{
		configured("payments", "select 'payments'"),
		configured("platform", "select 'platform'"),
	}}
	resp, err := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy).
		GetConnectorInstance(as(domain.RoleCurator), openapi.GetConnectorInstanceRequestObject{
			Name: "app-x", Params: openapi.GetConnectorInstanceParams{
				ScopeKind: openapi.ConnectorScopeKindArea,
				Company:   ptr("acme"), Area: ptr("platform"),
			},
		})
	if err != nil {
		t.Fatalf("GetConnectorInstance: %v", err)
	}
	body := resp.(openapi.GetConnectorInstance200JSONResponse).Body
	if body.Sql == nil || body.Sql.Templates[0].Sql != "select 'platform'" {
		t.Fatalf("sql = %+v, want the platform-scoped instance", body.Sql)
	}

	companyResp, err := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy).
		GetConnectorInstance(as(domain.RoleCurator), openapi.GetConnectorInstanceRequestObject{
			Name: "app-x", Params: openapi.GetConnectorInstanceParams{
				ScopeKind: openapi.ConnectorScopeKindCompany,
				Company:   ptr("acme"),
			},
		})
	if err != nil {
		t.Fatalf("GetConnectorInstance at company scope: %v", err)
	}
	if _, ok := companyResp.(openapi.GetConnectorInstance404ApplicationProblemPlusJSONResponse); !ok {
		t.Fatalf("company response = %T, want 404 for area-scoped SQL", companyResp)
	}
}

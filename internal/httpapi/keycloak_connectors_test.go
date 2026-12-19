package httpapi

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/settings"
)

const kcAPIPortalID = "6f1c2a8e-3b4d-4e5f-8a9b-0c1d2e3f4a5b"

// The configuration crosses whole — managed clients with both halves — and
// the client secret travels beside it to be sealed.
func TestPutConnectorInstance_carriesTheKeycloakConfiguration(t *testing.T) {
	t.Parallel()
	spy := &connectorInstanceSpy{}
	resp, err := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy).
		PutConnectorInstance(as(domain.RoleCurator), openapi.PutConnectorInstanceRequestObject{
			Name: "sso",
			Body: &openapi.PutConnectorInstanceJSONRequestBody{
				Connector: "keycloak", ScopeKind: openapi.ConnectorScopeKindArea,
				Company: ptr("acme"), Area: ptr("platform"),
				Token: ptr("CANARY-secret"),
				Keycloak: &openapi.ConnectorKeycloakConfig{
					BaseUrl: "https://sso.example/auth", Realm: "customers", ClientId: "fuseone-agent",
					ManagedClients: &[]openapi.ConnectorKeycloakManagedClient{
						{Id: kcAPIPortalID, ClientId: "portal"},
					},
				},
			},
		})
	if err != nil {
		t.Fatalf("PutConnectorInstance: %v", err)
	}
	if _, ok := resp.(openapi.PutConnectorInstance204Response); !ok {
		t.Fatalf("response = %T, want 204", resp)
	}
	cfg := spy.put.Keycloak
	if cfg.BaseURL != "https://sso.example/auth" || cfg.Realm != "customers" || cfg.ClientID != "fuseone-agent" ||
		len(cfg.ManagedClients) != 1 || cfg.ManagedClients[0].ID != kcAPIPortalID ||
		cfg.ManagedClients[0].ClientID != "portal" {
		t.Fatalf("Keycloak = %+v", cfg)
	}
	if spy.putToken == nil || *spy.putToken != "CANARY-secret" {
		t.Fatal("the client secret did not travel to be sealed")
	}
}

func TestConnectorInstanceResponses_keycloakNeverReturnsTheSecret(t *testing.T) {
	t.Parallel()
	configured := connectortools.ConfiguredInstance{
		Instance: connectortools.Instance{
			Name: "sso", Connector: "keycloak", Enabled: true,
			Scope: domain.Scope{Company: "acme", Area: "platform"},
			Keycloak: connectortools.KeycloakConfig{
				BaseURL: "https://sso.example/auth", Realm: "customers", ClientID: "fuseone-agent",
				ManagedClients: []connectortools.KeycloakManagedClient{{ID: kcAPIPortalID, ClientID: "portal"}},
			},
			Token: "CANARY-secret", HasToken: true,
		},
		ScopeKind: settings.ScopeArea, HasToken: true,
	}
	for name, body := range map[string]any{
		"listing": connectorInstanceResponse(configured),
		"detail":  connectorInstanceDetailResponse(configured),
	} {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal %s: %v", name, err)
		}
		if strings.Contains(string(raw), "CANARY") {
			t.Fatalf("the %s exposed the secret: %s", name, raw)
		}
		for _, want := range []string{"customers", kcAPIPortalID, `"portal"`} {
			if !strings.Contains(string(raw), want) {
				t.Fatalf("the %s lost %s: %s", name, want, raw)
			}
		}
	}
}

func kcDetailRequest(name string) openapi.GetConnectorInstanceRequestObject {
	return openapi.GetConnectorInstanceRequestObject{
		Name: name,
		Params: openapi.GetConnectorInstanceParams{
			ScopeKind: openapi.ConnectorScopeKindArea, Company: ptr("acme"), Area: ptr("platform"),
		},
	}
}

// The editor shows, beside the managed list, how many active mandates
// release each write; the detail carries the count the store answers for
// that instance, and a detail of another connector asks for none (NT-021).
func TestGetConnectorInstance_keycloakDetailCarriesTheMandateCount(t *testing.T) {
	t.Parallel()
	scope := domain.Scope{Company: "acme", Area: "platform"}
	spy := &connectorInstanceSpy{
		mandates: admin.KeycloakMandates{DisableClient: 3, EnableClient: 1},
		items: []connectortools.ConfiguredInstance{
			{Instance: connectortools.Instance{Name: "sso", Connector: "keycloak", Enabled: true, Scope: scope,
				Keycloak: connectortools.KeycloakConfig{
					BaseURL: "https://sso.example", Realm: "customers", ClientID: "fuseone-agent",
				}}, ScopeKind: settings.ScopeArea},
			{Instance: connectortools.Instance{Name: "edge", Connector: "cloudflare", Enabled: true, Scope: scope,
				Cloudflare: connectortools.CloudflareConfig{AccountID: "acct1234", ListID: "block5678"}},
				ScopeKind: settings.ScopeArea},
		},
	}
	server := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy)
	resp, err := server.GetConnectorInstance(as(domain.RoleCurator), kcDetailRequest("sso"))
	if err != nil {
		t.Fatalf("GetConnectorInstance: %v", err)
	}
	got := resp.(openapi.GetConnectorInstance200JSONResponse).Body.KeycloakMandates
	if got == nil || got.DisableClient != 3 || got.EnableClient != 1 {
		t.Fatalf("keycloakMandates = %+v, want disable 3 and enable 1", got)
	}
	other, err := server.GetConnectorInstance(as(domain.RoleCurator), kcDetailRequest("edge"))
	if err != nil {
		t.Fatalf("GetConnectorInstance edge: %v", err)
	}
	if other.(openapi.GetConnectorInstance200JSONResponse).Body.KeycloakMandates != nil ||
		!slices.Equal(spy.counted, []string{"sso"}) {
		t.Fatalf("counted %v; a Cloudflare detail must ask for no mandates", spy.counted)
	}
}

func kcPreview(name string) openapi.PreviewKeycloakMandatesRequestObject {
	return openapi.PreviewKeycloakMandatesRequestObject{Params: openapi.PreviewKeycloakMandatesParams{
		Name: name, ScopeKind: openapi.ConnectorScopeKindArea, Company: ptr("acme"), Area: ptr("platform"),
	}}
}

// A new instance's form reads, before the save, the mandates a reused name
// would inherit: the count for that name and scope, to a configurer there.
func TestPreviewKeycloakMandates_countsForTheNameAndScopeAConfigurerTyped(t *testing.T) {
	t.Parallel()
	spy := &connectorInstanceSpy{mandates: admin.KeycloakMandates{DisableClient: 2, EnableClient: 1}}
	server := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy)
	resp, err := server.PreviewKeycloakMandates(as(domain.RoleCurator), kcPreview("sso"))
	if err != nil {
		t.Fatalf("PreviewKeycloakMandates: %v", err)
	}
	got, ok := resp.(openapi.PreviewKeycloakMandates200JSONResponse)
	if !ok || got.DisableClient != 2 || got.EnableClient != 1 {
		t.Fatalf("response = %#v, want disable 2 and enable 1", resp)
	}
	if !slices.Equal(spy.previewed, []string{"area/acme/platform/sso"}) {
		t.Fatalf("previewed %v", spy.previewed)
	}
}

// Nobody outside the scope's configurers learns a count, and a name no
// instance could have is refused before the store is asked.
func TestPreviewKeycloakMandates_refusedBeforeTheStore(t *testing.T) {
	t.Parallel()
	spy := &connectorInstanceSpy{}
	server := NewServer(ledger.NewMemory(), "test").WithConnectorInstances(spy)
	auditor, err := server.PreviewKeycloakMandates(as(domain.RoleAuditor), kcPreview("sso"))
	if _, ok := auditor.(openapi.PreviewKeycloakMandates403ApplicationProblemPlusJSONResponse); err != nil || !ok {
		t.Fatalf("auditor = %T, %v; want 403", auditor, err)
	}
	bad, err := server.PreviewKeycloakMandates(as(domain.RoleCurator), kcPreview("SSO.x"))
	if _, ok := bad.(openapi.PreviewKeycloakMandates400ApplicationProblemPlusJSONResponse); err != nil || !ok {
		t.Fatalf("bad name = %T, %v; want 400", bad, err)
	}
	if len(spy.previewed) != 0 {
		t.Fatalf("the store was asked: %v", spy.previewed)
	}
}

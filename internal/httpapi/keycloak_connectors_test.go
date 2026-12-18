package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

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

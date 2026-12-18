package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/settings"
)

func keycloakInstance() connectortools.Instance {
	return connectortools.Instance{
		Name: "sso", Connector: "keycloak", Enabled: true,
		Keycloak: connectortools.KeycloakConfig{
			BaseURL: "https://sso.example/auth", Realm: "customers", ClientID: "fuseone-agent",
			ManagedClients: []connectortools.KeycloakManagedClient{
				{ID: "6f1c2a8e-3b4d-4e5f-8a9b-0c1d2e3f4a5b", ClientID: "portal"},
			},
		},
	}
}

func writeKeycloak(
	t *testing.T, instances *admin.ConnectorInstances, instance connectortools.Instance, token *string,
) error {
	t.Helper()
	_, err := instances.WriteConnectorInstance(context.Background(), admin.ConnectorWrite{
		By: "usr_ana", ScopeKind: settings.ScopeArea, Scope: sharedOrigin, Instance: instance, Token: token,
	})
	return err
}

// A stored secret belongs to one endpoint (NT-021): each field that names it
// is changed on its own without a token, and every write is refused; the same
// change with the token is accepted.
func TestWriteConnectorInstance_keycloakEndpointMovedWithoutToken_refused(t *testing.T) {
	moves := map[string]func(*connectortools.KeycloakConfig){
		"base url":  func(c *connectortools.KeycloakConfig) { c.BaseURL = "https://sso-new.example/auth" },
		"realm":     func(c *connectortools.KeycloakConfig) { c.Realm = "partners" },
		"client id": func(c *connectortools.KeycloakConfig) { c.ClientID = "other-agent" },
	}
	for name, move := range moves {
		t.Run(name, func(t *testing.T) {
			instances, _ := sharedFixture(t)
			secret := "kc-secret"
			if err := writeKeycloak(t, instances, keycloakInstance(), &secret); err != nil {
				t.Fatalf("first write: %v", err)
			}
			moved := keycloakInstance()
			move(&moved.Keycloak)
			if err := writeKeycloak(t, instances, moved, nil); !errors.Is(err, admin.ErrCredentialBound) {
				t.Fatalf("err = %v, want the secret bound to its endpoint", err)
			}
			if err := writeKeycloak(t, instances, moved, &secret); err != nil {
				t.Fatalf("the same move with the token again: %v", err)
			}
		})
	}
}

// A change of connector is a change of endpoint, in both directions.
func TestWriteConnectorInstance_otherConnectorBecomesKeycloakWithoutToken_refused(t *testing.T) {
	instances, _ := sharedFixture(t)
	edge := cloudflareInstance()
	edge.Name = "sso"
	token := "cf-token"
	if _, err := instances.WriteConnectorInstance(context.Background(), admin.ConnectorWrite{
		By: "usr_ana", ScopeKind: settings.ScopeArea, Scope: sharedOrigin, Instance: edge, Token: &token,
	}); err != nil {
		t.Fatalf("cloudflare write: %v", err)
	}
	if err := writeKeycloak(t, instances, keycloakInstance(), nil); !errors.Is(err, admin.ErrCredentialBound) {
		t.Fatalf("err = %v", err)
	}
}

func TestWriteConnectorInstance_keycloakBecomesOtherConnectorWithoutToken_refused(t *testing.T) {
	instances, _ := sharedFixture(t)
	secret := "kc-secret"
	if err := writeKeycloak(t, instances, keycloakInstance(), &secret); err != nil {
		t.Fatalf("keycloak write: %v", err)
	}
	edge := cloudflareInstance()
	edge.Name = "sso"
	if _, err := instances.WriteConnectorInstance(context.Background(), admin.ConnectorWrite{
		By: "usr_ana", ScopeKind: settings.ScopeArea, Scope: sharedOrigin, Instance: edge,
	}); !errors.Is(err, admin.ErrCredentialBound) {
		t.Fatalf("err = %v", err)
	}
}

// Edits that leave the endpoint alone keep the stored secret, as for every
// other connector: the managed list changes without retyping the secret, and
// a trailing slash is not a move.
func TestWriteConnectorInstance_keycloakSameEndpointWithoutToken_kept(t *testing.T) {
	instances, _ := sharedFixture(t)
	secret := "kc-secret"
	if err := writeKeycloak(t, instances, keycloakInstance(), &secret); err != nil {
		t.Fatalf("first write: %v", err)
	}
	edited := keycloakInstance()
	edited.Keycloak.BaseURL += "/"
	edited.Keycloak.ManagedClients = append(edited.Keycloak.ManagedClients,
		connectortools.KeycloakManagedClient{ID: "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d", ClientID: "billing-api"})
	if err := writeKeycloak(t, instances, edited, nil); err != nil {
		t.Fatalf("an edit that kept the endpoint: %v", err)
	}
}

// The audit names the managed clients by internal id, so the trail shows
// which clients a list change reached.
func TestWriteConnectorInstance_keycloakDetail_namesManagedIDsNeverTheSecret(t *testing.T) {
	instances, pool := sharedFixture(t)
	secret := "CANARY-kc-secret"
	if err := writeKeycloak(t, instances, keycloakInstance(), &secret); err != nil {
		t.Fatalf("write: %v", err)
	}
	var detail string
	if err := pool.QueryRow(context.Background(), `
		select detail::text from admin_events
		where action = 'connector_instance.configured' and target = 'sso'
		order by event_id desc limit 1`).Scan(&detail); err != nil {
		t.Fatalf("read the event: %v", err)
	}
	for _, want := range []string{"6f1c2a8e-3b4d-4e5f-8a9b-0c1d2e3f4a5b", "customers", "fuseone-agent"} {
		if !contains(detail, want) {
			t.Fatalf("detail %s misses %s", detail, want)
		}
	}
	if contains(detail, "CANARY") {
		t.Fatalf("the secret reached the audit: %s", detail)
	}
}

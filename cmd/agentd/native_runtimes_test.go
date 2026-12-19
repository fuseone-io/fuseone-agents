package main

import (
	"testing"

	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/engine"
)

/*
The production wiring answers a Keycloak tool with a runtime, not with
connector_unavailable. The layer is built by the same function the worker
calls; the instance points at an address nothing listens on and has a
prefix in reach, so the listing goes to the network, and a wired
runtime fails upstream and an unwired one fails as unavailable — the two
codes this test tells apart.
*/
func TestNativeRuntimes_keycloakIsWired(t *testing.T) {
	t.Parallel()
	layer := withNativeRuntimes(connectortools.New(nil, nil, engine.NewMemoryContent(), nil))
	if err := layer.SetInstances([]connectortools.Instance{{
		Connector: "keycloak", Name: "sso", Enabled: true, Token: "s",
		Keycloak: connectortools.KeycloakConfig{
			BaseURL: "http://127.0.0.1:1", Realm: "customers", ClientID: "fuseone-agent",
			ClientPrefixes: []string{"portal-"},
		},
	}}); err != nil {
		t.Fatalf("SetInstances: %v", err)
	}
	result, err := layer.Invoke(t.Context(), engine.Call{Tool: "keycloak.sso.list_clients", Args: []byte(`{}`)})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if result.ErrorCode != connectortools.CodeConnectorUpstreamFailed {
		t.Fatalf("code = %q, want an upstream failure from a wired runtime", result.ErrorCode)
	}
}

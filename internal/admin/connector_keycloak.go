package admin

import "github.com/fuseone/agents/internal/connectortools"

// keycloakDetail is the audit's view: the endpoint and the managed clients
// by internal id, so the trail shows which clients a list change reached.
func keycloakDetail(cfg connectortools.KeycloakConfig) map[string]any {
	ids := make([]string, 0, len(cfg.ManagedClients))
	for _, managed := range cfg.ManagedClients {
		ids = append(ids, managed.ID)
	}
	return map[string]any{
		"baseUrl": cfg.BaseURL, "realm": cfg.Realm, "clientId": cfg.ClientID, "managedClients": ids,
	}
}

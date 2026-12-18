package httpapi

import (
	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/httpapi/openapi"
)

// keycloakConfigToAPI serves listing and detail alike: the whole shape is
// non-secret — the client secret lives sealed beside it, never in it.
func keycloakConfigToAPI(cfg connectortools.KeycloakConfig) openapi.ConnectorKeycloakConfig {
	out := openapi.ConnectorKeycloakConfig{BaseUrl: cfg.BaseURL, Realm: cfg.Realm, ClientId: cfg.ClientID}
	managed := make([]openapi.ConnectorKeycloakManagedClient, 0, len(cfg.ManagedClients))
	for _, entry := range cfg.ManagedClients {
		managed = append(managed, openapi.ConnectorKeycloakManagedClient{Id: entry.ID, ClientId: entry.ClientID})
	}
	out.ManagedClients = &managed
	return out
}

func keycloakConfigFromInput(in *openapi.ConnectorKeycloakConfig) connectortools.KeycloakConfig {
	if in == nil {
		return connectortools.KeycloakConfig{}
	}
	out := connectortools.KeycloakConfig{BaseURL: in.BaseUrl, Realm: in.Realm, ClientID: in.ClientId}
	if in.ManagedClients != nil {
		for _, entry := range *in.ManagedClients {
			out.ManagedClients = append(out.ManagedClients,
				connectortools.KeycloakManagedClient{ID: entry.Id, ClientID: entry.ClientId})
		}
	}
	return out
}

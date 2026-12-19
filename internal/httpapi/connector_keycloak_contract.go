package httpapi

import (
	"context"
	"fmt"

	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/settings"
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

// keycloakMandates is the count the editor shows beside the managed list: the
// store's own count, under the reach the runtime applies. Only a Keycloak
// instance has one.
func (s *Server) keycloakMandates(
	ctx context.Context, instance connectortools.Instance,
) (*openapi.ConnectorKeycloakMandates, error) {
	if instance.Connector != "keycloak" {
		return nil, nil
	}
	counts, err := s.connectors.KeycloakMandates(ctx, instance)
	if err != nil {
		return nil, err
	}
	return &openapi.ConnectorKeycloakMandates{
		DisableClient: counts.DisableClient, EnableClient: counts.EnableClient,
	}, nil
}

// PreviewKeycloakMandates answers, before a new instance is saved, the mandates
// its name and scope would inherit (NT-021): aggregates only, to a configurer
// at that scope, and nothing for a name no instance could have.
func (s *Server) PreviewKeycloakMandates(
	ctx context.Context, req openapi.PreviewKeycloakMandatesRequestObject,
) (openapi.PreviewKeycloakMandatesResponseObject, error) {
	if s.connectors == nil {
		return nil, errNoAdministration
	}
	p := req.Params
	scope, err := connectorScope(p.ScopeKind, p.Company, p.Area)
	if err == nil && !connectortools.ValidInstanceName(p.Name) {
		err = fmt.Errorf("invalid connector instance name %q", p.Name)
	}
	if err != nil {
		return openapi.PreviewKeycloakMandates400ApplicationProblemPlusJSONResponse{
			BadRequestApplicationProblemPlusJSONResponse: openapi.BadRequestApplicationProblemPlusJSONResponse(
				invalid(err.Error())),
		}, nil
	}
	kind := settings.ScopeKind(p.ScopeKind)
	if _, forbidden := s.configurerAt(ctx, kind, scope); forbidden != nil {
		return openapi.PreviewKeycloakMandates403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *forbidden,
		}, nil
	}
	counts, err := s.connectors.KeycloakMandatesFor(ctx, kind, scope, p.Name)
	if err != nil {
		return nil, fmt.Errorf("preview keycloak mandates: %w", err)
	}
	return openapi.PreviewKeycloakMandates200JSONResponse{
		DisableClient: counts.DisableClient, EnableClient: counts.EnableClient,
	}, nil
}

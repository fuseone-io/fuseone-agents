package httpapi

import (
	"context"
	"fmt"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/settings"
)

// ListShareableAreas answers the other registered areas of the company, for a
// caller who configures connector instances at the area (NT-020). Read across
// the whole company on purpose: an area's administrator holds no grant in its
// siblings, and the only thing answered about them is their id and label.
func (s *Server) ListShareableAreas(
	ctx context.Context, req openapi.ListShareableAreasRequestObject,
) (openapi.ListShareableAreasResponseObject, error) {
	at, err := connectorScope(openapi.ConnectorScopeKindArea, &req.Params.Company, &req.Params.Area)
	if err != nil {
		return openapi.ListShareableAreas400ApplicationProblemPlusJSONResponse{
			BadRequestApplicationProblemPlusJSONResponse: openapi.BadRequestApplicationProblemPlusJSONResponse(
				invalid(err.Error())),
		}, nil
	}
	if _, forbidden := s.configurerAt(ctx, settings.ScopeArea, at); forbidden != nil {
		return openapi.ListShareableAreas403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *forbidden,
		}, nil
	}
	items := []openapi.ShareableArea{}
	if s.areas == nil {
		return openapi.ListShareableAreas200JSONResponse{Items: items}, nil
	}
	registered, err := s.areas.List(ctx, []domain.Scope{{Company: at.Company}})
	if err != nil {
		return nil, fmt.Errorf("shareable areas: %w", err)
	}
	for _, r := range registered {
		if r.Scope.Company == at.Company && r.Scope.Area != at.Area {
			items = append(items, openapi.ShareableArea{Area: string(r.Scope.Area), Label: ptr(r.Label)})
		}
	}
	return openapi.ListShareableAreas200JSONResponse{Items: items}, nil
}

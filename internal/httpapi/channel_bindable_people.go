package httpapi

import (
	"context"
	"errors"
	"fmt"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/settings"
)

/*
ListChannelBindablePeople answers the picker a link is made from, on the connection or in
one of its conversations.

The directory itself is answered at the installation only, so an area's administrator
picking from it was shown nobody. This is answered to whoever may link on the connection,
judged where it is stored, and offers who bindingAllowed would let them name: everybody
enabled on the installation's connection, the people holding a grant inside it on a
company's or an area's. No more of the directory than the id and the name.
*/
func (s *Server) ListChannelBindablePeople(
	ctx context.Context, req openapi.ListChannelBindablePeopleRequestObject,
) (openapi.ListChannelBindablePeopleResponseObject, error) {
	if resp := configuresSomewhere(ctx); resp != nil {
		return openapi.ListChannelBindablePeople403ApplicationProblemPlusJSONResponse{ForbiddenApplicationProblemPlusJSONResponse: *resp}, nil
	}
	if s.channels == nil {
		return nil, errNoAdministration
	}
	var refused *openapi.ForbiddenApplicationProblemPlusJSONResponse
	found, _, err := s.channels.NamedIf(ctx, req.Name, s.connectionRefused(ctx, &refused))
	if refused != nil {
		return openapi.ListChannelBindablePeople403ApplicationProblemPlusJSONResponse{ForbiddenApplicationProblemPlusJSONResponse: *refused}, nil
	}
	if errors.Is(err, admin.ErrChannelUnknown) {
		return openapi.ListChannelBindablePeople404ApplicationProblemPlusJSONResponse{NotFoundApplicationProblemPlusJSONResponse: notFound(req.Name)}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read channel %s: %w", req.Name, err)
	}
	kind, stored := channelAt(found)
	people, err := s.bindablePeople(ctx, kind, stored)
	if err != nil {
		return nil, err
	}
	return openapi.ListChannelBindablePeople200JSONResponse{Items: people}, nil
}

func (s *Server) bindablePeople(
	ctx context.Context, kind settings.ScopeKind, stored domain.Scope,
) ([]openapi.ChannelBindablePerson, error) {
	out := []openapi.ChannelBindablePerson{}
	if s.people == nil {
		return out, nil
	}
	found, err := s.people.People(ctx)
	if err != nil {
		return nil, fmt.Errorf("list people for a picker: %w", err)
	}
	for _, person := range found {
		if person.Disabled || person.Kind != domain.PrincipalUser {
			continue
		}
		if kind != settings.ScopeInstallation && !holdsInside(grantScopes(person), stored) {
			continue
		}
		out = append(out, openapi.ChannelBindablePerson{Id: person.ID, Display: person.Display})
	}
	return out, nil
}

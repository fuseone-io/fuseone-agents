package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/settings"
)

/*
MoveConnectorInstance stores an instance at another scope, in any direction
(NT-020, part 2). The platform's administration alone moves one: it takes the
instance from every scope that uses it. It is made against the revision read,
so a request without If-Match is refused before anything else is asked.
*/
func (s *Server) MoveConnectorInstance(
	ctx context.Context, req openapi.MoveConnectorInstanceRequestObject,
) (openapi.MoveConnectorInstanceResponseObject, error) {
	if resp := s.refuse(ctx, domain.PermProviderWrite); resp != nil {
		return openapi.MoveConnectorInstance403ApplicationProblemPlusJSONResponse{ForbiddenApplicationProblemPlusJSONResponse: *resp}, nil
	}
	if s.connectors == nil {
		return nil, errNoAdministration
	}
	expect, err := domain.ParseIfMatch(req.Params.IfMatch)
	if err != nil {
		return connectorMoveBadRequest(invalid(err.Error())), nil
	}
	if !expect.Present() {
		return openapi.MoveConnectorInstance428ApplicationProblemPlusJSONResponse(refusal(http.StatusPreconditionRequired,
			CodePreconditionRequired, "Precondition required", "send If-Match with the revision read")), nil
	}
	if req.Body == nil {
		return connectorMoveBadRequest(invalid("a target is required")), nil
	}
	to, err := connectorScope(req.Body.ScopeKind, req.Body.Company, req.Body.Area)
	if err != nil {
		return connectorMoveBadRequest(invalid(err.Error())), nil
	}
	caller, _ := auth.PrincipalFrom(ctx)
	revision, err := s.connectors.MoveConnectorInstance(ctx, admin.ConnectorMove{
		By: caller.ID, Audit: adminScope, Name: req.Name,
		ToKind: settings.ScopeKind(req.Body.ScopeKind), To: to, Expect: expect,
		Strand: deref(req.Body.Strand),
	})
	if err != nil {
		return connectorMoveRefusal(req.Name, err)
	}
	return openapi.MoveConnectorInstance204Response{
		Headers: openapi.MoveConnectorInstance204ResponseHeaders{ETag: string(revision)},
	}, nil
}

func connectorMoveRefusal(name string, err error) (openapi.MoveConnectorInstanceResponseObject, error) {
	if stale, ok := staleFrom(err); ok {
		return openapi.MoveConnectorInstance412ApplicationProblemPlusJSONResponse{PreconditionFailedApplicationProblemPlusJSONResponse: stale}, nil
	}
	var stranded *admin.MoveStrandsAgents
	var unsettled *admin.UnsettledAttempts
	switch {
	case errors.As(err, &stranded):
		return connectorMoveConflict(refusal(http.StatusConflict, CodeMoveStrandsAgents, "Agents would be stranded",
			"published agents it reaches now would no longer reach it"), strandedOf(stranded), nil), nil
	case errors.As(err, &unsettled):
		return connectorMoveConflict(refusal(http.StatusConflict, CodeUnsettledAttempts, "Unsettled attempts",
			"attempts it would no longer reach have not settled"), nil, &unsettled.Count), nil
	case errors.Is(err, admin.ErrConnectorInstanceUnknown):
		return openapi.MoveConnectorInstance404ApplicationProblemPlusJSONResponse{NotFoundApplicationProblemPlusJSONResponse: notFound(name)}, nil
	case errors.Is(err, admin.ErrMoveTargetInvalid), errors.Is(err, admin.ErrMoveSharedAreas),
		errors.Is(err, admin.ErrMoveBreaksBinding):
		return connectorMoveBadRequest(invalid(err.Error())), nil
	}
	return nil, err
}

func connectorMoveBadRequest(p openapi.Problem) openapi.MoveConnectorInstanceResponseObject {
	return openapi.MoveConnectorInstance400ApplicationProblemPlusJSONResponse{
		BadRequestApplicationProblemPlusJSONResponse: openapi.BadRequestApplicationProblemPlusJSONResponse(p),
	}
}

func connectorMoveConflict(
	p openapi.Problem, agents *[]openapi.StrandedAgent, attempts *int,
) openapi.MoveConnectorInstanceResponseObject {
	return openapi.MoveConnectorInstance409ApplicationProblemPlusJSONResponse{
		Type: p.Type, Title: p.Title, Status: p.Status, Detail: p.Detail, Agents: agents, Attempts: attempts,
	}
}

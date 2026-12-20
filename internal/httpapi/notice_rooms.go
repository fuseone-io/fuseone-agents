package httpapi

import (
	"context"
	"fmt"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/trigger"
)

// NoticeRooms lists the rooms an agent may notify in a scope (NT-022).
type NoticeRooms interface {
	trigger.NoticeRooms
}

// WithNoticeRooms wires the rooms a run started here is sealed with, as every
// other way a run starts is, and the list Studio shows beside the tool.
func (s *Server) WithNoticeRooms(rooms NoticeRooms) *Server {
	s.noticeRooms = rooms
	return s
}

/*
ListNoticeDestinations is what a run of this agent would be offered now, by
name. A scope the caller cannot read answers an empty list without asking: the
names of another area's rooms are not the caller's to learn, and an answer that
told "none there" from "not yours" would teach the difference.
*/
func (s *Server) ListNoticeDestinations(
	ctx context.Context, req openapi.ListNoticeDestinationsRequestObject,
) (openapi.ListNoticeDestinationsResponseObject, error) {
	out := openapi.ListNoticeDestinations200JSONResponse{Destinations: []struct {
		Name string `json:"name"`
	}{}}
	scope := domain.Scope{Company: domain.CompanyID(req.Params.Company), Area: domain.AreaID(req.Params.Area)}
	if s.noticeRooms == nil || !readable(scope, visibleAgentScopes(ctx)) {
		return out, nil
	}
	var agent domain.AgentID
	if req.Params.Agent != nil {
		agent = domain.AgentID(*req.Params.Agent)
	}
	rooms, err := s.noticeRooms.NoticeDestinations(ctx, scope, agent)
	if err != nil {
		return nil, fmt.Errorf("notice destinations: %w", err)
	}
	for _, room := range rooms {
		out.Destinations = append(out.Destinations, struct {
			Name string `json:"name"`
		}{room.Name})
	}
	return out, nil
}

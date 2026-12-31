package httpapi

import (
	"context"
	"fmt"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
)

/*
Who may ask in a conversation, at the API (NT-026).

The picker cannot be built from the administrative people listing, which answers an area's
Admin and Curator with 403 because it returns the whole directory with its grants. So it
reads its own: the people the save accepts, by id and name, at the conversation's own door.
ListEligibleApprovers is the precedent.
*/

// EligibleAskers answers who may be named to ask in a conversation, under the rule a save
// checks the people it adds against.
type EligibleAskers interface {
	Eligible(ctx context.Context, conv admin.Conversation) ([]auth.Eligible, error)
}

// WithEligibleAskers wires the listing the askers picker reads.
func (s *Server) WithEligibleAskers(who EligibleAskers) *Server {
	s.eligibleAskers = who
	return s
}

type eligibleAsker = struct {
	Display string `json:"display"`
	Id      string `json:"id"`
}

func (s *Server) ListEligibleAskers(
	ctx context.Context, req openapi.ListEligibleAskersRequestObject,
) (openapi.ListEligibleAskersResponseObject, error) {
	conv := admin.Conversation{
		Scope: domain.Scope{
			Company: domain.CompanyID(req.Params.Company),
			Area:    domain.AreaID(valueOr(req.Params.Area)),
		},
		Agent: domain.AgentID(valueOr(req.Params.Agent)),
	}
	// The save's door, at the scope asked about: whoever may save a list there may see who it
	// may hold, and nobody else, an Author included. Then the save's scope check, so a scope
	// no conversation can be saved for reads nobody from the directory.
	if _, resp := s.conversationWriter(ctx, conv.Scope); resp != nil {
		return openapi.ListEligibleAskers403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *resp,
		}, nil
	}
	if err := admin.CheckConversationScope(conv.Scope); err != nil {
		return openapi.ListEligibleAskers400ApplicationProblemPlusJSONResponse{
			BadRequestApplicationProblemPlusJSONResponse: openapi.BadRequestApplicationProblemPlusJSONResponse(
				invalid(err.Error())),
		}, nil
	}
	if s.eligibleAskers == nil {
		return nil, fmt.Errorf("list eligible askers: %w", errNoAdministration)
	}
	found, err := s.eligibleAskers.Eligible(ctx, conv)
	if err != nil {
		return nil, fmt.Errorf("list eligible askers: %w", err)
	}
	items := make([]eligibleAsker, 0, len(found))
	for _, one := range found {
		items = append(items, eligibleAsker{Display: one.Display, Id: string(one.ID)})
	}
	return openapi.ListEligibleAskers200JSONResponse{Items: items}, nil
}

// askersIn keeps absent absent: the administration reads nil as "keep what is stored".
func askersIn(given *[]string) *[]domain.UserID {
	if given == nil {
		return nil
	}
	out := make([]domain.UserID, 0, len(*given))
	for _, one := range *given {
		out = append(out, domain.UserID(one))
	}
	return &out
}

/*
askersSeenBy says whether a conversation takes requests only from a list, to
anybody shown the conversation, and names the people on it only to whoever may
write it (NT-026). An inherited conversation is listed to the areas under it
(NT-019), and its list may name people of a sibling area: the flag keeps a
hidden list from reading as an open one.
*/
func askersSeenBy(reader domain.Principal, conv admin.Conversation) (*[]string, *bool) {
	if conv.Askers == nil || len(*conv.Askers) == 0 {
		return nil, nil
	}
	if !mayWriteConversation(reader, conv.Scope) {
		return nil, ptr(true)
	}
	out := usersAsStrings(*conv.Askers)
	return &out, ptr(true)
}

func usersAsStrings(ids []domain.UserID) []string {
	out := make([]string, 0, len(ids))
	for _, one := range ids {
		out = append(out, string(one))
	}
	return out
}

package httpapi

import (
	"errors"
	"net/http"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/settings"
)

// sharedWithInput is the list a PUT sends, or nil when it sends none, which
// keeps the stored one (NT-020).
func sharedWithInput(sent *[]string) *[]domain.AreaID {
	if sent == nil {
		return nil
	}
	out := make([]domain.AreaID, len(*sent))
	for i, area := range *sent {
		out[i] = domain.AreaID(area)
	}
	return &out
}

func sharedWithOutput(areas []domain.AreaID) *[]string {
	if len(areas) == 0 {
		return nil
	}
	out := make([]string, len(areas))
	for i, area := range areas {
		out[i] = string(area)
	}
	return &out
}

// connectorWriteConflict is the 409 for a write that wrote nothing because of
// what it would collide with or leave behind.
func connectorWriteConflict(err error) (openapi.PutConnectorInstanceResponseObject, bool) {
	var stranded *admin.MoveStrandsAgents
	var unsettled *admin.UnsettledAttempts
	switch {
	case errors.Is(err, settings.ErrNameTaken):
		return conflictFrom(nameTaken(), nil, nil), true
	case errors.As(err, &stranded):
		problem := refusal(http.StatusConflict, CodeMoveStrandsAgents, "Agents would be stranded",
			"published agents in an area this write removes name the instance's tools")
		return conflictFrom(problem, strandedOf(stranded), nil), true
	case errors.As(err, &unsettled):
		problem := refusal(http.StatusConflict, CodeUnsettledAttempts, "Unsettled attempts",
			"attempts made from an area this write removes have not settled")
		return conflictFrom(problem, nil, &unsettled.Count), true
	}
	return nil, false
}

func conflictFrom(
	p openapi.Problem, agents *[]openapi.StrandedAgent, attempts *int,
) openapi.PutConnectorInstanceResponseObject {
	return openapi.PutConnectorInstance409ApplicationProblemPlusJSONResponse{
		Type: p.Type, Title: p.Title, Status: p.Status, Detail: p.Detail,
		Agents: agents, Attempts: attempts,
	}
}

// sharedSeenBy is the part of an instance's sharing a listing may tell its
// caller (NT-020): the shared areas they configure, every one for the
// platform's administration or a curator of the company. A curator of one
// area learns whether it is shared with theirs, and nothing of the siblings.
func sharedSeenBy(p domain.Principal, instance connectortools.ConfiguredInstance) []domain.AreaID {
	if p.Can(permConfigure, adminScope) {
		return instance.SharedWith
	}
	var seen []domain.AreaID
	for _, area := range instance.SharedWith {
		if p.Can(permConfigure, domain.Scope{Company: instance.Scope.Company, Area: area}) {
			seen = append(seen, area)
		}
	}
	return seen
}

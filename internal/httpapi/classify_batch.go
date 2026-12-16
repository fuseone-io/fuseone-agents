package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
)

/*
Several rulings from one confirmation (bulk classification).

Each ruling goes through what ClassifyTool does for one tool: its level read,
its door authorized, its definition checked against the one the screen showed.
A refusal of any one is the refusal it would be alone, naming its tool, and
nothing is recorded; the rulings that pass are recorded together, each its own
act in the trail.
*/

const maxBatchRulings = 200

func (s *Server) ClassifyTools(ctx context.Context, req openapi.ClassifyToolsRequestObject) (openapi.ClassifyToolsResponseObject, error) {
	if s.curator == nil {
		return nil, errNoAdministration
	}
	if detail := batchShapeRefusal(req.Body.Rulings); detail != "" {
		return batchInvalid(detail), nil
	}
	writes := make([]admin.RulingWrite, 0, len(req.Body.Rulings))
	for _, r := range req.Body.Rulings {
		write, refused, err := s.batchRuling(ctx, r)
		if refused != nil || err != nil {
			return refused, err
		}
		writes = append(writes, write)
	}
	return s.recordBatch(ctx, writes), nil
}

// batchShapeRefusal is what makes a batch unreadable before any ruling in it
// is looked at: none, too many, or a tool named twice.
func batchShapeRefusal(rulings []openapi.BatchRuling) string {
	if len(rulings) == 0 || len(rulings) > maxBatchRulings {
		return fmt.Sprintf("a batch holds from 1 to %d rulings", maxBatchRulings)
	}
	seen := make(map[string]bool, len(rulings))
	for _, r := range rulings {
		if seen[r.ToolId] {
			return r.ToolId + ": a batch rules on each tool once"
		}
		seen[r.ToolId] = true
	}
	return ""
}

// batchRuling is one ruling of the batch, through the doors ClassifyTool
// opens for it alone.
func (s *Server) batchRuling(
	ctx context.Context, r openapi.BatchRuling,
) (admin.RulingWrite, openapi.ClassifyToolsResponseObject, error) {
	one := openapi.ClassifyToolRequestObject{ToolId: r.ToolId, Body: &openapi.ClassifyToolJSONRequestBody{
		Effect: r.Effect, Untrusted: r.Untrusted, Reason: r.Reason, CompensatedBy: r.CompensatedBy,
		Digest: r.Digest, AlsoJudged: r.AlsoJudged, Level: r.Level,
	}}
	if r.Level != nil && !r.Level.Valid() {
		return admin.RulingWrite{}, batchInvalid(r.ToolId + ": level is owner or platform; leave it out for the platform's"), nil
	}
	if r.Level != nil && *r.Level == openapi.RulingLevelOwner {
		return s.batchOwnerRuling(ctx, one)
	}
	if resp := s.refuse(ctx, domain.PermToolClassify); resp != nil {
		return admin.RulingWrite{}, batchRefusal(r.ToolId, openapi.ClassifyTool403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *resp,
		}), nil
	}
	ruling, refused, err := s.rulingFrom(ctx, one)
	if refused != nil || err != nil {
		return admin.RulingWrite{}, batchRefusal(r.ToolId, refused), err
	}
	return admin.PlatformRuling(adminScope, ruling), nil, nil
}

func (s *Server) batchOwnerRuling(
	ctx context.Context, one openapi.ClassifyToolRequestObject,
) (admin.RulingWrite, openapi.ClassifyToolsResponseObject, error) {
	owner, refused, err := s.ownerClassifier(ctx, domain.ToolID(one.ToolId))
	if refused != nil || err != nil {
		return admin.RulingWrite{}, batchRefusal(one.ToolId, refused), err
	}
	ruling, refused, err := s.rulingFrom(ctx, one)
	if refused != nil || err != nil {
		return admin.RulingWrite{}, batchRefusal(one.ToolId, refused), err
	}
	write, err := admin.OwnerRuling(owner, ruling)
	if err != nil {
		return admin.RulingWrite{}, batchInvalid(one.ToolId + ": " + err.Error()), nil
	}
	return write, nil, nil
}

// recordBatch writes the rulings, all or none, and says which way it went.
func (s *Server) recordBatch(ctx context.Context, writes []admin.RulingWrite) openapi.ClassifyToolsResponseObject {
	err := s.curator.ClassifyAll(ctx, writes)
	switch {
	case err == nil:
		return openapi.ClassifyTools204Response{}
	case errors.Is(err, admin.ErrMCPServerUnknown):
		return openapi.ClassifyTools409ApplicationProblemPlusJSONResponse{
			Title:  "A tool's server changed",
			Detail: ptr(err.Error() + ". Nothing was recorded; look again before ruling."),
			Status: http.StatusConflict,
		}
	}
	return openapi.ClassifyTools400ApplicationProblemPlusJSONResponse{
		BadRequestApplicationProblemPlusJSONResponse: openapi.BadRequestApplicationProblemPlusJSONResponse(notStored(err.Error())),
	}
}

func batchInvalid(detail string) openapi.ClassifyToolsResponseObject {
	return openapi.ClassifyTools400ApplicationProblemPlusJSONResponse{
		BadRequestApplicationProblemPlusJSONResponse: openapi.BadRequestApplicationProblemPlusJSONResponse(invalid(detail)),
	}
}

// batchRefusal is a refusal one ruling would get alone, as the batch's, with
// the tool it was about named first in its detail.
func batchRefusal(tool string, resp openapi.ClassifyToolResponseObject) openapi.ClassifyToolsResponseObject {
	switch r := resp.(type) {
	case openapi.ClassifyTool400ApplicationProblemPlusJSONResponse:
		p := r.BadRequestApplicationProblemPlusJSONResponse
		p.Detail = namedDetail(tool, p.Detail)
		return openapi.ClassifyTools400ApplicationProblemPlusJSONResponse{BadRequestApplicationProblemPlusJSONResponse: p}
	case openapi.ClassifyTool403ApplicationProblemPlusJSONResponse:
		p := r.ForbiddenApplicationProblemPlusJSONResponse
		p.Detail = namedDetail(tool, p.Detail)
		return openapi.ClassifyTools403ApplicationProblemPlusJSONResponse{ForbiddenApplicationProblemPlusJSONResponse: p}
	case openapi.ClassifyTool409ApplicationProblemPlusJSONResponse:
		p := openapi.ClassifyTools409ApplicationProblemPlusJSONResponse(r)
		p.Detail = namedDetail(tool, p.Detail)
		return p
	case nil:
		return nil
	}
	return batchInvalid(tool + ": refused")
}

func namedDetail(tool string, detail *string) *string {
	return ptr(tool + ": " + valueOr(detail))
}

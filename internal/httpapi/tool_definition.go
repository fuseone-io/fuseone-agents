package httpapi

import (
	"context"
	"fmt"
	"net/http"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
)

// ToolDefinitions reads kept definitions by digest, declared here by the
// consumer. A digest never kept is absent from the answer.
type ToolDefinitions interface {
	Definitions(ctx context.Context, digests ...string) (map[string]domain.ToolDefinition, error)
}

// WithToolDefinitions wires the kept definitions.
func (s *Server) WithToolDefinitions(d ToolDefinitions) *Server {
	s.toolDefinitions = d
	return s
}

// GetToolDefinition answers what a tool's ruling judged, if it has one, beside
// every version on offer, to whoever may rule on it: the same reach as the classifiable
// listing, so a tool it leaves out reads as one that does not exist. Only for the
// definition the caller names: both come from one reading of the catalogue, so
// the comparison is never of a change other than the one being ruled on.
func (s *Server) GetToolDefinition(
	ctx context.Context, req openapi.GetToolDefinitionRequestObject,
) (openapi.GetToolDefinitionResponseObject, error) {
	keep, refused := classifiableReach(ctx, false)
	if refused != nil {
		return openapi.GetToolDefinition403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: forbidden(domain.PermToolClassify, domain.Scope{}),
		}, nil
	}
	if s.tools == nil || s.toolDefinitions == nil {
		return nil, errNoAdministration
	}
	listed, err := s.tools.Tools(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the tool %s: %w", req.ToolId, err)
	}
	for _, tool := range ownersMayRule(ctx, toolsInReach(listed, keep)) {
		if string(tool.ID) != req.ToolId {
			continue
		}
		// With no effect in force the tool awaits a ruling: its first, or the
		// one a new definition overtook. Any other was already reviewed.
		if tool.Effect != domain.EffectUnknown || tool.Digest != req.Params.Offered {
			return openapi.GetToolDefinition409ApplicationProblemPlusJSONResponse{
				Title:  "The tool changed",
				Detail: ptr("This tool changed again, or its change was already reviewed, since it was listed. Look again before ruling."),
				Status: http.StatusConflict,
			}, nil
		}
		kept, err := s.toolDefinitions.Definitions(ctx, append([]string{tool.RuledDigest, tool.Digest}, tool.AlsoOffered...)...)
		if err != nil {
			return nil, fmt.Errorf("read the definitions of %s: %w", req.ToolId, err)
		}
		return openapi.GetToolDefinition200JSONResponse{
			Judged: renderedDefinition(kept, tool.RuledDigest), Offered: renderedDefinition(kept, tool.Digest),
			Others: otherDefinitions(kept, tool.AlsoOffered),
		}, nil
	}
	return openapi.GetToolDefinition404ApplicationProblemPlusJSONResponse{
		NotFoundApplicationProblemPlusJSONResponse: notFound(req.ToolId),
	}, nil
}

func renderedDefinition(kept map[string]domain.ToolDefinition, digest string) *openapi.ToolDefinition {
	d, ok := kept[digest]
	if !ok {
		return nil
	}
	return &openapi.ToolDefinition{
		Digest: d.Digest, Description: d.Description,
		InputSchema: string(d.InputSchema), FirstSeenAt: d.FirstSeenAt,
	}
}

func otherDefinitions(kept map[string]domain.ToolDefinition, digests []string) *[]openapi.ToolDefinition {
	var out []openapi.ToolDefinition
	for _, digest := range digests {
		if d := renderedDefinition(kept, digest); d != nil {
			out = append(out, *d)
		}
	}
	if out == nil {
		return nil
	}
	return &out
}

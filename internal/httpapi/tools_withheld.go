package httpapi

import (
	"context"
	"fmt"
	"time"

	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
)

// withheldWindow is how far back the Curator's panel counts withheld runs.
const withheldWindow = 30 * 24 * time.Hour

// withheldAgentsListed bounds the agents named per tool; agentCount says the rest.
const withheldAgentsListed = 10

// ListWithheldTools counts, per tool awaiting a ruling, the distinct runs its
// absence was withheld from (NT-023), within what the caller classifies: every
// run for the platform's curator, the runs of their tool:classify scopes for
// anyone else, the same reach the panel's tools are drawn from.
func (s *Server) ListWithheldTools(
	ctx context.Context, _ openapi.ListWithheldToolsRequestObject,
) (openapi.ListWithheldToolsResponseObject, error) {
	filter, ok := withheldFilter(ctx, clockOr(s.clock).Now().Add(-withheldWindow).UTC())
	if !ok {
		return openapi.ListWithheldTools403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: forbidden(domain.PermToolClassify, domain.Scope{}),
		}, nil
	}
	withheld, err := s.store.WithheldTools(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("list withheld tools: %w", err)
	}
	items := make([]openapi.WithheldTool, 0, len(withheld))
	for _, w := range withheld {
		items = append(items, withheldItem(w))
	}
	return openapi.ListWithheldTools200JSONResponse{Since: filter.Since, Items: items}, nil
}

// withheldFilter is the window and the scopes the caller may count in. An
// empty scope list would filter nothing, so a caller whose grants yield none
// is refused rather than shown every run.
func withheldFilter(ctx context.Context, since time.Time) (domain.RunFilter, bool) {
	p, _ := auth.PrincipalFrom(ctx)
	if !p.CanAnywhere(domain.PermToolClassify) {
		return domain.RunFilter{}, false
	}
	filter := domain.RunFilter{Since: since}
	if p.Can(domain.PermToolClassify, adminScope) {
		return filter, true
	}
	filter.Scopes = p.ScopesFor(domain.PermToolClassify)
	return filter, len(filter.Scopes) > 0
}

func withheldItem(w domain.WithheldTool) openapi.WithheldTool {
	agents := make([]string, 0, min(len(w.Agents), withheldAgentsListed))
	for _, agent := range w.Agents[:min(len(w.Agents), withheldAgentsListed)] {
		agents = append(agents, string(agent))
	}
	return openapi.WithheldTool{
		ToolId: string(w.Tool), Runs: w.Runs, Agents: agents, AgentCount: len(w.Agents),
	}
}

package ledger

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/fuseone/agents/internal/domain"
)

// WithheldTools is the in-memory WithheldTools: the same distinct-run count,
// window on the planned step's time, scopes and simulation rule as Postgres.
func (m *Memory) WithheldTools(ctx context.Context, filter domain.RunFilter) ([]domain.WithheldTool, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	scoped := filter
	scoped.Since, scoped.Until = time.Time{}, time.Time{}
	runs := map[domain.ToolID]map[domain.RunID]bool{}
	agents := map[domain.ToolID]map[domain.AgentID]bool{}
	for id, steps := range m.runs {
		if len(steps) == 0 || isSimulated(steps) || !matches(steps[0], scoped) {
			continue
		}
		for _, step := range steps {
			for _, tool := range withheldAt(step, filter) {
				if runs[tool] == nil {
					runs[tool], agents[tool] = map[domain.RunID]bool{}, map[domain.AgentID]bool{}
				}
				runs[tool][id], agents[tool][step.AgentID] = true, true
			}
		}
	}
	return withheldTools(runs, agents), nil
}

// withheldAt is what one planned step inside the window withheld.
func withheldAt(step domain.Step, filter domain.RunFilter) []domain.ToolID {
	if step.Kind != domain.StepPlanned ||
		(!filter.Since.IsZero() && step.At.Before(filter.Since)) ||
		(!filter.Until.IsZero() && !step.At.Before(filter.Until)) {
		return nil
	}
	var p domain.PlannedPayload
	if json.Unmarshal(step.Payload, &p) != nil {
		return nil
	}
	out := make([]domain.ToolID, len(p.AwaitingRuling))
	for i, tool := range p.AwaitingRuling {
		out[i] = domain.ToolID(tool)
	}
	return out
}

// withheldTools orders the counts as Postgres does: most runs first, then by tool.
func withheldTools(runs map[domain.ToolID]map[domain.RunID]bool, agents map[domain.ToolID]map[domain.AgentID]bool) []domain.WithheldTool {
	out := make([]domain.WithheldTool, 0, len(runs))
	for tool, ids := range runs {
		w := domain.WithheldTool{Tool: tool, Runs: int64(len(ids))}
		for agent := range agents[tool] {
			w.Agents = append(w.Agents, agent)
		}
		slices.Sort(w.Agents)
		out = append(out, w)
	}
	slices.SortFunc(out, func(a, b domain.WithheldTool) int {
		if a.Runs != b.Runs {
			return int(b.Runs - a.Runs)
		}
		return compareTools(a.Tool, b.Tool)
	})
	return out
}

func compareTools(a, b domain.ToolID) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

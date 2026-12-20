package ledger

import (
	"context"
	"fmt"

	"github.com/fuseone/agents/internal/domain"
)

/*
WithheldTools counts, per tool, the distinct real runs whose planning withheld
it awaiting a ruling (NT-023), with the agents of those runs.

Read from the planned steps that carry the field, through a partial index on
exactly those steps (0134): a withheld tool is rare, and the planned steps are
the largest share of the ledger, so the scan touches only what it counts.
*/
func (p *Postgres) WithheldTools(ctx context.Context, filter domain.RunFilter) ([]domain.WithheldTool, error) {
	where, args := runFilterOn(filter, "at")
	where = whereAnd(whereAnd(whereAnd(where, "kind = 'planned'"), "payload ? 'awaitingRuling'"), realSteps)

	rows, err := p.pool.Query(ctx, `
		select tool, count(distinct run_id), array_agg(distinct agent_id order by agent_id)
		from run_steps, jsonb_array_elements_text(payload->'awaitingRuling') as withheld(tool)
		`+where+`
		group by tool
		order by count(distinct run_id) desc, tool`, args...)
	if err != nil {
		return nil, fmt.Errorf("withheld tools: %w", err)
	}
	defer rows.Close()

	var out []domain.WithheldTool
	for rows.Next() {
		var tool string
		var runs int64
		var agents []string
		if err := rows.Scan(&tool, &runs, &agents); err != nil {
			return nil, fmt.Errorf("withheld tools: %w", err)
		}
		w := domain.WithheldTool{Tool: domain.ToolID(tool), Runs: runs}
		for _, agent := range agents {
			w.Agents = append(w.Agents, domain.AgentID(agent))
		}
		out = append(out, w)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("withheld tools: %w", err)
	}
	return out, nil
}

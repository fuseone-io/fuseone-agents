package model

import (
	"fmt"

	"github.com/anthropics/anthropic-sdk-go"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

func (a *Anthropic) toolParams(in engine.PlanInput, offered names) ([]anthropic.ToolUnionParam, error) {
	declared := declaredUnavailable(in)
	out := make([]anthropic.ToolUnionParam, 0, len(in.Tools))
	for _, id := range describedTools(in) {
		if isContextReadTool(id) {
			out = append(out, contextReadToolParam(offered))
			continue
		}
		if a.tools == nil {
			// A rig with no schema view at all; production always has one.
			continue
		}
		_, desc, schema, ok := a.tools.Schema(id)
		if err := staleDeclaration(id, declared[id], ok); err != nil {
			return nil, err
		}
		if !ok {
			// Declared by the engine and still absent: planned around.
			continue
		}
		fields, required := propertiesOf(schema)
		tool := anthropic.ToolParam{
			Name:        offered.wire[id],
			Description: anthropic.String(desc),
			InputSchema: anthropic.ToolInputSchemaParam{Properties: fields, Required: required},
		}
		out = append(out, anthropic.ToolUnionParam{OfTool: &tool})
	}
	return append(out, finishToolParam(offered)), nil
}

/*
staleDeclaration is the catalogue moving between the engine's preflight and
request assembly, in either direction. A tool the engine saw that assembly
cannot describe would be silently omitted; a tool the engine declared absent
that assembly can describe again would be silently withheld — and the model
could finish the run without a tool it has back. Both abort before any HTTP,
and the retry's preflight classifies the new state (#150 review).
*/
func staleDeclaration(id domain.ToolID, declaredAbsent, describable bool) error {
	if !declaredAbsent && !describable {
		return fmt.Errorf(
			"model: tool %s vanished between the engine's preflight and request assembly", id)
	}
	if declaredAbsent && describable {
		return fmt.Errorf(
			"model: tool %s reappeared between the engine's preflight and request assembly", id)
	}
	return nil
}

/*
describedTools is the envelope less what is waiting for a ruling (NT-023).
Those tools are describable, so they are dropped before any schema lookup:
asked for, one would read as a declared absence that reappeared and abort a
request that is right to leave it out. They keep their wire names, so a
model that writes one anyway is read back as the tool and refused by the
Gate under contract.
*/
func describedTools(in engine.PlanInput) []domain.ToolID {
	if len(in.AwaitingRuling) == 0 {
		return in.Tools
	}
	withheld := make(map[domain.ToolID]bool, len(in.AwaitingRuling))
	for _, id := range in.AwaitingRuling {
		withheld[id] = true
	}
	out := make([]domain.ToolID, 0, len(in.Tools))
	for _, id := range in.Tools {
		if !withheld[id] {
			out = append(out, id)
		}
	}
	return out
}

func declaredUnavailable(in engine.PlanInput) map[domain.ToolID]bool {
	if len(in.Unavailable) == 0 {
		return nil
	}
	out := make(map[domain.ToolID]bool, len(in.Unavailable))
	for _, id := range in.Unavailable {
		out[id] = true
	}
	return out
}

func contextReadToolParam(offered names) anthropic.ToolUnionParam {
	tool := anthropic.ToolParam{
		Name:        offered.wire[domain.ToolContextRead],
		Description: anthropic.String(contextReadToolDescription),
		InputSchema: anthropic.ToolInputSchemaParam{Properties: contextReadToolSchema()},
	}
	return anthropic.ToolUnionParam{OfTool: &tool}
}

func finishToolParam(offered names) anthropic.ToolUnionParam {
	tool := anthropic.ToolParam{
		Name:        offered.wire[finishToolID],
		Description: anthropic.String(finishToolDescription),
		InputSchema: anthropic.ToolInputSchemaParam{Properties: finishToolSchema()},
	}
	return anthropic.ToolUnionParam{OfTool: &tool}
}

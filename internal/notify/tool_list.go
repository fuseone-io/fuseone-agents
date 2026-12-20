package notify

import (
	"context"
	"slices"
	"strings"

	"github.com/fuseone/agents/internal/domain"
)

// ToolSource is the tool list the notice joins.
type ToolSource interface {
	Tools(ctx context.Context) ([]domain.ToolEntry, error)
}

// ToolList is the console's tool list with the notice on it, so Studio can
// grant it like any other tool.
type ToolList struct{ base ToolSource }

func NewToolList(base ToolSource) *ToolList { return &ToolList{base: base} }

func (l *ToolList) Tools(ctx context.Context) ([]domain.ToolEntry, error) {
	var out []domain.ToolEntry
	if l.base != nil {
		base, err := l.base.Tools(ctx)
		if err != nil {
			return nil, err
		}
		out = slices.DeleteFunc(slices.Clone(base), func(e domain.ToolEntry) bool { return e.ID == domain.ToolNotify })
	}
	out = append(out, ToolEntry())
	slices.SortFunc(out, func(a, b domain.ToolEntry) int { return strings.Compare(string(a.ID), string(b.ID)) })
	return out, nil
}

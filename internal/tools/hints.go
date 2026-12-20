package tools

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/fuseone/agents/internal/domain"
)

// hintsOf keeps what a server says about its tool (NT-024): the two
// annotations a suggestion is drawn from. Kept on the entry and published, so
// the console can suggest; never in the digest, so a ruling never rests on
// them.
func hintsOf(t *mcp.Tool) domain.ToolHints {
	if t.Annotations == nil {
		return domain.ToolHints{}
	}
	hints := domain.ToolHints{ReadOnly: t.Annotations.ReadOnlyHint}
	if d := t.Annotations.DestructiveHint; d != nil {
		stated := *d
		hints.Destructive = &stated
	}
	return hints
}

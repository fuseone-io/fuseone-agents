package memory

import (
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

// Scope answers where a tool this layer serves belongs (NT-019). Memory's find and suggest are
// the platform's own, so they are the installation's and every scope reaches
// them: declared here, explicitly, because only this layer knows it serves
// them. Anything else is the layer below's to answer.
func (l *Layer) Scope(id domain.ToolID) (domain.Scope, bool) {
	if id == domain.ToolMemoryFind || id == domain.ToolMemorySuggest {
		return domain.Scope{Company: domain.Installation}, true
	}
	if l.catalog == nil {
		return domain.Scope{}, false
	}
	return l.catalog.Scope(id)
}

// Reach answers where a tool may be used (NT-020): this layer's own tools as
// Scope says, and anything else as the layer below answers it, shared areas
// included.
func (l *Layer) Reach(id domain.ToolID) (domain.ToolReach, bool) {
	if id == domain.ToolMemoryFind || id == domain.ToolMemorySuggest {
		return domain.ReachOf(domain.Scope{Company: domain.Installation}), true
	}
	if l.catalog == nil {
		return domain.ToolReach{}, false
	}
	return engine.ReachThrough(l.catalog, id)
}

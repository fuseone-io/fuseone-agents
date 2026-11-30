package engine

import "github.com/fuseone/agents/internal/domain"

// placed is p with where its tool belongs, read once from the catalogue. Every
// proposal that reaches decide passes through here, so the Gate rules on the
// scope the ledger then records (NT-019).
func (r *Runner) placed(p Proposal) Proposal {
	p.toolScope, _ = r.deps.Catalog.Scope(p.Tool)
	if reach, ok := ReachThrough(r.deps.Catalog, p.Tool); ok && reach.Origin == p.toolScope {
		p.toolShared = reach.Shared
	}
	return p
}

// ReachThrough is a tool's reach as a catalogue answers it: its Reach when it
// is a Reacher, else its scope alone. Every layer that wraps another answers
// Reach through this, so the shared areas cross the whole stack.
func ReachThrough(c Catalog, id domain.ToolID) (domain.ToolReach, bool) {
	if reacher, ok := c.(Reacher); ok {
		return reacher.Reach(id)
	}
	scope, ok := c.Scope(id)
	return domain.ReachOf(scope), ok
}

// Reacher is a catalogue that also says which areas a tool is shared with
// (NT-020). Optional: a catalogue without it shares nothing.
type Reacher interface {
	Reach(domain.ToolID) (domain.ToolReach, bool)
}

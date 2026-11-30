package domain

// ToolReach is where a tool may be used (NT-020): the scope it belongs to,
// and the areas its origin shares it with. A run reaches the tool when either
// contains the run's scope. With no shared areas it is exactly its origin.
type ToolReach struct {
	Origin Scope
	// Shared are areas of the origin's company that also use the tool. Each
	// reaches its own area and nothing beside it.
	Shared []Scope
}

// ReachOf is a tool reached from its origin alone, as every tool was before
// tools could be shared.
func ReachOf(origin Scope) ToolReach { return ToolReach{Origin: origin} }

// Reaches says whether a run in scope may use the tool.
func (r ToolReach) Reaches(scope Scope) bool {
	if r.Origin.Contains(scope) {
		return true
	}
	for _, shared := range r.Shared {
		if shared.Area != "" && shared.Contains(scope) {
			return true
		}
	}
	return false
}

// Reach is where the entry's tool may be used: its scope and its shared areas.
func (e ToolEntry) Reach() ToolReach { return ToolReach{Origin: e.Scope, Shared: e.Shared} }

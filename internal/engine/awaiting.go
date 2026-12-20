package engine

import "github.com/fuseone/agents/internal/domain"

/*
awaitingRuling is the offered tools nobody has classified, or whose ruling went
stale, that this worker could otherwise describe (NT-023, decision 1).

The effect is read from the same view the Gate rules on, once per tool for the
whole planning (onceEach), so a ruling that reaches this worker mid-run is
offered at the next planning and never splits one planning in two. A
tool already declared unavailable is not here: its server is gone, and no
ruling would bring it back. Platform tools are classified by the platform and
never in question. With no schema view wired, nothing is withheld, as nothing
is reported unavailable.

Withholding saves the turn the Gate would refuse. It is not the control: a
model that names the tool anyway meets checkContract, as before.
*/
func (r *Runner) awaitingRuling(offered, unavailable []domain.ToolID, effect effectView) []domain.ToolID {
	if r.deps.Schemas == nil {
		return nil
	}
	gone := make(map[domain.ToolID]bool, len(unavailable))
	for _, id := range unavailable {
		gone[id] = true
	}
	var awaiting []domain.ToolID
	for _, id := range offered {
		if id.PlatformOwned() || gone[id] || effect(id).Valid() {
			continue
		}
		awaiting = append(awaiting, id)
	}
	return awaiting
}

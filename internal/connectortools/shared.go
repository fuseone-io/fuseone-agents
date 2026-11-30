package connectortools

import "github.com/fuseone/agents/internal/domain"

/*
The areas an instance is shared with (NT-020), and the reach they make.

Stored by area id in the instance's value. An instance shares only within its
own company and only from an area: anything else in the list reaches nothing,
whatever wrote it.
*/

func storedAreas(stored []string) []domain.AreaID {
	if len(stored) == 0 {
		return nil
	}
	out := make([]domain.AreaID, 0, len(stored))
	for _, area := range stored {
		out = append(out, domain.AreaID(area))
	}
	return out
}

func areasToStore(areas []domain.AreaID) []string {
	if len(areas) == 0 {
		return nil
	}
	out := make([]string, 0, len(areas))
	for _, area := range areas {
		out = append(out, string(area))
	}
	return out
}

// Reach is where the instance's tools may be used: its own scope, and the
// areas it is shared with, of its company, when it is stored at an area.
func (i Instance) Reach() domain.ToolReach {
	reach := domain.ReachOf(i.Scope)
	// A Vault is a credential source, and is never shared (NT-020).
	if i.Connector == "vault" || i.Scope.Area == "" || i.Scope.Company == domain.Installation {
		return reach
	}
	for _, area := range i.SharedWith {
		if area == "" || area == i.Scope.Area {
			continue
		}
		reach.Shared = append(reach.Shared, domain.Scope{Company: i.Scope.Company, Area: area})
	}
	return reach
}

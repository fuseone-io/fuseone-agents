package connectortools

import (
	"errors"
	"fmt"

	"github.com/fuseone/agents/internal/domain"
)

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

// ErrInvalidSharedWith is a list of areas the instance cannot be shared with.
var ErrInvalidSharedWith = errors.New("connector: invalid sharedWith")

/*
ValidateSharedWith refuses a list the reach would read differently from how it
was written (NT-020): any area at all on an instance that is not stored at an
area, or on a Vault, which is never shared; an empty entry, the instance's own
area, an area twice, or one not written as the platform keeps it. Whether each
area is registered needs the store, and is the writer's to ask.
*/
func ValidateSharedWith(i Instance) error {
	if len(i.SharedWith) == 0 {
		return nil
	}
	if i.Connector == "vault" {
		return fmt.Errorf("%w: a Vault is never shared", ErrInvalidSharedWith)
	}
	if i.Scope.Area == "" || i.Scope.Company == domain.Installation {
		return fmt.Errorf("%w: only an instance stored at an area is shared", ErrInvalidSharedWith)
	}
	seen := make(map[domain.AreaID]bool, len(i.SharedWith))
	for _, area := range i.SharedWith {
		if err := sharedEntry(area, i.Scope.Area, seen); err != nil {
			return err
		}
		seen[area] = true
	}
	return nil
}

func sharedEntry(area, own domain.AreaID, seen map[domain.AreaID]bool) error {
	folded, err := domain.NormalizeAreaID(string(area))
	switch {
	case err != nil:
		return fmt.Errorf("%w: area %q: %w", ErrInvalidSharedWith, area, err)
	case folded != area:
		return fmt.Errorf("%w: area %q: the identifier is %q", ErrInvalidSharedWith, area, folded)
	case area == own:
		return fmt.Errorf("%w: area %q is the instance's own", ErrInvalidSharedWith, area)
	case seen[area]:
		return fmt.Errorf("%w: area %q is listed twice", ErrInvalidSharedWith, area)
	}
	return nil
}

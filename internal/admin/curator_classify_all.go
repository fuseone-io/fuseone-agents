package admin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

/*
Several rulings from one confirmation (bulk classification).

Each ruling is made at its own level, as its door authorized it, and the batch
is written all or nothing: a curator who confirmed forty rulings must not be
left with some recorded and nothing to say which. Each is still its own act in
the trail.
*/

// RulingWrite is one ruling of a batch, where it is stored and recorded, and
// what must still hold when it is written.
type RulingWrite struct{ w rulingWrite }

// PlatformRuling is the platform's ruling, the ceiling, recorded at scope.
func PlatformRuling(scope domain.Scope, ruling domain.ToolClassification) RulingWrite {
	return RulingWrite{rulingWrite{audit: scope, kind: settings.ScopeInstallation, ruling: ruling}}
}

// OwnerRuling is the owner's ruling, on the exact server row its door read:
// the batch holds that row, and a server moved meanwhile refuses the batch.
func OwnerRuling(owner ToolOwner, ruling domain.ToolClassification) (RulingWrite, error) {
	if !strings.HasPrefix(string(ruling.Tool), owner.Server+".") {
		return RulingWrite{}, fmt.Errorf("admin: %s is not a tool of %s", ruling.Tool, owner.Server)
	}
	return RulingWrite{rulingWrite{
		audit: owner.At.Audit, kind: owner.At.Kind, stored: owner.At.Stored, ruling: ruling,
		hold: func(ctx context.Context, tx settings.DB) error {
			_, err := lockMCPServerAt(ctx, tx, owner.At, owner.Server)
			return err
		},
	}}, nil
}

// ErrRulingRepeated is a batch ruling on the same tool twice: which of the
// two it meant is not the store's to guess.
var ErrRulingRepeated = errors.New("admin: a batch rules on each tool once")

// ClassifyAll records every ruling of the batch, or none.
func (c *Curator) ClassifyAll(ctx context.Context, batch []RulingWrite) error {
	writes := make([]rulingWrite, len(batch))
	seen := make(map[domain.ToolID]bool, len(batch))
	for i, r := range batch {
		if seen[r.w.ruling.Tool] {
			return fmt.Errorf("%w: %s", ErrRulingRepeated, r.w.ruling.Tool)
		}
		seen[r.w.ruling.Tool] = true
		writes[i] = r.w
	}
	return c.storeRulings(ctx, writes)
}

// byTool is the order writes are applied in: by tool, so by server.
func byTool(writes []rulingWrite) []int {
	order := make([]int, len(writes))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return strings.Compare(string(writes[a].ruling.Tool), string(writes[b].ruling.Tool))
	})
	return order
}

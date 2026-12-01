package connectortools

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/ticket"
)

var (
	// ErrAttemptOutOfReach: the stored instance no longer reaches the call's scope.
	ErrAttemptOutOfReach = errors.New("connector: the instance no longer reaches the call")
	// ErrAttemptAuthorityChanged: the instance is gone, disabled, or another connector.
	ErrAttemptAuthorityChanged = errors.New("connector: the instance's authority changed")
	// ErrAttemptFenceRead: the fence could not read the row it locks.
	ErrAttemptFenceRead = errors.New("connector: the attempt fence could not read the instance")
)

/*
GraviteeAttemptFence admits the first Gravitee attempt of an execution (NT-020,
the attempt fence).

It locks the instance's row `for share` in the transaction that creates the
attempt, so a write that removes an area or moves the instance waits for the
attempt to commit and then counts it; and an attempt that comes after such a
write waits for it, and reads the row as written. It reads that row, never a
worker's copy, which can hold an old reach for 30 seconds.
*/
type GraviteeAttemptFence struct{}

// Admit refuses an attempt the locked row does not authorize.
func (GraviteeAttemptFence) Admit(ctx context.Context, q ticket.Querier, attempt ticket.ExternalAttemptInput) error {
	if q == nil {
		return fmt.Errorf("%w: there is no transaction to lock it in", ErrAttemptFenceRead)
	}
	instance, err := lockedInstance(ctx, q, attempt.Instance)
	if err != nil {
		return err
	}
	if instance.Connector != "gravitee" || !instance.Enabled {
		return fmt.Errorf("%w: %s", ErrAttemptAuthorityChanged, attempt.Instance)
	}
	if !instance.Reach().Reaches(attempt.Scope) {
		return fmt.Errorf("%w: %s", ErrAttemptOutOfReach, attempt.Instance)
	}
	return nil
}

// lockedInstance reads the instance's row under a share lock, by name, which
// is unique across scopes.
func lockedInstance(ctx context.Context, q ticket.Querier, name string) (Instance, error) {
	row := settings.Setting{Kind: settings.KindConnectorInstance, Name: name}
	var kind, company, area string
	err := q.QueryRow(ctx, `
		select scope_kind, company_id, area_id, value, enabled from settings
		where kind = $1 and name = $2
		for share`, string(settings.KindConnectorInstance), name).
		Scan(&kind, &company, &area, &row.Value, &row.Enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return Instance{}, fmt.Errorf("%w: %s is not stored", ErrAttemptAuthorityChanged, name)
	}
	if err != nil {
		return Instance{}, fmt.Errorf("%w: %w", ErrAttemptFenceRead, err)
	}
	row.ScopeKind = settings.ScopeKind(kind)
	row.Scope = domain.Scope{Company: domain.CompanyID(company), Area: domain.AreaID(area)}
	instance, err := SettingInstance(row)
	if err != nil {
		return Instance{}, fmt.Errorf("%w: %w", ErrAttemptFenceRead, err)
	}
	return instance, nil
}

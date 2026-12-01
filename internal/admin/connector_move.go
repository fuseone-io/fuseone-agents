package admin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

var (
	// ErrConnectorMoveNeedsIfMatch is a move with no precondition: it takes an
	// instance away from every scope that uses it, so it is made against the
	// revision read.
	ErrConnectorMoveNeedsIfMatch = errors.New("admin: moving a connector instance needs If-Match")
	// ErrMoveTargetInvalid is a target that is not the installation, a
	// registered company or a registered area, or is where the instance is.
	ErrMoveTargetInvalid = errors.New("admin: the target is not a scope the instance can move to")
	// ErrMoveSharedAreas is a list of areas with access the target cannot keep.
	ErrMoveSharedAreas = errors.New("admin: the target cannot keep the areas with access")
	// ErrMoveBreaksBinding is a binding the set would no longer satisfy after
	// the move: the instance's own, or one bound to it when it is a Vault.
	ErrMoveBreaksBinding = errors.New("admin: the move breaks a binding")
)

// ConnectorMove moves a connector instance to another scope (NT-020, part 2).
type ConnectorMove struct {
	By domain.UserID
	// Audit is the platform's scope, which made the move.
	Audit  domain.Scope
	Name   string
	ToKind settings.ScopeKind
	To     domain.Scope
	Expect domain.IfMatch
	// Strand moves the instance even when published agents it reaches now
	// would no longer reach it; their runs are then blocked by the Gate.
	Strand bool
}

/*
MoveConnectorInstance stores an instance at another scope, in any direction, in
one transaction. It takes the name, guards both keys, and reveals the row for
update: the row's exclusive lock is what a Gravitee attempt being created waits
on, so the attempts counted below are every one the old reach admitted (the
attempt fence). Every refusal comes before the first write. The token opens only
at the key it was sealed under, so it is revealed there and sealed again at the
target; the value, areas with access included, is carried as it is.
*/
func (c *ConnectorInstances) MoveConnectorInstance(ctx context.Context, m ConnectorMove) (domain.Revision, error) {
	if !m.Expect.Present() {
		return "", ErrConnectorMoveNeedsIfMatch
	}
	toStored, toRuntime, err := connectorScopes(m.ToKind, m.To)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrMoveTargetInvalid, err)
	}
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("admin: begin the move: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	stored, err := c.lockConnectorForMove(ctx, tx, m, toStored)
	if err != nil {
		return "", err
	}
	if err := c.judgeConnectorMove(ctx, tx, m, stored, toRuntime); err != nil {
		return "", err
	}
	moved := stored
	moved.ScopeKind, moved.Scope, moved.UpdatedBy = m.ToKind, toStored, string(m.By)
	if err := c.settings.DeleteTx(ctx, tx, stored.ScopeKind, stored.Scope, settings.KindConnectorInstance, m.Name); err != nil {
		return "", err
	}
	if err := c.settings.PutTx(ctx, tx, moved); err != nil {
		return "", err
	}
	if err := recordConnectorMove(ctx, tx, m, connectorRuntime(stored), toRuntime); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("admin: commit the move: %w", err)
	}
	return c.connectorRevised(domain.IfMatch{}).of(moved), nil
}

// lockConnectorForMove takes the name, guards the stored key and the target's,
// and reveals the instance for update, answering the precondition against it.
func (c *ConnectorInstances) lockConnectorForMove(
	ctx context.Context, tx settings.DB, m ConnectorMove, toStored domain.Scope,
) (settings.Setting, error) {
	if _, err := tx.Exec(ctx,
		`select pg_advisory_xact_lock(hashtextextended('connector_instance:' || $1, 0))`, m.Name); err != nil {
		return settings.Setting{}, fmt.Errorf("admin: lock the connector name %s: %w", m.Name, err)
	}
	from, err := connectorKey(ctx, tx, m.Name)
	if err != nil {
		return settings.Setting{}, err
	}
	for _, key := range []settings.Setting{from, {ScopeKind: m.ToKind, Scope: toStored, Kind: settings.KindConnectorInstance, Name: m.Name}} {
		if err := settings.GuardTx(ctx, tx, key); err != nil {
			return settings.Setting{}, err
		}
	}
	stored, err := c.settings.RevealTx(ctx, tx, from.ScopeKind, from.Scope, settings.KindConnectorInstance, m.Name)
	if errors.Is(err, settings.ErrNotFound) {
		return settings.Setting{}, fmt.Errorf("%w: %s", ErrConnectorInstanceUnknown, m.Name)
	}
	if err != nil {
		return settings.Setting{}, err
	}
	if current := c.connectorRevised(m.Expect).of(stored); !m.Expect.Allows(true, current) {
		return settings.Setting{}, &domain.StaleError{Current: current}
	}
	return stored, nil
}

// connectorKey is where the instance is stored: its name is unique across scopes.
func connectorKey(ctx context.Context, tx settings.DB, name string) (settings.Setting, error) {
	key := settings.Setting{Kind: settings.KindConnectorInstance, Name: name}
	var kind, company, area string
	err := tx.QueryRow(ctx, `select scope_kind, company_id, area_id from settings where kind = $1 and name = $2`,
		string(settings.KindConnectorInstance), name).Scan(&kind, &company, &area)
	if errors.Is(err, pgx.ErrNoRows) {
		return key, fmt.Errorf("%w: %s", ErrConnectorInstanceUnknown, name)
	}
	if err != nil {
		return key, fmt.Errorf("admin: find connector instance %s: %w", name, err)
	}
	key.ScopeKind = settings.ScopeKind(kind)
	key.Scope = domain.Scope{Company: domain.CompanyID(company), Area: domain.AreaID(area)}
	return key, nil
}

func connectorRuntime(stored settings.Setting) domain.Scope {
	_, runtime, err := connectorScopes(stored.ScopeKind, stored.Scope)
	if err != nil {
		return stored.Scope
	}
	return runtime
}

func recordConnectorMove(ctx context.Context, tx settings.DB, m ConnectorMove, from, to domain.Scope) error {
	detail := map[string]string{"from": connectorScopePath(from), "to": connectorScopePath(to)}
	for _, at := range []domain.Scope{from, to} {
		if err := Record(ctx, tx, Event{
			Principal: m.By, Scope: at, Action: "connector_instance.moved", Target: m.Name, Detail: detail,
		}); err != nil {
			return err
		}
	}
	return nil
}

func connectorScopePath(s domain.Scope) string {
	if s.Company == domain.Installation {
		return "installation"
	}
	return strings.TrimSuffix(string(s.Company)+"/"+string(s.Area), "/")
}

// sharedTheTargetCannotKeep is every area with access the target refuses: all
// of them when it is not an area, any of another company, and the target area.
func sharedTheTargetCannotKeep(shared []domain.AreaID, from, to domain.Scope) []domain.AreaID {
	if len(shared) == 0 {
		return nil
	}
	if to.Area == "" || to.Company != from.Company {
		return slices.Clone(shared)
	}
	if slices.Contains(shared, to.Area) {
		return []domain.AreaID{to.Area}
	}
	return nil
}

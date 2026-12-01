package admin

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

// The refusals of a connector move (NT-020, part 2), judged in the move's
// transaction against the set as it would be after the move.

func (c *ConnectorInstances) judgeConnectorMove(
	ctx context.Context, tx settings.DB, m ConnectorMove, stored settings.Setting, to domain.Scope,
) error {
	instance, err := connectortools.SettingInstance(stored)
	if err != nil {
		return err
	}
	from := instance.Scope
	if err := judgeTarget(ctx, tx, from, to); err != nil {
		return err
	}
	if refused := sharedTheTargetCannotKeep(instance.SharedWith, from, to); len(refused) > 0 {
		return fmt.Errorf("%w: %s", ErrMoveSharedAreas, joinAreas(refused))
	}
	after := instance
	after.Scope = to
	if err := c.bindingsAfterMove(ctx, tx, after); err != nil {
		return err
	}
	if err := unsettledOutOfReach(ctx, tx, after); err != nil {
		return err
	}
	if m.Strand {
		return nil
	}
	return strandedByMove(ctx, tx, instance, after)
}

// judgeTarget refuses where the instance already is and a target nobody
// registered. The installation is always there.
func judgeTarget(ctx context.Context, tx settings.DB, from, to domain.Scope) error {
	if from == to {
		return fmt.Errorf("%w: the instance is already there", ErrMoveTargetInvalid)
	}
	if to.Company == domain.Installation {
		return nil
	}
	if err := registeredTarget(ctx, tx, to); err != nil {
		if errors.Is(err, ErrMoveTargetUnregistered) {
			return fmt.Errorf("%w: %w", ErrMoveTargetInvalid, err)
		}
		return err
	}
	return nil
}

// bindingsAfterMove judges every binding against the set with the instance
// moved: its own, and, when it is a Vault, every instance bound to it.
func (c *ConnectorInstances) bindingsAfterMove(ctx context.Context, tx settings.DB, moved connectortools.Instance) error {
	rows, err := c.settings.ListTx(ctx, tx, settings.KindConnectorInstance)
	if err != nil {
		return err
	}
	set := []connectortools.Instance{moved}
	for _, row := range rows {
		if row.Name == moved.Name {
			continue
		}
		other, err := connectortools.SettingInstance(row)
		if err != nil {
			return err
		}
		set = append(set, other)
	}
	if err := connectortools.ValidateBindings(set); err != nil {
		return fmt.Errorf("%w: %w", ErrMoveBreaksBinding, err)
	}
	return nil
}

// unsettledOutOfReach refuses unsettled Gravitee attempts the moved instance
// would no longer reach. Read under the row's exclusive lock (the attempt fence).
func unsettledOutOfReach(ctx context.Context, tx settings.DB, moved connectortools.Instance) error {
	rows, err := tx.Query(ctx, `
		select company_id, area_id, count(*) from governed_external_attempts
		where attempt_kind = 'gravitee.accept_subscription' and not settled and instance_name = $1
		group by company_id, area_id`, moved.Name)
	if err != nil {
		return fmt.Errorf("admin: read the unsettled attempts: %w", err)
	}
	defer rows.Close()
	reach, out := moved.Reach(), 0
	for rows.Next() {
		var company, area string
		var count int
		if err := rows.Scan(&company, &area, &count); err != nil {
			return err
		}
		if !reach.Reaches(domain.Scope{Company: domain.CompanyID(company), Area: domain.AreaID(area)}) {
			out += count
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if out > 0 {
		return &UnsettledAttempts{Count: out}
	}
	return nil
}

// strandedByMove is every published agent the instance reaches now and would
// not after the move, by the instance's tools.
func strandedByMove(ctx context.Context, tx settings.DB, before, after connectortools.Instance) error {
	named, err := currentAgentsNaming(ctx, tx, toolPrefix(before))
	if err != nil {
		return err
	}
	was, will := before.Reach(), after.Reach()
	var stranded []StrandedAgent
	for _, agent := range named {
		if was.Reaches(agent.Scope) && !will.Reaches(agent.Scope) {
			stranded = append(stranded, agent)
		}
	}
	if len(stranded) > 0 {
		return &MoveStrandsAgents{Agents: stranded}
	}
	return nil
}

func joinAreas(areas []domain.AreaID) string {
	names := make([]string, len(areas))
	for i, area := range areas {
		names[i] = string(area)
	}
	return strings.Join(names, ", ")
}

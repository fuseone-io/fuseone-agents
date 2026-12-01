package admin

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

/*
Writing the areas an instance is shared with (NT-020, release 2).

Omitted, the stored list is kept; an empty list removes every area. The areas
are judged three times: by their form before the transaction, by their
registration inside it, and, for the ones removed, by the published agents they
would leave without the instance's tools.
*/

// UnsettledAttempts refuses removing an area where unsettled Gravitee attempts
// were made: settling one resolves the instance from that area, which would no
// longer reach it. Counted while the write holds the instance's row, which an
// attempt being created locks too (NT-020, the attempt fence).
type UnsettledAttempts struct{ Count int }

func (e *UnsettledAttempts) Error() string {
	return fmt.Sprintf("admin: %d unsettled attempt(s) were made from an area this write removes", e.Count)
}

// sharedChange is what a write does to the areas an instance is shared with,
// and the tool prefixes an agent of a removed area may name: the stored
// connector's and the written one's, since the PUT may change the connector.
type sharedChange struct {
	added, removed []domain.AreaID
	prefixes       []string
}

// sharedAfter is the instance as it will be stored: with the list requested,
// or with the one stored when none was.
func sharedAfter(
	stored settings.Setting, instance connectortools.Instance, requested *[]domain.AreaID,
) (connectortools.Instance, sharedChange, error) {
	var held []domain.AreaID
	prefixes := []string{toolPrefix(instance)}
	if stored.Kind != "" {
		was, err := connectortools.SettingInstance(stored)
		if err != nil {
			return instance, sharedChange{}, err
		}
		held = was.SharedWith
		if was.Connector != instance.Connector {
			prefixes = append(prefixes, toolPrefix(was))
		}
	}
	if requested == nil {
		instance.SharedWith = held
		return instance, sharedChange{prefixes: prefixes}, nil
	}
	instance.SharedWith = slices.Clone(*requested)
	return instance, sharedChange{
		added: without(*requested, held), removed: without(held, *requested), prefixes: prefixes,
	}, nil
}

func toolPrefix(i connectortools.Instance) string { return i.Connector + "." + i.Name + "." }

func without(from, these []domain.AreaID) []domain.AreaID {
	var out []domain.AreaID
	for _, area := range from {
		if !slices.Contains(these, area) {
			out = append(out, area)
		}
	}
	return out
}

func (s sharedChange) record(detail map[string]any) {
	if len(s.added) > 0 {
		detail["sharedAdded"] = s.added
	}
	if len(s.removed) > 0 {
		detail["sharedRemoved"] = s.removed
	}
}

// registeredAreas refuses an area its company does not register.
func registeredAreas(ctx context.Context, tx settings.DB, company domain.CompanyID, areas []domain.AreaID) error {
	if len(areas) == 0 {
		return nil
	}
	names := make([]string, len(areas))
	for i, area := range areas {
		names[i] = string(area)
	}
	var missing []string
	err := tx.QueryRow(ctx, `
		select coalesce(array_agg(a order by a), '{}') from unnest($2::text[]) a
		where not exists (select 1 from scopes s join companies c using (company_id)
		                  where s.company_id = $1 and s.area_id = a and c.archived_at is null)`,
		string(company), names).Scan(&missing)
	if err != nil {
		return fmt.Errorf("admin: read the areas' registration: %w", err)
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: %s registers no area %s", connectortools.ErrInvalidSharedWith,
			company, strings.Join(missing, ", "))
	}
	return nil
}

// refuseRemoval answers what removing areas leaves behind: unsettled attempts
// made from them, always, and the published agents there that name the
// instance's tools, under the stored connector or the written one, unless the
// write strands them. It runs after the write, so the instance's row is held.
func refuseRemoval(
	ctx context.Context, tx settings.DB, at instanceAt, change sharedChange, strand bool,
) error {
	if len(change.removed) == 0 {
		return nil
	}
	if err := unsettledFrom(ctx, tx, at, change.removed); err != nil {
		return err
	}
	if strand {
		return nil
	}
	company := at.company
	var stranded []StrandedAgent
	for _, prefix := range change.prefixes {
		named, err := currentAgentsNaming(ctx, tx, prefix)
		if err != nil {
			return err
		}
		for _, agent := range named {
			if agent.Scope.Company == company && slices.Contains(change.removed, agent.Scope.Area) &&
				!slices.ContainsFunc(stranded, func(a StrandedAgent) bool { return a.Agent == agent.Agent }) {
				stranded = append(stranded, agent)
			}
		}
	}
	if len(stranded) > 0 {
		return &MoveStrandsAgents{Agents: stranded}
	}
	return nil
}

// instanceAt names an instance by its name and its company.
type instanceAt struct {
	name    string
	company domain.CompanyID
}

// UnsettledAttemptsSQL counts the unsettled Gravitee attempts an instance made
// from some areas of its company. Read while the write holds the instance's
// row, so it is served by a partial index, never a scan of every attempt.
const UnsettledAttemptsSQL = `
	select count(*) from governed_external_attempts
	where attempt_kind = 'gravitee.accept_subscription' and not settled
	  and instance_name = $1 and company_id = $2 and area_id = any($3::text[])`

func unsettledFrom(ctx context.Context, tx settings.DB, at instanceAt, removed []domain.AreaID) error {
	names := make([]string, len(removed))
	for i, area := range removed {
		names[i] = string(area)
	}
	var count int
	if err := tx.QueryRow(ctx, UnsettledAttemptsSQL, at.name, string(at.company), names).Scan(&count); err != nil {
		return fmt.Errorf("admin: read the unsettled attempts: %w", err)
	}
	if count > 0 {
		return &UnsettledAttempts{Count: count}
	}
	return nil
}

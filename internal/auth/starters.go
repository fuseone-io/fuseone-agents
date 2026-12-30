package auth

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/fuseone/agents/internal/domain"
)

/*
StartersNamed lists who may be named to ask in a conversation (NT-026): the people holding
run:trigger in the scope given, in a scope above it, or in an area inside it, with the
names a person would recognise.

Above, because a company's Author may start every area's agents. Inside, because a
company's conversation with no agent of its own reaches several areas' agents, and an
Author of one of them may start that one from it. For an area the second direction is the
area itself, so the agent's own scope asks only the first.

People only, enabled ones only, by the permission rather than by a role name. Nothing about
them beyond the id and the display: this answers a picker and a save, not the directory.

The two directions hold for a company or an area. Asked about the installation, it answers
the installation's own grants only: an installation conversation announces and starts
nothing, so nobody is named to ask there.
*/
func (p *Postgres) StartersNamed(ctx context.Context, scope domain.Scope) ([]Eligible, error) {
	return startersOn(ctx, p.pool, scope)
}

// StartersNamedIn is the same answer read inside a caller's transaction: a save judging
// the people it adds, under a lock, needs no connection beyond its own.
func (p *Postgres) StartersNamedIn(ctx context.Context, tx pgx.Tx, scope domain.Scope) ([]Eligible, error) {
	return startersOn(ctx, tx, scope)
}

// rowReader is a read the pool and a transaction both serve.
type rowReader interface {
	// args is any because this is pgx's own signature.
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func startersOn(ctx context.Context, q rowReader, scope domain.Scope) ([]Eligible, error) {
	held := make([]string, 0)
	for _, one := range domain.RolesAllowing(domain.PermRunTrigger) {
		held = append(held, string(one))
	}
	rows, err := q.Query(ctx, `
		select distinct g.principal_id, coalesce(pr.display, g.principal_id)
		from role_grants g
		join principals pr on pr.principal_id = g.principal_id
		where g.role = any($1)
		  and pr.disabled_at is null
		  and pr.kind = 'user'
		  and (
		        (g.company_id = $2 and g.area_id = '')
		     or (g.company_id = $3 and (g.area_id = '' or $4 = '' or g.area_id = $4))
		  )
		order by g.principal_id`,
		held, string(domain.Installation), string(scope.Company), string(scope.Area))
	if err != nil {
		return nil, fmt.Errorf("auth: people who may start in %s: %w", scope, err)
	}
	defer rows.Close()

	var who []Eligible
	for rows.Next() {
		var one Eligible
		if err := rows.Scan(&one.ID, &one.Display); err != nil {
			return nil, err
		}
		who = append(who, one)
	}
	return who, rows.Err()
}

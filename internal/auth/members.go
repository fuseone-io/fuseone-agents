package auth

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/fuseone/agents/internal/domain"
)

/*
MembersNamed lists who may be named to ask in a conversation (NT-026, Revision 1): the
people holding any role in the scope given, in a scope above it, or in an area inside it,
with the names a person would recognise.

Above, because a company's people are an area's people too. Inside, because a company's
conversation reaches its areas' agents, and somebody of one area may ask there. Any role,
because asking needs no permission: an agent's area says who maintains it, not who uses it.

People only, enabled ones only. A service account or an agent is not somebody a mention runs
for, so it is never offered. Nothing about them beyond the id and the display: this answers
a picker and a save, not the directory.

The two directions hold for a company or an area. Asked about the installation, it answers
the installation's own grants only: an installation conversation announces and starts
nothing, so nobody is named to ask there.
*/
func (p *Postgres) MembersNamed(ctx context.Context, scope domain.Scope) ([]Eligible, error) {
	return membersOn(ctx, p.pool, scope)
}

// MembersNamedIn is the same answer read inside a caller's transaction: a save judging
// the people it adds, under a lock, needs no connection beyond its own.
func (p *Postgres) MembersNamedIn(ctx context.Context, tx pgx.Tx, scope domain.Scope) ([]Eligible, error) {
	return membersOn(ctx, tx, scope)
}

// rowReader is a read the pool and a transaction both serve.
type rowReader interface {
	// args is any because this is pgx's own signature.
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func membersOn(ctx context.Context, q rowReader, scope domain.Scope) ([]Eligible, error) {
	rows, err := q.Query(ctx, `
		select distinct g.principal_id, coalesce(pr.display, g.principal_id)
		from role_grants g
		join principals pr on pr.principal_id = g.principal_id
		where pr.disabled_at is null
		  and pr.kind = 'user'
		  and (
		        (g.company_id = $1 and g.area_id = '')
		     or (g.company_id = $2 and (g.area_id = '' or $3 = '' or g.area_id = $3))
		  )
		order by g.principal_id`,
		string(domain.Installation), string(scope.Company), string(scope.Area))
	if err != nil {
		return nil, fmt.Errorf("auth: people of %s: %w", scope, err)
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

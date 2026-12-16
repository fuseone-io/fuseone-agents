package admin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/domain"
)

// ErrLapseClaimLost means another worker now owns the notice this one tried to
// finish.
var ErrLapseClaimLost = errors.New("admin: tool change notice claim lost")

/*
ToolLapses remembers which overtaken rulings people have been told about.

A ruling overtaken by a new definition is refused, and the only place that said
so was a screen nobody opens until an agent has stopped. What is refused is
still decided by the catalogue and the rulings; this holds only the telling.
*/
type ToolLapses struct{ pool *pgxpool.Pool }

func NewToolLapses(pool *pgxpool.Pool) *ToolLapses { return &ToolLapses{pool: pool} }

// ServerLapse is one server's overtaken rulings: one notice, however many of
// its tools changed.
type ServerLapse struct {
	Server string
	Scope  domain.Scope
	Tools  []ToolLapse
}

// ToolLapse is one tool, the definition that was judged and the one on offer.
type ToolLapse struct {
	Tool           domain.ToolID
	Ruled, Offered string
}

/*
Observe records what the catalogue says is overtaken now, and forgets what was
settled before anybody was told.

Read from the listing rather than noticed at publication, because a new
definition is not the only cause: withdrawing the platform's ruling can leave
an owner's older one in force. A change already announced keeps its row.
*/
func (l *ToolLapses) Observe(ctx context.Context, listed []domain.ToolEntry) error {
	var tools, ruled, offered, servers, companies, areas []string
	for _, e := range listed {
		// Off the surface no agent has the tool, so its change stops nobody.
		if !e.Stale || !e.OnSurface {
			continue
		}
		tools, ruled, offered = append(tools, string(e.ID)), append(ruled, e.RuledDigest), append(offered, e.Digest)
		servers = append(servers, e.Server)
		companies, areas = append(companies, string(e.Scope.Company)), append(areas, string(e.Scope.Area))
	}
	return pgx.BeginFunc(ctx, l.pool, func(tx pgx.Tx) error {
		if err := forgetSettled(ctx, tx, tools, ruled, offered); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			insert into tool_ruling_lapses (tool, ruled_digest, offered_digest, server, company_id, area_id)
			select * from unnest($1::text[], $2::text[], $3::text[], $4::text[], $5::text[], $6::text[])
			on conflict do nothing`,
			tools, ruled, offered, servers, companies, areas); err != nil {
			return fmt.Errorf("admin: record tool changes: %w", err)
		}
		return nil
	})
}

// forgetSettled drops what nobody was told about and no longer holds. A row
// under a live claim is left to the worker holding it.
func forgetSettled(ctx context.Context, tx pgx.Tx, tools, ruled, offered []string) error {
	if _, err := tx.Exec(ctx, `
		delete from tool_ruling_lapses l
		where l.announced_at is null and (l.lease_until is null or l.lease_until < now())
		  and not exists (
			select 1 from unnest($1::text[], $2::text[], $3::text[]) n(tool, ruled, offered)
			where n.tool = l.tool and n.ruled = l.ruled_digest and n.offered = l.offered_digest)`,
		tools, ruled, offered); err != nil {
		return fmt.Errorf("admin: forget settled tool changes: %w", err)
	}
	return nil
}

// Claim leases everything untold, grouped by server. Not skip-locked: two
// workers splitting one server's tools would send two messages about it.
func (l *ToolLapses) Claim(ctx context.Context, owner string, lease time.Duration) ([]ServerLapse, error) {
	rows, err := l.pool.Query(ctx, `
		with picked as (
			select tool, ruled_digest, offered_digest from tool_ruling_lapses
			where announced_at is null and (lease_until is null or lease_until < now())
			order by tool, ruled_digest, offered_digest
			for update
		), claimed as (
			update tool_ruling_lapses l
			   set lease_owner = $1, lease_until = now() + ($2::bigint * interval '1 millisecond')
			  from picked p
			 where l.tool = p.tool and l.ruled_digest = p.ruled_digest and l.offered_digest = p.offered_digest
			returning l.*
		)
		select server, company_id, area_id, tool, ruled_digest, offered_digest
		from claimed order by server, company_id, area_id, tool`, owner, lease.Milliseconds())
	if err != nil {
		return nil, fmt.Errorf("admin: claim tool changes: %w", err)
	}
	defer rows.Close()
	var out []ServerLapse
	for rows.Next() {
		var server, company, area, tool, ruled, offered string
		if err := rows.Scan(&server, &company, &area, &tool, &ruled, &offered); err != nil {
			return nil, fmt.Errorf("admin: claim tool changes: %w", err)
		}
		scope := domain.Scope{Company: domain.CompanyID(company), Area: domain.AreaID(area)}
		if n := len(out); n == 0 || out[n-1].Server != server || out[n-1].Scope != scope {
			out = append(out, ServerLapse{Server: server, Scope: scope})
		}
		last := &out[len(out)-1]
		last.Tools = append(last.Tools, ToolLapse{Tool: domain.ToolID(tool), Ruled: ruled, Offered: offered})
	}
	return out, rows.Err()
}

// MarkAnnounced finishes the claim after the message has left: every tool of
// the notice, or none when the claim passed to another worker.
func (l *ToolLapses) MarkAnnounced(ctx context.Context, told ServerLapse, owner string, at time.Time) error {
	return pgx.BeginFunc(ctx, l.pool, func(tx pgx.Tx) error {
		for _, one := range told.Tools {
			tag, err := tx.Exec(ctx, `
				update tool_ruling_lapses
				   set announced_at = $5, lease_owner = '', lease_until = null
				 where tool = $1 and ruled_digest = $2 and offered_digest = $3
				   and lease_owner = $4 and announced_at is null`,
				string(one.Tool), one.Ruled, one.Offered, owner, at.UTC())
			if err != nil {
				return fmt.Errorf("admin: mark the change of %s announced: %w", one.Tool, err)
			}
			if tag.RowsAffected() == 0 {
				return fmt.Errorf("%w: %s", ErrLapseClaimLost, one.Tool)
			}
		}
		return nil
	})
}

package admin

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/domain"
)

/*
ToolChangeNotices remembers which conversation heard about which changed tool.

Kept per conversation and not per change: that is what is delivered, so a
conversation that refused is owed the notice and the ones that heard are not.
*/
type ToolChangeNotices struct{ pool *pgxpool.Pool }

func NewToolChangeNotices(pool *pgxpool.Pool) *ToolChangeNotices {
	return &ToolChangeNotices{pool: pool}
}

// Room is one conversation as a notice is recorded against it: the configured
// connection and the conversation's id there.
type Room struct{ Channel, ID string }

// ServerChange is one server's tools that need review: one notice, however
// many of them changed.
type ServerChange struct {
	Server string
	Scope  domain.Scope
	Tools  []ToolChange
}

// ToolChange is one tool, the definition that was judged and the one on offer.
type ToolChange struct {
	Tool           domain.ToolID
	Ruled, Offered string
}

// ChangedTools groups a listing's overtaken rulings by server, in the order
// the servers appear. Off the surface no agent has the tool, so its change
// stops nobody.
func ChangedTools(listed []domain.ToolEntry) []ServerChange {
	var out []ServerChange
	at := map[string]int{}
	for _, e := range listed {
		if !e.Stale || !e.OnSurface {
			continue
		}
		i, seen := at[e.Server]
		if !seen {
			i = len(out)
			at[e.Server] = i
			out = append(out, ServerChange{Server: e.Server, Scope: e.Scope})
		}
		out[i].Tools = append(out[i].Tools, ToolChange{Tool: e.ID, Ruled: e.RuledDigest, Offered: e.Digest})
	}
	return out
}

/*
Reserve takes the changes this conversation has not heard, for one message.

Taken right before that message and for longer than sending one can last, so no
other worker sends it meanwhile. Empty when there is nothing to say: all heard,
being sent, or waiting after a failure. Rows are taken in one order, and a
worker that waited on another reads what that one left.
*/
func (n *ToolChangeNotices) Reserve(
	ctx context.Context, room Room, changes []ToolChange, owner string, lease time.Duration,
) ([]ToolChange, error) {
	tools, ruled, offered := columnsOf(changes)
	rows, err := n.pool.Query(ctx, `
		insert into tool_change_notices as n
			(channel, conversation, tool, ruled_digest, offered_digest, owner, not_before)
		select $1, $2, c.tool, c.ruled, c.offered, $6, now() + ($7::bigint * interval '1 millisecond')
		from unnest($3::text[], $4::text[], $5::text[]) c(tool, ruled, offered)
		order by c.tool, c.ruled, c.offered
		on conflict (channel, conversation, tool, ruled_digest, offered_digest) do update
			set owner = excluded.owner, not_before = excluded.not_before
			where n.sent_at is null and n.not_before < now()
		returning tool, ruled_digest, offered_digest`,
		room.Channel, room.ID, tools, ruled, offered, owner, lease.Milliseconds())
	if err != nil {
		return nil, fmt.Errorf("admin: reserve a tool change notice: %w", err)
	}
	owed, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ToolChange])
	if err != nil {
		return nil, fmt.Errorf("admin: reserve a tool change notice: %w", err)
	}
	return owed, nil
}

// Sent records that the conversation heard. Whoever holds the reservation now:
// the message left, and that stays true.
func (n *ToolChangeNotices) Sent(ctx context.Context, room Room, changes []ToolChange) error {
	tools, ruled, offered := columnsOf(changes)
	if _, err := n.pool.Exec(ctx, `
		update tool_change_notices n set sent_at = now()
		from unnest($3::text[], $4::text[], $5::text[]) c(tool, ruled, offered)
		where n.channel = $1 and n.conversation = $2
		  and n.tool = c.tool and n.ruled_digest = c.ruled and n.offered_digest = c.offered
		  and n.sent_at is null`, room.Channel, room.ID, tools, ruled, offered); err != nil {
		return fmt.Errorf("admin: record a tool change notice: %w", err)
	}
	return nil
}

// Retry gives a failed notice back, to be tried after a wait. Only the owner's
// own reservation: one that passed on is the other worker's to finish.
func (n *ToolChangeNotices) Retry(
	ctx context.Context, room Room, changes []ToolChange, owner string, after time.Duration,
) error {
	tools, ruled, offered := columnsOf(changes)
	if _, err := n.pool.Exec(ctx, `
		update tool_change_notices n set not_before = now() + ($7::bigint * interval '1 millisecond')
		from unnest($3::text[], $4::text[], $5::text[]) c(tool, ruled, offered)
		where n.channel = $1 and n.conversation = $2
		  and n.tool = c.tool and n.ruled_digest = c.ruled and n.offered_digest = c.offered
		  and n.owner = $6 and n.sent_at is null`,
		room.Channel, room.ID, tools, ruled, offered, owner, after.Milliseconds()); err != nil {
		return fmt.Errorf("admin: put back a tool change notice: %w", err)
	}
	return nil
}

func columnsOf(changes []ToolChange) (tools, ruled, offered []string) {
	for _, one := range changes {
		tools = append(tools, string(one.Tool))
		ruled, offered = append(ruled, one.Ruled), append(offered, one.Offered)
	}
	return tools, ruled, offered
}

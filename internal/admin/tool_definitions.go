package admin

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/fuseone/agents/internal/domain"
)

/*
keepDefinitions records each published definition under its digest, in the
publication's own transaction.

Never removed with the tool: a ruling outlives its catalogue row, and what it
judged has to outlive it too. Only what is not held yet is sent, because a
publication carries every tool of every server and almost none is new.
*/
func keepDefinitions(ctx context.Context, tx pgx.Tx, entries []domain.ToolEntry) error {
	byDigest := make(map[string]domain.ToolEntry, len(entries))
	digests := make([]string, 0, len(entries))
	for _, e := range entries {
		// A worker from before schemas were published sends none, and half a
		// definition would be shown as the whole of it.
		if e.Digest == "" || len(e.InputSchema) == 0 {
			continue
		}
		byDigest[e.Digest] = e
		digests = append(digests, e.Digest)
	}
	missing, err := definitionsNotKept(ctx, tx, digests)
	if err != nil || len(missing) == 0 {
		return err
	}
	ids, descriptions, schemas := make([]string, len(missing)), make([]string, len(missing)), make([]string, len(missing))
	for i, digest := range missing {
		e := byDigest[digest]
		ids[i], descriptions[i], schemas[i] = string(e.ID), e.Description, string(e.InputSchema)
	}
	if _, err := tx.Exec(ctx, `
		insert into tool_definitions (digest, tool, description, input_schema)
		select * from unnest($1::text[], $2::text[], $3::text[], $4::text[])
		on conflict (digest) do nothing`, missing, ids, descriptions, schemas); err != nil {
		return fmt.Errorf("admin: keep tool definitions: %w", err)
	}
	return nil
}

func definitionsNotKept(ctx context.Context, tx pgx.Tx, digests []string) ([]string, error) {
	rows, err := tx.Query(ctx, `
		select distinct d from unnest($1::text[]) d
		where not exists (select 1 from tool_definitions k where k.digest = d)`, digests)
	if err != nil {
		return nil, fmt.Errorf("admin: look for new tool definitions: %w", err)
	}
	missing, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("admin: look for new tool definitions: %w", err)
	}
	return missing, nil
}

// Definitions reads the definitions these digests name. One that was never
// kept, because it was replaced before this installation recorded them, is
// absent rather than an error.
func (c *Curator) Definitions(ctx context.Context, digests ...string) (map[string]domain.ToolDefinition, error) {
	rows, err := c.pool.Query(ctx, `
		select digest, tool, description, input_schema, first_seen_at
		from tool_definitions where digest = any($1)`, digests)
	if err != nil {
		return nil, fmt.Errorf("admin: read tool definitions: %w", err)
	}
	defer rows.Close()
	out := map[string]domain.ToolDefinition{}
	for rows.Next() {
		var (
			d            domain.ToolDefinition
			tool, schema string
		)
		if err := rows.Scan(&d.Digest, &tool, &d.Description, &schema, &d.FirstSeenAt); err != nil {
			return nil, fmt.Errorf("admin: read tool definitions: %w", err)
		}
		d.Tool, d.InputSchema = domain.ToolID(tool), []byte(schema)
		out[d.Digest] = d
	}
	return out, rows.Err()
}

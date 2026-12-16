package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/fuseone/agents/internal/domain"
)

// ToolOfferLease is how long a worker's definitions count after it last said
// it holds them. It renews every 30 seconds, so it can miss three.
const ToolOfferLease = ToolServerLease

/*
HoldToolOffers records which definition of each tool this worker was given.

A server may answer from two versions at once, so workers that connected
seconds apart hold different ones. The catalogue keeps one per tool, the last
published, and without this nobody could see that another worker refuses the
tool because its version was never reviewed.
*/
func (c *Curator) HoldToolOffers(ctx context.Context, holder string, entries []domain.ToolEntry) error {
	if holder == "" {
		return ErrNoHolder
	}
	offers := make(map[domain.ToolID]string, len(entries))
	for _, e := range entries {
		if e.Digest != "" {
			offers[e.ID] = e.Digest
		}
	}
	encoded, err := json.Marshal(offers)
	if err != nil {
		return fmt.Errorf("admin: encode the tools %s holds: %w", holder, err)
	}
	if _, err := c.pool.Exec(ctx, `
		insert into tool_offers (holder, offers, expires_at)
		values ($1, $2, now() + $3::interval)
		on conflict (holder) do update set offers = excluded.offers, expires_at = excluded.expires_at`,
		holder, encoded, ToolOfferLease); err != nil {
		return fmt.Errorf("admin: record the tools %s holds: %w", holder, err)
	}
	// Every restart comes back under another name.
	if _, err := c.pool.Exec(ctx, `delete from tool_offers where expires_at < now()`); err != nil {
		return fmt.Errorf("admin: forget the workers that are gone: %w", err)
	}
	return nil
}

// offeredDefinition is one definition a running worker holds.
type offeredDefinition struct{ digest, description string }

// offeredDefinitions is what the running workers hold, by tool. One whose text
// was never kept is left out: nobody could be shown what they are judging.
func offeredDefinitions(ctx context.Context, tx pgx.Tx) (map[domain.ToolID][]offeredDefinition, error) {
	rows, err := tx.Query(ctx, `
		select distinct o.tool, o.digest, d.description
		from tool_offers w, jsonb_each_text(w.offers) o(tool, digest)
		join tool_definitions d on d.digest = o.digest
		where w.expires_at > now()
		order by 1, 2`)
	if err != nil {
		return nil, fmt.Errorf("admin: read the tools the workers hold: %w", err)
	}
	defer rows.Close()
	out := map[domain.ToolID][]offeredDefinition{}
	for rows.Next() {
		var (
			tool string
			held offeredDefinition
		)
		if err := rows.Scan(&tool, &held.digest, &held.description); err != nil {
			return nil, fmt.Errorf("admin: read the tools the workers hold: %w", err)
		}
		out[domain.ToolID(tool)] = append(out[domain.ToolID(tool)], held)
	}
	return out, rows.Err()
}

/*
judgeEntry gives a listed tool what its ruling decides, if the ruling is about
every definition on offer.

One version nobody judged is refused by whichever worker holds it, so the tool
is awaiting review even while the others run it, and that version is the one
listed. A ruling with no digest was recorded before this was kept, and a
published tool with no digest has not been rediscovered since: neither is
evidence of a change, and reading either as one would refuse every tool on an
installation the day it upgrades.
*/
func judgeEntry(e *domain.ToolEntry, held []offeredDefinition, r domain.ToolClassification, ruled bool) {
	if e.Digest == "" {
		held = nil
	}
	review := offeredDefinition{e.Digest, e.Description}
	settled := !ruled || e.Digest == "" || r.Judged(e.Digest)
	for _, h := range held {
		if settled && ruled && !r.Judged(h.digest) {
			settled, review = false, h
		}
	}
	for _, h := range append([]offeredDefinition{{e.Digest, e.Description}}, held...) {
		if h.digest != "" && h.digest != review.digest && !slices.Contains(e.AlsoOffered, h.digest) {
			e.AlsoOffered = append(e.AlsoOffered, h.digest)
		}
	}
	e.Digest, e.Description = review.digest, review.description
	if !ruled {
		return
	}
	e.RuledDigest = r.Digest
	if !settled {
		e.Stale = true
		return
	}
	e.Effect, e.Untrusted = r.Effect, r.Untrusted
	e.CompensatedBy, e.Dedupe = r.CompensatedBy, r.Dedupe.Clone()
}

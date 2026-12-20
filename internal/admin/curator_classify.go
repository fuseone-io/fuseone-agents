package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

/*
Writing a ruling, at the platform's level or the owner's (NT-019).

A tool has at most two rulings, both named by the tool id and told apart by
the scope they are stored at: the platform's, the ceiling, at the
installation, and the owner's, at the scope where the tool's server is stored.
For a server of the installation the two are one row.
*/

// Classify records the platform's ruling and the fact that somebody made it.
//
// EffectUnknown is refused rather than stored: it is the zero value that makes
// an unclassified tool fail closed, and writing it deliberately would look
// like a decision when it is the absence of one.
func (c *Curator) Classify(ctx context.Context, scope domain.Scope, ruling domain.ToolClassification) error {
	return c.storeRuling(ctx, rulingWrite{
		audit: scope, kind: settings.ScopeInstallation, ruling: ruling,
	})
}

/*
ClassifyAsOwner records the owner's ruling, at the scope of the server the
door authorized.

The ruling lands on that exact row or nowhere. The server's row is held at the
key the door read, inside the write's transaction: a server removed and stored
again under the same name in another scope since then answers
ErrMCPServerUnknown, and its new owner does not inherit a ruling made by
somebody authorized for the old one.
*/
func (c *Curator) ClassifyAsOwner(ctx context.Context, owner ToolOwner, ruling domain.ToolClassification) error {
	write, err := OwnerRuling(owner, ruling)
	if err != nil {
		return err
	}
	return c.storeRuling(ctx, write.w)
}

// rulingWrite is one ruling, where it is stored and recorded, and what must
// still hold when it is written.
type rulingWrite struct {
	audit  domain.Scope
	kind   settings.ScopeKind
	stored domain.Scope
	ruling domain.ToolClassification
	// hold runs first inside the transaction, and refuses the write when what
	// authorized it no longer holds.
	hold func(ctx context.Context, tx settings.DB) error
}

func (c *Curator) storeRuling(ctx context.Context, w rulingWrite) error {
	return c.storeRulings(ctx, []rulingWrite{w})
}

// storeRulings writes every ruling in one transaction, or none. Each is held,
// stored and recorded in turn, in the order of their tools, so two batches
// holding the same servers take them in the same order.
func (c *Curator) storeRulings(ctx context.Context, writes []rulingWrite) error {
	for _, w := range writes {
		if err := checkRuling(w.ruling); err != nil {
			return err
		}
	}
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("admin: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, i := range byTool(writes) {
		if err := storeOne(ctx, tx, writes[i]); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("admin: commit ruling: %w", err)
	}
	return nil
}

func storeOne(ctx context.Context, tx pgx.Tx, w rulingWrite) error {
	if w.hold != nil {
		if err := w.hold(ctx, tx); err != nil {
			return err
		}
	}
	if err := holdRuling(ctx, tx, w); err != nil {
		return err
	}
	before, err := rulingHeld(ctx, tx, w)
	if err != nil {
		return err
	}
	value, err := encodeRuling(w.ruling.Keeping(before))
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		insert into settings (scope_kind, company_id, area_id, kind, name, value, enabled, updated_by, updated_at)
		values ($1, $2, $3, $4, $5, $6, true, $7, now())
		on conflict (scope_kind, company_id, area_id, kind, name) do update set
			value = excluded.value, updated_by = excluded.updated_by, updated_at = now()`,
		string(w.kind), string(w.stored.Company), string(w.stored.Area),
		classificationKind, string(w.ruling.Tool), value, string(w.ruling.By)); err != nil {
		return fmt.Errorf("admin: store ruling for %s: %w", w.ruling.Tool, err)
	}

	// In the same transaction as the change it describes. A ruling that took
	// effect without a record of who made it is exactly what the trail exists
	// to make impossible.
	return Record(ctx, tx, Event{
		Principal: w.ruling.By, Scope: w.audit, Action: "tool.classified",
		Target: string(w.ruling.Tool), Detail: json.RawMessage(value),
	})
}

/*
holdRuling makes the rulings on one tool at one level take turns, so two
reviews of two versions do not each drop the other's.

A lock on the name and not on the row: the first ruling has no row to lock,
and two of them made at once would both start from nothing. Taken in a
statement of its own, so what is read next is read after the wait.
*/
func holdRuling(ctx context.Context, tx pgx.Tx, w rulingWrite) error {
	if _, err := tx.Exec(ctx, `
		select pg_advisory_xact_lock(hashtextextended(
			concat_ws(chr(31), 'tool_ruling', $1::text, $2::text, $3::text, $4::text), 0))`,
		string(w.kind), string(w.stored.Company), string(w.stored.Area), string(w.ruling.Tool)); err != nil {
		return fmt.Errorf("admin: hold the ruling on %s: %w", w.ruling.Tool, err)
	}
	return nil
}

// rulingHeld is the ruling this write replaces, its row locked until the write
// commits: a withdrawal takes no turn. The zero value when there is none.
func rulingHeld(ctx context.Context, tx pgx.Tx, w rulingWrite) (domain.ToolClassification, error) {
	var raw []byte
	err := tx.QueryRow(ctx, `
		select value from settings
		where scope_kind = $1 and company_id = $2 and area_id = $3 and kind = $4 and name = $5 and enabled
		for update`,
		string(w.kind), string(w.stored.Company), string(w.stored.Area),
		classificationKind, string(w.ruling.Tool)).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ToolClassification{}, nil
	}
	if err != nil {
		return domain.ToolClassification{}, fmt.Errorf("admin: read the ruling on %s: %w", w.ruling.Tool, err)
	}
	held, err := decodeRuling(string(w.ruling.Tool), raw)
	if err != nil {
		// Unreadable, so it gives nothing to keep, and this write is what
		// repairs it.
		return domain.ToolClassification{}, nil //nolint:nilerr // see above
	}
	return held, nil
}

func checkRuling(ruling domain.ToolClassification) error {
	if !ruling.Effect.Valid() {
		return fmt.Errorf("%w: %s", ErrNotClassifiable, ruling.Effect)
	}
	if err := ruling.Dedupe.Validate(); err != nil {
		return fmt.Errorf("%w: invalid dedupe for %s: %w", ErrNotClassifiable, ruling.Tool, err)
	}
	if ruling.Tool == "" {
		return errors.New("admin: a ruling needs a tool")
	}
	return nil
}

// encodeRuling renders a ruling as it is stored.
func encodeRuling(ruling domain.ToolClassification) ([]byte, error) {
	value, err := json.Marshal(struct {
		Effect        string `json:"effect"`
		Untrusted     bool   `json:"untrusted"`
		Reason        string `json:"reason,omitempty"`
		CompensatedBy string `json:"compensated_by,omitempty"`
		Dedupe        *struct {
			WindowSeconds int      `json:"window_seconds"`
			ArgPaths      []string `json:"arg_paths"`
		} `json:"dedupe,omitempty"`
		// The definition this was a judgement about. Omitted when the caller
		// did not name one, which reads as a ruling from before this was kept
		// rather than as a ruling about nothing.
		Digest string `json:"digest,omitempty"`
		// The other definitions the same decision was about. A release from
		// before this ignores it and refuses those, as it always did.
		AlsoJudged []string `json:"also_judged,omitempty"`
		// The suggestion this ruling equals (NT-024), and through this value
		// the tool.classified event records it too. A release from before
		// this ignores it.
		MatchedSuggestion string `json:"matched_suggestion,omitempty"`
	}{
		ruling.Effect.String(), ruling.Untrusted, ruling.Reason,
		string(ruling.CompensatedBy), storedDedupe(ruling.Dedupe), ruling.Digest, ruling.AlsoJudged,
		string(ruling.MatchedSuggestion),
	})
	if err != nil {
		return nil, fmt.Errorf("admin: encode ruling: %w", err)
	}
	return value, nil
}

func storedDedupe(d domain.ToolDedupe) *struct {
	WindowSeconds int      `json:"window_seconds"`
	ArgPaths      []string `json:"arg_paths"`
} {
	if !d.Enabled() {
		return nil
	}
	return &struct {
		WindowSeconds int      `json:"window_seconds"`
		ArgPaths      []string `json:"arg_paths"`
	}{
		WindowSeconds: d.WindowSeconds,
		ArgPaths:      append([]string(nil), d.ArgPaths...),
	}
}

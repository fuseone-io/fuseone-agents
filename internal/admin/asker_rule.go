package admin

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/domain"
)

/*
Who may be named to ask in a conversation (NT-026, Revision 1), as one rule for the save and
the picker: the people of the conversation's scope, a scope above it or an area inside it,
whatever agent it names. Asking needs no permission, so the agent's scope adds nothing; the
conversation's scope keeps an area from being shown, or handed, the people of its siblings.
*/

// Members lists the enabled people holding any role in a scope, above it or in an area
// inside it: from the pool for the picker, inside a save's transaction for the save.
type Members interface {
	MembersNamed(ctx context.Context, scope domain.Scope) ([]auth.Eligible, error)
	MembersNamedIn(ctx context.Context, tx pgx.Tx, scope domain.Scope) ([]auth.Eligible, error)
}

// AskerRule decides who a conversation's askers may be.
type AskerRule struct{ people Members }

func NewAskerRule(people Members) *AskerRule { return &AskerRule{people: people} }

// Eligible is who the picker offers: id and display, nothing else.
func (r *AskerRule) Eligible(ctx context.Context, conv Conversation) ([]auth.Eligible, error) {
	return r.people.MembersNamed(ctx, conv.Scope)
}

/*
Ineligible is who of the people named the picker would not offer, read inside the save's
transaction. A save holds the connection's lock while it judges, and a read that needed a
second connection would wait on the saves queued behind that lock, holding theirs. One
answer for somebody unknown, disabled or of another scope: the save names only ids its
caller sent.
*/
func (r *AskerRule) Ineligible(
	ctx context.Context, tx pgx.Tx, conv Conversation, people []domain.UserID,
) ([]domain.UserID, error) {
	eligible, err := r.people.MembersNamedIn(ctx, tx, conv.Scope)
	if err != nil {
		return nil, fmt.Errorf("admin: people of %s: %w", conv.Scope, err)
	}
	admitted := make(map[domain.UserID]struct{}, len(eligible))
	for _, one := range eligible {
		admitted[one.ID] = struct{}{}
	}
	var out []domain.UserID
	for _, one := range people {
		if _, ok := admitted[one]; !ok {
			out = append(out, one)
		}
	}
	return out, nil
}

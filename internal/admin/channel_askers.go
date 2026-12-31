package admin

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/fuseone/agents/internal/domain"
)

/*
Who may ask in a conversation, as an administrator saves it (NT-026).

Opened only on purpose. A save that does not carry the list keeps what is stored, and only a
list saved empty is empty: a client that never heard of the field, or a form that left it
out, must not reopen a conversation somebody closed. Entries are never dropped here either;
one for somebody disabled admits nobody at the ask, and stays until somebody removes it.
*/

// ErrIneligibleAsker means a person added to the list is not eligible: not an enabled person
// holding a role in the conversation's scope, above it or in an area inside it. One sentence
// for every reason, so the answer does not tell a disabled account from an unknown one.
var ErrIneligibleAsker = errors.New("admin: a person added to the list is not eligible to ask in this conversation")

// ErrBlankAskers means a list held entries and every one was blank. Only a list saved empty
// is empty; this one is a mistake, and reading it as empty would reopen the conversation.
var ErrBlankAskers = errors.New("admin: who may ask holds only blank entries; save it empty to clear it")

// ErrAskersUnchecked means this process was wired without a way to tell who is eligible,
// so it adds nobody. A server failing, not a request: never trusted instead.
var ErrAskersUnchecked = errors.New("admin: who may ask cannot be checked here, so nobody is added")

// AskerCheck answers which of the people named may not ask in a conversation, under the
// rule NT-026 gives since Revision 1: enabled people holding a role in the conversation's
// scope, a scope above it, or an area inside it, whatever agent it names.
//
// It reads inside the save's transaction: the save holds the connection's lock while it
// asks, and a check needing a second connection deadlocks against the saves queued behind.
type AskerCheck interface {
	Ineligible(ctx context.Context, tx pgx.Tx, conv Conversation, people []domain.UserID) ([]domain.UserID, error)
}

// WithAskers wires the eligibility check a save asks about the people it adds.
func (c *Channels) WithAskers(check AskerCheck) *Channels {
	c.askers = check
	return c
}

/*
askersToStore is the list a save writes, given the one stored before it.

Called under the connection's lock, so what counts as added is what this save adds and not
what a concurrent one already did. Only the added are judged: a stored entry that lost its
grant is kept as it is, so saving an unrelated edit never fails because of it.
*/
func (c *Channels) askersToStore(
	ctx context.Context, tx pgx.Tx, conv Conversation, previous []domain.UserID,
) ([]domain.UserID, error) {
	if conv.Askers == nil {
		return previous, nil
	}
	given := compactAskers(*conv.Askers)
	if len(given) == 0 && len(*conv.Askers) > 0 {
		return nil, ErrBlankAskers
	}
	added := addedTo(previous, given)
	if len(added) == 0 {
		return given, nil
	}
	if c.askers == nil {
		return nil, ErrAskersUnchecked
	}
	ineligible, err := c.askers.Ineligible(ctx, tx, conv, added)
	if err != nil {
		return nil, fmt.Errorf("admin: judge who may ask: %w", err)
	}
	if len(ineligible) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrIneligibleAsker, joinUsers(ineligible))
	}
	return given, nil
}

// previousAskers is the list stored under this conversation's row, or the row it replaces.
func previousAskers(rows []storedConversation, name, replaced string) []domain.UserID {
	for _, one := range rows {
		if (one.name == name || (replaced != "" && one.name == replaced)) && one.conv.Askers != nil {
			return *one.conv.Askers
		}
	}
	return nil
}

// compactAskers drops blanks and repeats and keeps the order given. By set rather than by
// scanning what is kept: this runs under the connection's lock, and a long list scanned
// against itself is quadratic there.
func compactAskers(in []domain.UserID) []domain.UserID {
	out := make([]domain.UserID, 0, len(in))
	seen := make(map[domain.UserID]struct{}, len(in))
	for _, one := range in {
		one = domain.UserID(strings.TrimSpace(string(one)))
		if _, again := seen[one]; one == "" || again {
			continue
		}
		seen[one] = struct{}{}
		out = append(out, one)
	}
	return out
}

// addedTo is what given holds that previous did not, in the order given.
func addedTo(previous, given []domain.UserID) []domain.UserID {
	stored := make(map[domain.UserID]struct{}, len(previous))
	for _, one := range previous {
		stored[one] = struct{}{}
	}
	var added []domain.UserID
	for _, one := range given {
		if _, kept := stored[one]; !kept {
			added = append(added, one)
		}
	}
	return added
}

func joinUsers(ids []domain.UserID) string {
	names := make([]string, 0, len(ids))
	for _, one := range ids {
		names = append(names, string(one))
	}
	return strings.Join(names, ", ")
}

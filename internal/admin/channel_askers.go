package admin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/fuseone/agents/internal/domain"
)

/*
Who may ask in a conversation, as an administrator saves it (NT-026).

Opened only on purpose. A save that does not carry the list keeps what is stored, and only a
list saved empty is empty: a client that never heard of the field, or a form that left it
out, must not reopen a conversation somebody closed. Entries are never dropped here either;
one for somebody disabled admits nobody at the ask, and stays until somebody removes it.
*/

// ErrIneligibleAsker means a person added to the list could not start the agents the
// conversation starts.
var ErrIneligibleAsker = errors.New("admin: a person added to who may ask here may not start its agents")

// ErrAskersUnchecked means this process was wired without a way to tell who is eligible,
// so it adds nobody. A server failing, not a request: never trusted instead.
var ErrAskersUnchecked = errors.New("admin: who may ask cannot be checked here, so nobody is added")

// AskerCheck answers which of the people named may not ask in a conversation, under the
// rule NT-026 gives: the named agent's scope, or else the conversation's scope, a scope
// above it, or an area inside it.
type AskerCheck interface {
	Ineligible(ctx context.Context, conv Conversation, people []domain.UserID) ([]domain.UserID, error)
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
	ctx context.Context, conv Conversation, previous []domain.UserID,
) ([]domain.UserID, error) {
	if conv.Askers == nil {
		return previous, nil
	}
	given := compactAskers(*conv.Askers)
	added := slices.DeleteFunc(slices.Clone(given), func(one domain.UserID) bool {
		return slices.Contains(previous, one)
	})
	if len(added) == 0 {
		return given, nil
	}
	if c.askers == nil {
		return nil, ErrAskersUnchecked
	}
	ineligible, err := c.askers.Ineligible(ctx, conv, added)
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

// compactAskers drops blanks and repeats and keeps the order given.
func compactAskers(in []domain.UserID) []domain.UserID {
	out := make([]domain.UserID, 0, len(in))
	for _, one := range in {
		one = domain.UserID(strings.TrimSpace(string(one)))
		if one != "" && !slices.Contains(out, one) {
			out = append(out, one)
		}
	}
	return out
}

func joinUsers(ids []domain.UserID) string {
	names := make([]string, 0, len(ids))
	for _, one := range ids {
		names = append(names, string(one))
	}
	return strings.Join(names, ", ")
}

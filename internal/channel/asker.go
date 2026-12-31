package channel

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/domain"
)

/*
Who may ask, beyond being bound (NT-026, Revision 1).

A binding says which platform user a channel account is, and it is what admits a person to
ask. It outlives the account, though, and may name something that is not a person, so the
directory is asked at the moment of the ask whether the binding still names somebody a run
may act for. What that person holds, and where, is not asked: an agent's area says who
maintains it, not who uses it. A conversation that wants fewer people names them in its list.
*/

// Directory says who a platform user is now. Read at the moment of the ask, so an account
// disabled this morning is refused from Slack this morning too.
type Directory interface {
	PrincipalByID(ctx context.Context, id domain.UserID) (domain.Principal, error)
}

// WithDirectory wires where the asker is looked up.
func (c *Consumer) WithDirectory(d Directory) *Consumer {
	c.directory = d
	return c
}

// accountDisabled is said to a binding that names nobody a run may act for: an account
// disabled or removed, a service account or an agent.
var accountDisabled = Refusal{
	Why:    "This account cannot start agents. Ask an administrator.",
	Reason: "account_disabled",
}

/*
mayStart asks whether the binding names an enabled person.

The directory answers for service accounts and agents as well as people, so the kind is
checked here and not assumed. A directory that could not be read is this side failing, and
the ask waits rather than refusing somebody over it.
*/
func (c *Consumer) mayStart(ctx context.Context, asker domain.UserID) (Refusal, error) {
	who, err := c.directory.PrincipalByID(ctx, asker)
	switch {
	case errors.Is(err, auth.ErrBadCredential):
		return accountDisabled, nil
	case err != nil:
		return Refusal{}, fmt.Errorf("channel: read who %s is: %w", asker, err)
	case who.Kind != domain.PrincipalUser:
		return accountDisabled, nil
	}
	return Refusal{}, nil
}

// scopeOf is where a startable agent lives. Both paths ask only after canStart
// found the agent on the list, so the zero scope answer is never reached there.
func scopeOf(startable []Startable, agent domain.AgentID) domain.Scope {
	for _, one := range startable {
		if one.ID == agent {
			return one.Scope
		}
	}
	return domain.Scope{}
}

// notAnAsker is said to a person the conversation's list leaves out. It names neither the
// list nor anybody on it.
var notAnAsker = Refusal{
	Why:    "This conversation takes requests only from the people its administrators chose.",
	Reason: "not_an_asker",
}

// mayAskHere reports whether the conversation's list admits this person. An empty list is
// today's rule. A filled one is read as stored: an entry for somebody disabled or removed
// admits nobody and still counts, so a list never becomes empty by itself.
func mayAskHere(askers []domain.UserID, asker domain.UserID) bool {
	return len(askers) == 0 || slices.Contains(askers, asker)
}

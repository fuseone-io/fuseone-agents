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
Who may ask, beyond being somebody (NT-026).

A binding says which platform user a channel account is. It never said what that
user may do, and a mention used to start any agent its conversation could reach
for anybody bound — including a person the console would refuse, because the
console asks for `run:trigger` and the channel asked for nothing.
*/

// Directory says who a platform user is now, with what they hold. Read at the
// moment of the ask, so a grant withdrawn is withdrawn from the channel at once.
type Directory interface {
	PrincipalByID(ctx context.Context, id domain.UserID) (domain.Principal, error)
}

// WithDirectory wires where the asker's grants are read.
func (c *Consumer) WithDirectory(d Directory) *Consumer {
	c.directory = d
	return c
}

// noRunTrigger is said to a bound person who may not start the agent they asked for.
var noRunTrigger = Refusal{
	Why:    "You do not have permission to start this agent. Ask an administrator of its area.",
	Reason: "no_run_trigger",
}

/*
mayStart asks of a mention what the console asks of a click: `run:trigger` in
the agent's scope.

A person the directory no longer answers for, disabled or removed, holds
nothing, and is told so in the same words. A directory that could not be read is
this side failing, and the ask waits rather than refusing somebody over it.
*/
func (c *Consumer) mayStart(ctx context.Context, asker domain.UserID, scope domain.Scope) (Refusal, error) {
	who, err := c.directory.PrincipalByID(ctx, asker)
	switch {
	case errors.Is(err, auth.ErrBadCredential):
		return noRunTrigger, nil
	case err != nil:
		return Refusal{}, fmt.Errorf("channel: read who %s is: %w", asker, err)
	case !who.Can(domain.PermRunTrigger, scope):
		return noRunTrigger, nil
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

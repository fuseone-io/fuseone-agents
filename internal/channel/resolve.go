package channel

import (
	"context"
	"fmt"

	"github.com/fuseone/agents/internal/domain"
)

// Who an ask runs as and which agent it is for: the watched path and the mention path.
// Split from open.go, which keeps the order of the narrowing.

/*
resolveAsk answers who this ask runs as and which agent it is for.

Two paths with two sources of authority, which is why they are two functions
rather than one with a flag. A watched message runs as the principal an
administrator configured; a mention runs as the person whose channel account is
bound. Neither borrows the other's answer, and Agent being set on the arrival is
what says which one this is.
*/
func (c *Consumer) resolveAsk(
	ctx context.Context, a Claimed, mapped Mapped, startable []Startable,
) (domain.UserID, Ask, Refusal, error) {
	if !fromMention(a) {
		return watched(a, startable)
	}
	return c.mentioned(ctx, a, mapped, startable)
}

// watched resolves a message the conversation itself was configured to act on.
func watched(a Claimed, startable []Startable) (domain.UserID, Ask, Refusal, error) {
	if a.RunAs == "" {
		return "", Ask{}, Refusal{
			Why:    "This conversation is configured to watch messages, but no platform principal was chosen to run them.",
			Reason: "misconfigured",
		}, nil
	}
	if !canStart(startable, a.Agent) {
		return "", Ask{}, cannotStartHere(a.Agent), nil
	}
	return a.RunAs, Ask{Agent: a.Agent, Text: a.Text}, Refusal{}, nil
}

/*
onBehalfOf answers which platform user a mention runs as.

A run acts on somebody's behalf. An account nobody bound speaks for nobody, and
running as nobody is how an ask acquires authority that no person holds — so
this is read before the conversation's agent is consulted at all, and an
unbound account is refused whether or not a conversation would have chosen an
agent for them.
*/
func (c *Consumer) onBehalfOf(ctx context.Context, a Claimed) (domain.UserID, Refusal, error) {
	asker, bound, err := c.bindings(ctx, a.Channel, a.AskedBy)
	if err != nil {
		// A store that was away is not an account nobody bound. Folded
		// together, the refusal below would tell somebody their account is not
		// linked about a state that was never true.
		return "", Refusal{}, fmt.Errorf("channel: read the binding for %s: %w", a.AskedBy, err)
	}
	if !bound {
		return "", Refusal{
			Why:    "Your channel account is not linked to a platform user, so nothing can run on your behalf.",
			Reason: "unbound",
		}, nil
	}
	return asker, Refusal{}, nil
}

/*
mentioned resolves a message somebody addressed to the bot.

The agent may be named in the text or configured on the conversation, and
neither is authority: the name selects, and the person's binding is what the
run acts on behalf of. So the binding is read first — an unbound account is
refused whether or not the conversation would have chosen an agent for them.
*/
func (c *Consumer) mentioned(
	ctx context.Context, a Claimed, mapped Mapped, startable []Startable,
) (domain.UserID, Ask, Refusal, error) {
	asker, refusal, err := c.onBehalfOf(ctx, a)
	if err != nil || refusal.Why != "" {
		return "", Ask{}, refusal, err
	}

	ask, err := Read(a.Text, startable, mapped.Agent)
	if err != nil {
		// The refusal already names what would have worked. It is the only
		// teaching surface a channel has.
		return "", Ask{}, Refusal{Why: err.Error(), Reason: "no_agent"}, nil
	}
	if !canStart(startable, ask.Agent) {
		// Only the configured agent reaches this: Read returns nothing else
		// that is not on the list. A conversation pointed at an agent that
		// cannot run in its scope is a misconfiguration, and saying so is what
		// stops an administrator debugging the person who asked.
		return "", Ask{}, cannotStartHere(ask.Agent), nil
	}
	if mapped.Agent != "" && ask.Agent != mapped.Agent {
		// Somebody reached past the binding to something else in the scope.
		// Refused rather than quietly rerouted: a name that was typed was
		// meant, and running a different agent on that sentence is the
		// confusion a binding exists to remove.
		return "", Ask{}, Refusal{
			Why: fmt.Sprintf(
				"This conversation starts %s. Mention the bot without naming another agent.",
				mapped.Agent),
			Reason: "not_this_agent",
		}, nil
	}
	// The permission before the list: the list restricts and never grants, and
	// somebody without the permission is told what they lack (NT-026).
	refusal, err = c.mayStart(ctx, asker, scopeOf(startable, ask.Agent))
	if err != nil || refusal.Why != "" {
		return "", Ask{}, refusal, err
	}
	if !mayAskHere(mapped.Askers, asker) {
		return "", Ask{}, notAnAsker, nil
	}
	return asker, ask, Refusal{}, nil
}

/*
fromMention reports that a person addressed the bot, rather than the
conversation acting on a message it was configured to watch.

Agent carries the whole distinction: the door sets it only from a watch rule,
so an empty one means nobody but the asker chose anything. Named once because
three rules turn on it, and three copies of `a.Agent == ""` is three places to
get the sense backwards.
*/
func fromMention(a Claimed) bool { return a.Agent == "" }

func canStart(startable []Startable, agent domain.AgentID) bool {
	for _, one := range startable {
		if one.ID == agent {
			return true
		}
	}
	return false
}

func cannotStartHere(agent domain.AgentID) Refusal {
	return Refusal{
		Why: fmt.Sprintf(
			"This conversation is configured to start %s, but that agent cannot start here.", agent),
		Reason: "no_agent",
	}
}

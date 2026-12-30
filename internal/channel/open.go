package channel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fuseone/agents/internal/domain"
)

/*
Turning one ask into a run, and deciding what to say when it does not.

Split from the sweep that claims it because they answer different questions.
The sweep is about ownership — one ask, one consumer, settled once. This is
about authority: which scope, which person, which agent, and whether that
person has already had their share.

Every refusal here is a Refusal and not a sentence. A code travels with it, and
the code is what an operator counts and what decides whether the same person
hears the same thing twice.
*/

/*
open takes an ask through the narrowing and returns the run, or why not.

Scope before agent, agent before ask, ask before run. Each step bounds what the
next may do, and none of them consults the text for anything the platform is
supposed to decide: the scope comes from the conversation, never from what
somebody wrote in it.
*/
func (c *Consumer) open(ctx context.Context, a Claimed) (domain.RunID, Refusal, error) {
	mapped, refusal, err := c.mappingOf(ctx, a)
	if err != nil || refusal.Why != "" {
		return "", refusal, err
	}

	startable, err := c.startable(ctx, mapped.Scope)
	if err != nil {
		// Not a refusal. The ask is fine and this side is not, so it waits.
		return "", Refusal{}, fmt.Errorf(
			"channel: read what is startable in %s: %w", mapped.Scope, err)
	}

	asker, ask, refusal, err := c.resolveAsk(ctx, a, mapped, startable)
	if err != nil || refusal.Why != "" {
		return "", refusal, err
	}

	// The share this person has already had. Last of the narrowing on
	// purpose: a mention naming no agent opened nothing, and charging it
	// against a ceiling would let a typo spend somebody's morning.
	over, err := c.overCeiling(ctx, a)
	if err != nil {
		return "", Refusal{}, err
	}
	if over != nil {
		return "", *over, nil
	}

	input, refusal, err := c.recorded(ctx, a, ask, asker)
	if err != nil || refusal.Why != "" {
		return "", refusal, err
	}

	return c.start(ctx, a, starting{
		ask: ask, asker: asker, input: input, scope: scopeOf(startable, ask.Agent),
	})
}

/*
recorded builds what the ledger will hold, or refuses an ask holding no
question.

The two belong together because the second can only be decided by looking at
the first. A mention that said nothing and found nothing is not an ask, and
being inside a thread is not the same as having one: a thread the conversation
never opted into reading, or one Slack would not give us, leaves the agent
exactly as empty-handed as a bare mention — and the run is paid for either way.

One rule for both paths. It was a mention-only rule for a while, excused by
alerts whose words live in blocks rather than in `text` — but the Slack adapter
reads those into the text now, so a watched message that arrives empty is one
that really said nothing, and paying for it is no more defensible than paying
for a bare mention. Only the sentence differs, because only one of the two
readers can do anything about it.
*/
func (c *Consumer) recorded(
	ctx context.Context, a Claimed, ask Ask, asker domain.UserID,
) ([]byte, Refusal, error) {
	record, err := c.structured(ctx, a, ask, asker)
	if err != nil {
		return nil, Refusal{}, err
	}
	fitInput(&record)
	if !record.carriesAQuestion() {
		why := "Nothing in this message could be read as a question, so no agent was started."
		if fromMention(a) {
			why = "Say what you need in the same message — a mention on its own starts nothing."
		}
		return nil, Refusal{Why: why, Reason: "no_ask"}, nil
	}
	input, err := json.Marshal(record)
	if err != nil {
		return nil, Refusal{}, fmt.Errorf("channel: record the ask %s: %w", a.EventID, err)
	}
	return input, Refusal{}, nil
}

/*
mappingOf reads the conversation and settles what it will not do.

Both refusals here are about configuration rather than about the message, and
both are answered before anything is enumerated: neither depends on what is
published, so a catalogue that was away would leave somebody unanswered over a
question already decided.
*/
func (c *Consumer) mappingOf(ctx context.Context, a Claimed) (Mapped, Refusal, error) {
	mapped, err := c.mapping.Resolve(ctx, a.Via(), a.Conversation)
	switch {
	case errors.Is(err, ErrNoConversation), errors.Is(err, ErrAmbiguousConversation):
		// Ambiguity is refused rather than resolved, and the person is told
		// plainly: this conversation is not set up to start anything, which is
		// an operator's job and not theirs.
		c.log.Warn("an ask arrived in a conversation that speaks for no scope",
			"channel", a.Channel, "conversation", a.Conversation, "err", err)
		return Mapped{}, Refusal{
			Why:    "This conversation is not set up to start agents. An administrator maps it to an area.",
			Reason: "no_scope",
		}, nil
	case errors.Is(err, ErrAnnouncesOnly):
		// The truth, rather than "an administrator maps it to an area". This
		// room is configured and configured deliberately; what it is not is a
		// place anybody starts work from.
		return Mapped{}, Refusal{
			Why:    "This conversation only reports what runs do. Ask in the conversation configured for your area.",
			Reason: "announces_only",
		}, nil
	case err != nil:
		return Mapped{}, Refusal{}, fmt.Errorf(
			"channel: read the scope of %s: %w", a.Conversation, err)
	}

	// The mode is a boundary, not a label. Neither door filters a mention by
	// it — they cannot reply, and a conversation that answers nothing is
	// indistinguishable from a broken one — so it is held here, where the
	// configuration is already read and the person can be told.
	if fromMention(a) && !StartsFromMentions(mapped.Mode) {
		return Mapped{}, Refusal{
			Why:    "This conversation only starts agents from its configured message sources, not from mentions.",
			Reason: "not_from_mentions",
		}, nil
	}
	return mapped, Refusal{}, nil
}

// startable is what an ask in this scope could name.
//
// The intersection of two facts that already exist: the agent lives here, and
// it declared that a conversation may start it. Neither is the author choosing
// who may ask, and neither is an administrator choosing what an agent does.
func (c *Consumer) startable(ctx context.Context, scope domain.Scope) ([]Startable, error) {
	published, err := c.published.List(ctx, scope, false)
	if err != nil {
		return nil, err
	}

	var out []Startable
	for _, one := range published {
		willing, err := c.willing.StartableFromConversation(ctx, one.ID, one.VersionID)
		if err != nil {
			return nil, err
		}
		if willing {
			out = append(out, Startable{ID: one.ID, Name: one.Name, Scope: one.Scope})
		}
	}
	return out, nil
}

/*
Refusal is an ask that became nothing.

Three parts because three readers. The sentence is for the person who asked and
names what would have worked. The reason is for whoever is counting later, and
a sentence with somebody's agent name in it counts nothing. And Silent is for
the conversation itself: the second refusal of the same kind inside the same
window is recorded and not said, because a limit that answers every message it
rejects amplifies the flood it exists to stop.
*/
type Refusal struct {
	Why    string
	Reason string
	Silent bool
}

package channel

import (
	"context"
	"errors"
	"fmt"

	"github.com/fuseone/agents/internal/domain"
)

// starting is everything decided about an ask, ready to become a run.
//
// A struct because the parts are easy to transpose: the asker and the agent
// are both names, and a caller that swapped them would open somebody else's
// run under somebody else's authority and say nothing about it.
type starting struct {
	ask   Ask
	asker domain.UserID
	input []byte
	// scope is where the agent was listed when the ask was judged; the opener
	// refuses a version pinned anywhere else (NT-026).
	scope domain.Scope
}

// start turns a settled ask into a run, or says why it will never be one.
func (c *Consumer) start(
	ctx context.Context, a Claimed, s starting,
) (domain.RunID, Refusal, error) {
	opened, err := c.opener.Open(ctx, Request{
		Agent:    s.ask.Agent,
		IdemKey:  AskKey(a.Arrival),
		Trigger:  "channel",
		By:       s.asker,
		JudgedIn: &s.scope,
		Input:    s.input,
		// Somebody outside the platform typed this. On an internal channel
		// they are a colleague and the text is still theirs, not ours — and
		// the taint check is what stands between a sentence and an effect.
		Labels: domain.NewLabels(domain.LabelUntrusted),
		Origin: &domain.RunOrigin{
			Channel: a.Channel, Conversation: a.Conversation,
			// The message somebody typed, never the delivery that carried it.
			// A retry is the same message and the origin has to point at what
			// was said, which is also what a thread is keyed by.
			Message: a.Message, Thread: a.Thread,
		},
	})
	switch {
	case errors.Is(err, domain.ErrKeyClosed):
		// A refusal answered this ask before: retention erased its row and the event
		// came again. Not a failure to retry every sweep, and not news to anybody.
		return "", duplicate, nil
	case errors.Is(err, ErrWontStart):
		// Paused, stopped by a switch, still a draft, moved away. It will not
		// start on a retry either, so the person is told and the ask is closed.
		//
		// Told in words of our own, never the trigger's sentence: it can name
		// the area the agent moved to, and a stop's reason, which an operator
		// typed and may name a person (NT-026). Not logged either, for the
		// second reason; the log keeps a code of ours. This attempt only: the
		// ask's key decides whether it ends refused (outcome_keys.go).
		c.log.Info("the opener declined this attempt",
			"event", a.EventID, "agent", s.ask.Agent, "why", declineCode(err))
		return "", Refusal{
			Why:    fmt.Sprintf("%s will not start now. Ask an administrator of its area.", s.ask.Agent),
			Reason: "wont_start",
		}, nil
	case err != nil:
		// Anything else is this side failing, and the ask waits for a sweep
		// that works. Closing it here would answer a good question with a
		// refusal that was never about the question.
		return "", Refusal{}, fmt.Errorf("channel: open a run for %s: %w", s.ask.Agent, err)
	}
	return opened.RunID, Refusal{}, nil
}

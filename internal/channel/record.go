package channel

import (
	"context"
	"fmt"
	"strings"

	"github.com/fuseone/agents/internal/domain"
)

// What the ledger holds about an ask, and whether it holds a question at all.
// Split from open.go, which keeps the order of the narrowing.

/*
carriesAQuestion reports that this record holds something to work on.

The words somebody typed, a run the platform itself posted about, or thread
messages that were actually read. Not merely being in a thread — that is a
position, not a question.
*/
func (r structuredAsk) carriesAQuestion() bool {
	switch {
	case strings.TrimSpace(r.Text) != "":
		return true
	case r.Subject != nil:
		return true
	case r.Attachments != nil && len(r.Attachments.Files) > 0:
		return true
	default:
		return r.Thread != nil && len(r.Thread.Messages) > 0
	}
}

// startsItsOwnThread reports that nothing was said before this ask.
//
// Compared against the message and not the delivery: those are never the same
// string in a real channel, and comparing them meant the callers below never
// fired.
func startsItsOwnThread(a Claimed) bool {
	return a.Thread == "" || a.Thread == a.Message
}

/*
structured is what the ledger holds about the ask.

Not the sentence. A run whose explanation a year later is *somebody typed
"investiga isso aí" in a thread* is a screenshot, and the subject is what makes
it a record. Resolved only against what the platform itself posted: anything
else stays absent, which is the honest answer and leaves the agent to go and
search — a tool call somebody can audit rather than a guess made here.

The sentence travels too. Dropping it would make the record dishonest about
what was actually said.
*/
func (c *Consumer) structured(
	ctx context.Context, a Claimed, ask Ask, asker domain.UserID,
) (structuredAsk, error) {
	out := structuredAsk{Text: ask.Text, AskedBy: string(asker)}
	if a.Source.Key() != "" {
		out.Source = a.Source.Key()
	}
	attach, err := c.includeAttachments(ctx, a)
	if err != nil {
		return structuredAsk{}, err
	}
	if attach {
		out.Attachments = c.readAttachments(ctx, a)
	}

	// An ask that started its own thread is its own parent, and has no subject
	// to resolve.
	if startsItsOwnThread(a) {
		return out, nil
	}
	run, found, err := c.subjects.AboutRun(ctx, a.Channel, a.Conversation, a.Thread)
	if err != nil {
		c.log.Warn("could not resolve what a thread is about",
			"channel", a.Channel, "thread", a.Thread, "err", err)
		return out, nil
	}
	if found {
		out.Subject = &askSubject{Kind: "run", Run: string(run)}
		return out, nil
	}

	include, err := c.includeThreadContext(ctx, a)
	if err != nil {
		return structuredAsk{}, err
	}
	if !include {
		return out, nil
	}
	out.Thread = c.readThreadContext(ctx, a)
	return out, nil
}

func (c *Consumer) includeThreadContext(ctx context.Context, a Claimed) (bool, error) {
	if c.threadPolicy == nil {
		return false, nil
	}
	include, err := c.threadPolicy.IncludeThreadContext(ctx, a.Via(), a.Conversation)
	if err != nil {
		return false, fmt.Errorf("channel: read thread context policy for %s: %w", a.Conversation, err)
	}
	return include, nil
}

func (c *Consumer) readThreadContext(ctx context.Context, a Claimed) *ThreadContext {
	out := &ThreadContext{Conversation: a.Conversation, Thread: a.Thread}
	if c.threads == nil {
		out.Unavailable = "thread context is not wired"
		return out
	}
	got, err := c.threads.Thread(ctx, a.Channel, a.Conversation, a.Thread, a.Message)
	if err != nil {
		c.log.Warn("could not read channel thread context",
			"channel", a.Channel, "conversation", a.Conversation, "thread", a.Thread, "err", err)
		out.Unavailable = err.Error()
		return out
	}
	if got.Conversation == "" {
		got.Conversation = a.Conversation
	}
	if got.Thread == "" {
		got.Thread = a.Thread
	}
	return &got
}

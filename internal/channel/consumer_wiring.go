package channel

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

// What a consumer is wired with, and the check that names whatever is missing.
// Split from consumer.go, which keeps the sweeps.

// With wires what the consumer reads and what it can do.
func (c *Consumer) With(
	mapping Mapping, published Published, willing Willing,
	subjects Subjects, opener Opens, answers Answers,
) *Consumer {
	c.mapping, c.published, c.willing = mapping, published, willing
	c.subjects, c.opener, c.answers = subjects, opener, answers
	return c
}

// WithOutcomes wires the store that can read the final answer of a run that
// began in a channel. Separate from With because opening and refusing asks can
// work without it; only the success path needs to read content back.
func (c *Consumer) WithOutcomes(outcomes Outcomes, content engine.ContentStore) *Consumer {
	c.outcomes, c.content = outcomes, content
	return c
}

// WithThreadContext wires optional retrieval of evidence from a channel
// thread. Optional because most conversations do not ask for it; explicit
// because reading surrounding Slack text is a different decision from allowing
// a mention to start a run.
func (c *Consumer) WithThreadContext(policy ThreadContextPolicy, reader ThreadReader) *Consumer {
	c.threadPolicy, c.threads = policy, reader
	return c
}

// WithAttachments wires optional reading of the files that come with an ask.
// Optional and explicit for the same reason as the thread context: reading a
// person's files is a decision of its own, made per conversation.
func (c *Consumer) WithAttachments(policy AttachmentPolicy, reader AttachmentReader) *Consumer {
	c.attachPolicy, c.attachments = policy, reader
	return c
}

// Binding wires who a channel account speaks for.
//
// A run acts on somebody's behalf, and an ask from an account nobody bound
// speaks for nobody: refused, and refused by name, because "something went
// wrong" would send an operator to debug a platform working exactly as
// intended.
func (c *Consumer) Binding(
	f func(ctx context.Context, channel, conversation, account string) (domain.UserID, bool, error),
) *Consumer {
	c.bindings = f
	return c
}

// ErrNotWired means a consumer is missing something it cannot work without.
//
// Reported rather than left to panic in a worker sweep. A nil dereference in a
// background loop is a crash with a stack trace pointing at the line that
// found the gap, not at the wiring that left it.
var ErrNotWired = errors.New("channel: the consumer is missing a dependency")

// wired names what is missing, all of it, rather than failing on the first gap.
//
// An operator fixing configuration one error at a time is an operator
// restarting a worker five times to learn five things.
func (c *Consumer) wired() error {
	missing := []string{}
	for name, present := range map[string]bool{
		"an inbox":              c.inbox != nil,
		"a conversation map":    c.mapping != nil,
		"a published listing":   c.published != nil,
		"a willingness check":   c.willing != nil,
		"a subject resolver":    c.subjects != nil,
		"an opener":             c.opener != nil,
		"a way to answer":       c.answers != nil,
		"an account binding":    c.bindings != nil,
		"the outcome keys":      c.keys != nil,
		"a directory of people": c.directory != nil,
	} {
		if !present {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	sort.Strings(missing)
	return fmt.Errorf("%w: %s", ErrNotWired, strings.Join(missing, ", "))
}

func (c *Consumer) wiredForFinishedAnswers() error {
	if err := c.wired(); err != nil {
		return err
	}
	missing := []string{}
	if c.outcomes == nil {
		missing = append(missing, "a finished-run reader")
	}
	if c.content == nil {
		missing = append(missing, "a content store")
	}
	if len(missing) == 0 {
		return nil
	}
	sort.Strings(missing)
	return fmt.Errorf("%w: %s", ErrNotWired, strings.Join(missing, ", "))
}

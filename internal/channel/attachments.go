package channel

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/fuseone/agents/internal/domain"
)

// Why a file that came with an ask was not read. A closed set: the model and
// the person read these, and a vendor's own error text may carry a private URL
// or words nobody chose to show.
const (
	AttachmentTooLarge     = "too_large"
	AttachmentNotText      = "not_text"
	AttachmentMissingScope = "missing_scope"
	AttachmentUnavailable  = "unavailable"
	AttachmentLimitReached = "limit_reached"
)

// The bounds of what one ask may carry: a partner's CSV, not a data dump. A
// file past its bound is not read at all — a list read in part is a list that
// silently lost entries.
const (
	MaxAttachmentFiles      = 5
	MaxAttachmentBytes      = 256 << 10
	MaxAttachmentTotalBytes = 1 << 20
)

// AttachmentPolicy answers whether a conversation chose to read the files
// that come with an ask. Not authority, like the thread context: it controls
// how much untrusted evidence accompanies an ask the conversation already
// accepts.
type AttachmentPolicy interface {
	IncludeAttachments(ctx context.Context, via Via, conversation string) (bool, error)
}

// AttachmentReader reads the files a delivery carried, from the delivery as it
// arrived: only the vendor's driver knows where in it the files are.
type AttachmentReader interface {
	Attachments(ctx context.Context, channel string, payload []byte) (Attachments, error)
}

// Attachments are the files that came with an ask, as evidence.
type Attachments struct {
	Files       []AttachmentFile `json:"files,omitempty"`
	Unavailable string           `json:"unavailable,omitempty"`
}

// AttachmentFile is one file: its text when it was read, or why it was not.
type AttachmentFile struct {
	Name    string `json:"name"`
	Type    string `json:"type,omitempty"`
	Bytes   int    `json:"bytes"`
	Text    string `json:"text,omitempty"`
	Skipped string `json:"skipped,omitempty"`
}

func (c *Consumer) includeAttachments(ctx context.Context, a Claimed) (bool, error) {
	if c.attachPolicy == nil {
		return false, nil
	}
	include, err := c.attachPolicy.IncludeAttachments(ctx, a.Via(), a.Conversation)
	if err != nil {
		return false, fmt.Errorf("channel: read attachment policy for %s: %w", a.Conversation, err)
	}
	return include, nil
}

func (c *Consumer) readAttachments(ctx context.Context, a Claimed) *Attachments {
	if c.attachments == nil {
		return &Attachments{Unavailable: AttachmentUnavailable}
	}
	got, err := c.attachments.Attachments(ctx, a.Channel, a.Payload)
	if err != nil {
		c.log.Warn("could not read the files of an ask",
			"channel", a.Channel, "conversation", a.Conversation, "event", a.EventID, "err", err)
		return &Attachments{Unavailable: AttachmentUnavailable}
	}
	if len(got.Files) == 0 && got.Unavailable == "" {
		return nil
	}
	return &got
}

/*
fitInput keeps the recorded ask within what a run's input holds.

The input is truncated past domain.DefaultContentLimit, and a truncated CSV is
a list that lost its tail without saying so. Files are named as not read
instead, the last first, until the record fits: the agent and the person then
know exactly which file to send again.
*/
func fitInput(record *structuredAsk) {
	if record.Attachments == nil {
		return
	}
	files := record.Attachments.Files
	for i := len(files) - 1; i >= 0; i-- {
		encoded, err := json.Marshal(record)
		if err == nil && len(encoded) <= domain.DefaultContentLimit {
			return
		}
		if files[i].Text != "" {
			files[i].Text, files[i].Skipped = "", AttachmentLimitReached
		}
	}
}

// IncludeAttachments answers whether a conversation that starts runs, from a
// mention or a watched message, chose to read the files that come with an ask.
func (c *Configured) IncludeAttachments(ctx context.Context, via Via, id string) (bool, error) {
	stored, err := c.store.List(ctx, KindConversation)
	if err != nil {
		return false, fmt.Errorf("channel: list conversations: %w", err)
	}
	for _, one := range conversationsNamed(stored, via, id) {
		if StartsFromMentions(one.value.Mode) || StartsFromWatch(one.value.Mode) {
			return one.value.Attachments, nil
		}
	}
	return false, nil
}

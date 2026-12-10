package channel

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"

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
// silently lost entries. One file is bounded at what the model is sent of an
// ask's files (96 KiB): a file it could never read is not worth downloading.
const (
	MaxAttachmentFiles      = 5
	MaxAttachmentBytes      = 96 << 10
	MaxAttachmentTotalBytes = 1 << 20
	// MaxAttachmentLabelBytes bounds a file's name and type, which are the
	// sharer's words and have no bound of their own.
	MaxAttachmentLabelBytes = 256
)

// AttachmentReadBudget is how long the whole set of files may take. Well
// inside the ask's one-minute lease, with room left for the thread context and
// opening the run: past it, another replica claims the ask and reads again.
const AttachmentReadBudget = 20 * time.Second

var attachmentCodes = map[string]bool{
	AttachmentTooLarge: true, AttachmentNotText: true, AttachmentMissingScope: true,
	AttachmentUnavailable: true, AttachmentLimitReached: true,
}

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
	// Omitted counts the files past MaxAttachmentFiles, which are not listed.
	Omitted int `json:"omitted,omitempty"`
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
	ctx, cancel := context.WithTimeout(ctx, AttachmentReadBudget)
	defer cancel()
	got, err := c.attachments.Attachments(ctx, a.Channel, a.Payload)
	if err != nil {
		c.log.Warn("could not read the files of an ask",
			"channel", a.Channel, "conversation", a.Conversation, "event", a.EventID, "err", err)
		return &Attachments{Unavailable: AttachmentUnavailable}
	}
	got = bounded(got)
	if len(got.Files) == 0 && got.Unavailable == "" && got.Omitted == 0 {
		return nil
	}
	return &got
}

/*
bounded holds a reader's answer to what the record promises, whoever wrote the
reader: at most MaxAttachmentFiles listed and the rest counted, labels cut to
their bound, and reasons from the closed set. A vendor's own words in a reason
become unavailable.
*/
func bounded(got Attachments) Attachments {
	if extra := len(got.Files) - MaxAttachmentFiles; extra > 0 {
		got.Omitted += extra
		got.Files = got.Files[:MaxAttachmentFiles]
	}
	for i := range got.Files {
		f := &got.Files[i]
		f.Name, f.Type = clipLabel(f.Name), clipLabel(f.Type)
		f.Skipped = closedCode(f.Skipped)
	}
	got.Unavailable = closedCode(got.Unavailable)
	return got
}

func closedCode(code string) string {
	if code == "" || attachmentCodes[code] {
		return code
	}
	return AttachmentUnavailable
}

func clipLabel(s string) string {
	if len(s) <= MaxAttachmentLabelBytes {
		return s
	}
	cut := s[:MaxAttachmentLabelBytes]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

/*
fitInput keeps the recorded ask within what a run's input holds.

The input is truncated past domain.DefaultContentLimit, and a truncated record
is invalid JSON: the projection that keeps the envelope away from the model
falls back to the raw bytes. Files are named as not read instead, the last
first, encoding again only after a text was actually taken out; and if the
record still does not fit, the attachments are replaced by one reason.
*/
func fitInput(record *structuredAsk) {
	if record.Attachments == nil || fits(record) {
		return
	}
	files := record.Attachments.Files
	for i := len(files) - 1; i >= 0; i-- {
		if files[i].Text == "" {
			continue
		}
		files[i].Text, files[i].Skipped = "", AttachmentLimitReached
		if fits(record) {
			return
		}
	}
	record.Attachments = &Attachments{Unavailable: AttachmentLimitReached}
}

func fits(record *structuredAsk) bool {
	encoded, err := json.Marshal(record)
	return err == nil && len(encoded) <= domain.DefaultContentLimit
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

package channel

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/fuseone/agents/internal/domain"
)

// When taking every text out is still not enough — the ask's own words fill
// the input — the files give way to one reason, and the record stays valid
// JSON within the limit instead of being truncated into something that is not.
func TestFitInput_textsOutStillTooLarge_attachmentsBecomeOneReason(t *testing.T) {
	t.Parallel()
	empty, _ := json.Marshal(structuredAsk{Attachments: &Attachments{Unavailable: AttachmentLimitReached}})
	record := structuredAsk{
		Text: strings.Repeat("a", domain.DefaultContentLimit-len(empty)),
		Attachments: &Attachments{Files: []AttachmentFile{
			{Name: strings.Repeat("n", MaxAttachmentLabelBytes), Text: "x"},
		}},
	}

	fitInput(&record)

	encoded, err := json.Marshal(record)
	if err != nil || len(encoded) > domain.DefaultContentLimit {
		t.Fatalf("record is %d bytes (err %v), want within %d", len(encoded), err, domain.DefaultContentLimit)
	}
	if record.Attachments == nil || record.Attachments.Unavailable != AttachmentLimitReached || len(record.Attachments.Files) != 0 {
		t.Fatalf("attachments = %+v, want one limit_reached reason", record.Attachments)
	}
}

// Just past the bound is cut to it, and never through a character.
func TestClipLabel_justPastTheBound_isCutWithinACharacterBoundary(t *testing.T) {
	t.Parallel()
	ascii := clipLabel(strings.Repeat("a", MaxAttachmentLabelBytes+1))
	wide := clipLabel(strings.Repeat("a", MaxAttachmentLabelBytes-1) + "é")

	if len(ascii) != MaxAttachmentLabelBytes {
		t.Fatalf("ascii = %d bytes, want %d", len(ascii), MaxAttachmentLabelBytes)
	}
	if len(wide) != MaxAttachmentLabelBytes-1 || !utf8.ValidString(wide) {
		t.Fatalf("wide = %d bytes, valid %v; want the split character dropped", len(wide), utf8.ValidString(wide))
	}
}

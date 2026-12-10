package channel_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
)

type attachmentPolicyStub struct {
	include bool
	err     error
}

func (s *attachmentPolicyStub) IncludeAttachments(_ context.Context, _ channel.Via, _ string) (bool, error) {
	return s.include, s.err
}

type attachmentReaderStub struct {
	calls   int
	payload []byte
	got     channel.Attachments
	err     error
}

func (r *attachmentReaderStub) Attachments(_ context.Context, _ string, payload []byte) (channel.Attachments, error) {
	r.calls++
	r.payload = payload
	return r.got, r.err
}

const filePayload = `{"event":{"files":[{"id":"F1","name":"partners.csv"}]}}`

func askAttachments(t *testing.T, input []byte) *channel.Attachments {
	t.Helper()
	var ask struct {
		Attachments *channel.Attachments `json:"attachments"`
	}
	if err := json.Unmarshal(input, &ask); err != nil {
		t.Fatalf("input: %v", err)
	}
	return ask.Attachments
}

func sweep(t *testing.T, c *channel.Consumer) {
	t.Helper()
	if _, err := c.Sweep(t.Context(), time.Minute, 10); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
}

// A conversation that did not choose to read attachments never downloads one,
// whatever the message carried.
func TestSweep_attachmentsAreNotReadWithoutTheConversationOptIn(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem libera esses ips", func(p *consumerParts) {
		p.arrival.Payload = []byte(filePayload)
		p.attachments.err = errors.New("attachments should not have been read")
	})
	sweep(t, c)

	if parts.attachments.calls != 0 {
		t.Fatal("attachments were read without the conversation choosing it")
	}
	if strings.Contains(string(parts.opener.last.Input), "attachments") {
		t.Errorf("input = %s, want no attachments", parts.opener.last.Input)
	}
}

// Opted in, the files the message carried travel with the ask, read from the
// delivery as it arrived.
func TestSweep_anOptedInConversation_carriesTheAttachmentsInTheInput(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem libera esses ips", func(p *consumerParts) {
		p.arrival.Payload = []byte(filePayload)
		p.attachPolicy.include = true
		p.attachments.got = channel.Attachments{Files: []channel.AttachmentFile{
			{Name: "partners.csv", Type: "csv", Bytes: 22, Text: "45.10.20.7\n81.30.40.0/24\n"},
		}}
	})
	sweep(t, c)

	got := askAttachments(t, parts.opener.last.Input)
	if got == nil || len(got.Files) != 1 || got.Files[0].Text != "45.10.20.7\n81.30.40.0/24\n" {
		t.Fatalf("attachments = %+v, want the file's text", got)
	}
	if string(parts.attachments.payload) != filePayload {
		t.Errorf("reader got %s, want the delivery as it arrived", parts.attachments.payload)
	}
	if !parts.opener.last.Labels.Has(domain.LabelUntrusted) {
		t.Error("an ask carrying a file is not labelled untrusted")
	}
}

// A file with nothing typed beside it is still something to work on.
func TestSweep_aMentionWithOnlyAFile_opensARun(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT>", func(p *consumerParts) {
		p.scopes.agent = "triagem"
		p.arrival.Payload = []byte(filePayload)
		p.attachPolicy.include = true
		p.attachments.got = channel.Attachments{Files: []channel.AttachmentFile{
			{Name: "partners.csv", Type: "csv", Bytes: 11, Text: "45.10.20.7\n"},
		}}
	})
	sweep(t, c)

	if parts.opener.calls != 1 {
		t.Fatal("a mention carrying only a file started nothing")
	}
}

// A file the vendor would not give is named by a closed code, never by the
// error text, which may carry a URL or a vendor's own words.
func TestSweep_anAttachmentReadFailure_isNamedNotEchoed(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem libera esses ips", func(p *consumerParts) {
		p.arrival.Payload = []byte(filePayload)
		p.attachPolicy.include = true
		p.attachments.err = errors.New("GET https://files.slack.com/secret-path: boom")
	})
	sweep(t, c)

	got := askAttachments(t, parts.opener.last.Input)
	if got == nil || got.Unavailable != channel.AttachmentUnavailable {
		t.Fatalf("attachments = %+v, want them marked unavailable", got)
	}
	if strings.Contains(string(parts.opener.last.Input), "secret-path") {
		t.Errorf("input = %s, want no error text", parts.opener.last.Input)
	}
}

// Files that would push the ask past what a run's input holds are named as
// not read, last first, instead of being cut by the input's truncation.
func TestSweep_attachmentsPastTheInputLimit_areNamedNotTruncated(t *testing.T) {
	big := strings.Repeat("45.10.20.7\n", 250<<10/11)
	files := make([]channel.AttachmentFile, 0, 5)
	for range 5 {
		files = append(files, channel.AttachmentFile{Name: "p.csv", Type: "csv", Bytes: len(big), Text: big})
	}
	c, parts := consumerWith(t, "<@U07BOT> triagem libera esses ips", func(p *consumerParts) {
		p.arrival.Payload = []byte(filePayload)
		p.attachPolicy.include = true
		p.attachments.got = channel.Attachments{Files: files}
	})
	sweep(t, c)

	input := parts.opener.last.Input
	if len(input) > domain.DefaultContentLimit {
		t.Fatalf("input is %d bytes, want at most %d", len(input), domain.DefaultContentLimit)
	}
	got := askAttachments(t, input)
	last := got.Files[len(got.Files)-1]
	if last.Text != "" || last.Skipped != channel.AttachmentLimitReached || got.Files[0].Text != big {
		t.Fatalf("files = first %d bytes, last %+v; want the first whole and the last named", len(got.Files[0].Text), last.Skipped)
	}
}

// Opted in, an ask that carried no file records no attachments at all: an
// empty section would tell the agent there was something to look at.
func TestSweep_anOptedInAskWithNoFiles_recordsNoAttachments(t *testing.T) {
	c, parts := consumerWith(t, "<@U07BOT> triagem investiga o alerta", func(p *consumerParts) {
		p.attachPolicy.include = true
	})
	sweep(t, c)

	if parts.attachments.calls != 1 || parts.opener.calls != 1 {
		t.Fatalf("reader calls = %d, runs = %d, want one of each", parts.attachments.calls, parts.opener.calls)
	}
	if strings.Contains(string(parts.opener.last.Input), "attachments") {
		t.Errorf("input = %s, want no attachments section", parts.opener.last.Input)
	}
}

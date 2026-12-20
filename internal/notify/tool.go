package notify

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channelmetrics"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

// What a refused notice answers. Each names the guard that refused it; none
// repeats what the model wrote.
const (
	CodeTicketRun          = channelmetrics.CodeNoticeTicketRun
	CodeInvalidArguments   = channelmetrics.CodeNoticeInvalidArguments
	CodeInvalidText        = channelmetrics.CodeNoticeInvalidText
	CodeUnknownDestination = channelmetrics.CodeNoticeUnknownDestination
	CodeSecret             = channelmetrics.CodeNoticeSecret
	CodeRoomUnavailable    = channelmetrics.CodeNoticeRoomUnavailable
	CodeCapReached         = channelmetrics.CodeNoticeCapReached
)

// MaxText is the longest notice, in characters, after trimming.
const MaxText = 3000

type args struct {
	Destination string `json:"destination"`
	Text        string `json:"text"`
}

/*
notify is the call's guards, in the order that spends least before refusing,
and then the one act: the words into the run's content and one queue entry.

Every guard refuses with a failed result, never an error: an error is retried,
and a call refused for what it asked would be refused again. The room is the
one read that can fail for a reason outside the call, so its failure is an
error and the call is tried again.
*/
func (l *Layer) notify(ctx context.Context, call engine.Call) (engine.ToolResult, error) {
	if call.Ticket.Ref.Valid() {
		return failed(CodeTicketRun), nil
	}
	a, err := parseArgs(call.Args)
	if err != nil {
		return failed(CodeInvalidArguments), nil
	}
	text := strings.TrimSpace(a.Text)
	if !validText(text) {
		return failed(CodeInvalidText), nil
	}
	room, ok := sealedRoom(call.NoticeDestinations, a.Destination)
	if !ok {
		return failed(CodeUnknownDestination), nil
	}
	if call.Labels.Has(domain.LabelSecret) || domain.LooksLikeSecret(text) == domain.SecretCertain {
		return failed(CodeSecret), nil
	}
	if l.rooms == nil || l.queue == nil {
		// A worker that reads no configuration has no room to check.
		return failed(CodeRoomUnavailable), nil
	}
	now, open, err := l.rooms.NoticeRoom(ctx, call.Scope, call.AgentID, room)
	if err != nil {
		return engine.ToolResult{}, fmt.Errorf("notify: recheck %s: %w", room.Name, err)
	}
	if !open {
		return failed(CodeRoomUnavailable), nil
	}
	return l.enqueue(ctx, call, Entry{Room: room, Mentions: calledAllowed(text, now.AllowedMentions)}, []byte(text))
}

// enqueue stores the words and queues the entry, filled in with the call.
func (l *Layer) enqueue(ctx context.Context, call engine.Call, e Entry, text []byte) (engine.ToolResult, error) {
	ref, err := l.content.Put(ctx, call.RunID, call.Seq, text)
	if err != nil {
		return engine.ToolResult{}, fmt.Errorf("notify: store the words: %w", err)
	}
	e.Run, e.Key, e.Agent, e.Scope = call.RunID, call.IdemKey, call.AgentID, call.Scope
	e.TextRef, e.TextDigest, e.QueuedAt = ref, Digest(text), call.At
	_, err = l.queue.Enqueue(ctx, e)
	if errors.Is(err, ErrCapReached) {
		return failed(CodeCapReached), nil
	}
	if err != nil {
		return engine.ToolResult{}, err
	}
	body, err := json.Marshal(struct {
		Destination string `json:"destination"`
		Queued      bool   `json:"queued"`
	}{e.Room.Name, true})
	if err != nil {
		return engine.ToolResult{}, fmt.Errorf("notify: result: %w", err)
	}
	resultRef, err := l.content.Put(ctx, call.RunID, call.Seq, body)
	if err != nil {
		return engine.ToolResult{}, fmt.Errorf("notify: store the result: %w", err)
	}
	return engine.ToolResult{ResultRef: resultRef, ResultDigest: engine.ResultDigest(body), ResultBytes: int64(len(body))}, nil
}

// parseArgs reads exactly one object with exactly the two fields, both text.
func parseArgs(raw []byte) (args, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var fields struct {
		Destination *string `json:"destination"`
		Text        *string `json:"text"`
	}
	if err := dec.Decode(&fields); err != nil {
		return args{}, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return args{}, errors.New("notify: more than one value")
	}
	if fields.Destination == nil || fields.Text == nil {
		return args{}, errors.New("notify: a field is missing")
	}
	return args{Destination: *fields.Destination, Text: *fields.Text}, nil
}

// validText is 1 to MaxText characters with no control character but newline.
func validText(text string) bool {
	if text == "" || !utf8.ValidString(text) || utf8.RuneCountInString(text) > MaxText {
		return false
	}
	return strings.IndexFunc(text, func(r rune) bool { return r != '\n' && unicode.IsControl(r) }) < 0
}

// BoundRoom is the room a call's arguments name among the sealed ones: the
// same reading the tool and the approval binding make, for whoever has to
// show it to a person deciding.
func BoundRoom(sealed []domain.NoticeDestination, rawArgs []byte) (domain.NoticeDestination, bool) {
	a, err := parseArgs(rawArgs)
	if err != nil {
		return domain.NoticeDestination{}, false
	}
	return sealedRoom(sealed, a.Destination)
}

// sealedRoom is the one room the run was sealed with under exactly this name.
// A name the list gives two rooms names neither.
func sealedRoom(sealed []domain.NoticeDestination, name string) (domain.NoticeDestination, bool) {
	var found []domain.NoticeDestination
	for _, room := range sealed {
		if room.Name == name && name != "" {
			found = append(found, room)
		}
	}
	if len(found) != 1 {
		return domain.NoticeDestination{}, false
	}
	return found[0], true
}

// calledAllowed is who the words call by marker among those the room allows
// now. The renderer still decides what is a call; this only bounds it.
func calledAllowed(text string, allowed []channel.AllowedMention) []string {
	var out []string
	for _, one := range allowed {
		if strings.Contains(text, "{{mention:"+one.ID+"}}") && !slices.Contains(out, one.ID) {
			out = append(out, one.ID)
		}
	}
	return out
}

// Digest is how a notice's stored words are verified before they are posted.
func Digest(text []byte) string {
	sum := sha256.Sum256(text)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func failed(code string) engine.ToolResult {
	return engine.ToolResult{Failed: true, ErrorCode: code}
}

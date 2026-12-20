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
	"strings"
	"unicode"
	"unicode/utf8"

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
	if _, open, err := l.rooms.NoticeRoom(ctx, call.Scope, call.AgentID, room); err != nil {
		return engine.ToolResult{}, fmt.Errorf("notify: recheck %s: %w", room.Name, err)
	} else if !open {
		return failed(CodeRoomUnavailable), nil
	}
	return l.enqueue(ctx, call, room, []byte(text))
}

func (l *Layer) enqueue(ctx context.Context, call engine.Call, room domain.NoticeDestination, text []byte) (engine.ToolResult, error) {
	ref, err := l.content.Put(ctx, call.RunID, call.Seq, text)
	if err != nil {
		return engine.ToolResult{}, fmt.Errorf("notify: store the words: %w", err)
	}
	_, err = l.queue.Enqueue(ctx, Entry{
		Run: call.RunID, Key: call.IdemKey, Agent: call.AgentID, Scope: call.Scope, Room: room,
		TextRef: ref, TextDigest: Digest(text), QueuedAt: call.At,
	})
	if errors.Is(err, ErrCapReached) {
		return failed(CodeCapReached), nil
	}
	if err != nil {
		return engine.ToolResult{}, err
	}
	body, err := json.Marshal(struct {
		Destination string `json:"destination"`
		Queued      bool   `json:"queued"`
	}{room.Name, true})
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

// Digest is how a notice's stored words are verified before they are posted.
func Digest(text []byte) string {
	sum := sha256.Sum256(text)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func failed(code string) engine.ToolResult {
	return engine.ToolResult{Failed: true, ErrorCode: code}
}

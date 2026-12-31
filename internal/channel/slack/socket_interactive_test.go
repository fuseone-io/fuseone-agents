package slack_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channel/slack"
	"github.com/fuseone/agents/internal/domain"
)

/*
A button pressed on a connection that receives over Socket Mode.

With Socket Mode switched on, Slack stops calling every Request URL — the
interactivity one included — and sends the press down the same WebSocket the
events arrive on, as an envelope of type "interactive". The receiver used to
acknowledge that envelope and drop it, so a connection in socket mode could
offer no decision at all. The press is now read, handed to the same decision
the console takes, and answered where it was pressed.
*/
func TestSocketReceiver_aButtonPressed_isDecidedAndAnswered(t *testing.T) {
	t.Parallel()
	decisions := &socketDecisions{answer: slack.AnswerApproved}
	replies := &socketReplies{}
	scope := domain.Scope{Company: "acme", Area: "cx"}

	ack, err := slack.SocketReceiver{
		Channel: "acme-slack", Scope: scope, Decisions: decisions, Replies: replies,
	}.Handle(context.Background(), pressFrame("env-press", "approve:run_7:12"))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}

	if string(ack) != `{"envelope_id":"env-press"}` {
		t.Fatalf("ack = %s, want the press acknowledged", ack)
	}
	want := slack.Interaction{
		User: "U-approver", Conversation: "#ops", ConversationID: "C-ops", RunID: "run_7", AtSeq: 12, Approved: true,
		ResponseURL: pressResponseURL,
	}
	if decisions.calls != 1 || decisions.got != want {
		t.Fatalf("decided %d times with %+v, want once with %+v", decisions.calls, decisions.got, want)
	}
	// Judged by the scope the session was opened with, as every event on it is
	// (NT-019), not by whatever the payload claims.
	if decisions.via != (channel.Via{Name: "acme-slack", Scope: scope}) {
		t.Fatalf("via = %+v, want the session's connection and scope", decisions.via)
	}
	if replies.url != pressResponseURL || replies.answer != slack.AnswerApproved {
		t.Fatalf("reply = %q to %q, want the decision's answer where it was pressed",
			replies.answer, replies.url)
	}
}

// A card posted while the connection still received over HTTP keeps its
// buttons. A worker wired without a decider acknowledges the press and takes
// no decision, rather than leaving Slack to retry it.
func TestSocketReceiver_aPressWithNothingToDecideIt_isAcknowledged(t *testing.T) {
	t.Parallel()
	replies := &socketReplies{}

	ack, err := slack.SocketReceiver{Channel: "acme-slack", Replies: replies}.
		Handle(context.Background(), pressFrame("env-orphan", "approve:run_7:12"))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if string(ack) != `{"envelope_id":"env-orphan"}` {
		t.Fatalf("ack = %s, want the press acknowledged", ack)
	}
	if replies.url != "" {
		t.Fatalf("reply sent to %q, want nothing said about a decision nobody took", replies.url)
	}
}

// A value nobody recognises decides nothing — neither answer — and is still
// acknowledged: the same payload retried would not become readable.
func TestSocketReceiver_anUnreadablePress_decidesNothing(t *testing.T) {
	t.Parallel()
	decisions := &socketDecisions{answer: slack.AnswerApproved}

	ack, err := slack.SocketReceiver{Channel: "acme-slack", Decisions: decisions}.
		Handle(context.Background(), pressFrame("env-odd", "maybe:run_7:12"))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if string(ack) != `{"envelope_id":"env-odd"}` {
		t.Fatalf("ack = %s, want the press acknowledged", ack)
	}
	if decisions.calls != 0 {
		t.Fatalf("decided %+v, want an unreadable press to decide nothing", decisions.got)
	}
}

// The decision is already sealed when the reply fails. Withholding the
// acknowledgement would only make Slack send the press again, and the second
// one would replace "Approved" with "already decided".
func TestSocketReceiver_aReplyThatFails_stillAcknowledges(t *testing.T) {
	t.Parallel()
	decisions := &socketDecisions{answer: slack.AnswerRefused}

	ack, err := slack.SocketReceiver{
		Channel: "acme-slack", Decisions: decisions,
		Replies: &socketReplies{err: errors.New("slack is down")},
	}.Handle(context.Background(), pressFrame("env-fail", "refuse:run_7:12"))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if string(ack) != `{"envelope_id":"env-fail"}` || decisions.calls != 1 {
		t.Fatalf("ack = %s after %d decisions, want one decision acknowledged", ack, decisions.calls)
	}
}

// The account that pressed is a binding hint, as it is on the HTTP door.
func TestSocketReceiver_aPress_marksTheAccountSeen(t *testing.T) {
	t.Parallel()
	seen := &socketSeen{}

	_, err := slack.SocketReceiver{
		Channel: "acme-slack", Decisions: &socketDecisions{answer: slack.AnswerUnbound}, Seen: seen,
	}.Handle(context.Background(), pressFrame("env-seen", "approve:run_7:12"))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if seen.account != "U-approver" {
		t.Fatalf("seen = %q, want the account that pressed", seen.account)
	}
}

/*
The answer goes back to the response_url Slack put in the press, which is how
the buttons stop being pressable once somebody has answered — the same body
the HTTP door returns in its response.
*/
func TestResponseReplier_answersWithTheMessageReplaced(t *testing.T) {
	t.Parallel()
	transport := &recordingTransport{}

	err := slack.NewResponseReplier(&http.Client{Transport: transport}).
		Reply(context.Background(), pressResponseURL, slack.AnswerApproved)
	if err != nil {
		t.Fatalf("Reply: %v", err)
	}

	if transport.url != pressResponseURL || transport.method != http.MethodPost {
		t.Fatalf("sent %s %s, want POST to the press's response_url", transport.method, transport.url)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(transport.body), &body); err != nil {
		t.Fatalf("body %q: %v", transport.body, err)
	}
	if body["replace_original"] != true || body["text"] != string(slack.AnswerApproved) {
		t.Fatalf("body = %v, want the original replaced by the answer", body)
	}
}

// The URL arrives inside a payload. Only Slack's own host receives an answer,
// so a payload cannot point this worker at anything else.
func TestResponseReplier_aURLOutsideSlack_isNotCalled(t *testing.T) {
	t.Parallel()
	for _, url := range []string{
		"https://hooks.slack.com.example.org/actions/T1/1/x",
		"http://hooks.slack.com/actions/T1/1/x",
		"https://example.org/actions/T1/1/x",
	} {
		transport := &recordingTransport{}
		err := slack.NewResponseReplier(&http.Client{Transport: transport}).
			Reply(context.Background(), url, slack.AnswerApproved)
		if err == nil || transport.url != "" {
			t.Errorf("Reply(%q) = %v, sent to %q; want refused before any request", url, err, transport.url)
		}
	}
}

const pressResponseURL = "https://hooks.slack.com/actions/T1/111/abc"

func pressFrame(envelope, value string) []byte {
	raw, err := json.Marshal(map[string]any{
		"type":        "interactive",
		"envelope_id": envelope,
		"payload": map[string]any{
			"type":         "block_actions",
			"user":         map[string]any{"id": "U-approver", "name": "someone"},
			"channel":      map[string]any{"id": "C-ops", "name": "ops"},
			"response_url": pressResponseURL,
			"actions": []any{map[string]any{
				"type": "button", "action_id": value, "value": value,
			}},
		},
	})
	if err != nil {
		panic(err)
	}
	return raw
}

type socketDecisions struct {
	answer slack.Answer
	calls  int
	via    channel.Via
	got    slack.Interaction
}

func (d *socketDecisions) DecideClick(
	_ context.Context, via channel.Via, press slack.Interaction,
) slack.Answer {
	d.calls++
	d.via, d.got = via, press
	return d.answer
}

type socketReplies struct {
	err    error
	url    string
	answer slack.Answer
}

func (r *socketReplies) Reply(_ context.Context, url string, answer slack.Answer) error {
	r.url, r.answer = url, answer
	return r.err
}

type recordingTransport struct {
	method, url, body string
}

func (t *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, _ := io.ReadAll(req.Body)
	t.method, t.url, t.body = req.Method, req.URL.String(), string(raw)
	return &http.Response{
		StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok")), Header: http.Header{},
	}, nil
}

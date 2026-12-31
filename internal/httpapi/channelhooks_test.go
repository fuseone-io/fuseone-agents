package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channel/slack"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/ledger"
)

/*
Deciding an approval from a conversation.

The property worth the whole stage: a decision taken in Slack is the decision
the console takes. Same permission check against the run's own scope, same
refusal when a later step superseded the ask, same step sealed into the same
chain. What follows tests that by proving the refusals are the console's, not a
weaker set written beside them.
*/

const signingSecret = "8f742231b10e8888abcd99yyyzzz85a5"

func TestSlackInteraction_boundApprover_decidesTheRun(t *testing.T) {
	t.Parallel()
	store := ledger.NewMemory()
	park(t, store, "run-1")

	hooks, api := hooksFor(t, store, map[string]domain.UserID{"U024": "usr_ana"},
		principal("usr_ana", domain.RoleApprover, "acme", "cx"))

	rec := press(t, hooks, "acme-slack", "U024", "approve:run-1:2")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), string(slack.AnswerApproved)) {
		t.Fatalf("answer = %s", rec.Body.String())
	}

	// The decision is in the ledger, not merely reported in a reply.
	steps, _ := api.store.Read(t.Context(), "run-1", domain.FirstSeq)
	if last := steps[len(steps)-1]; last.Kind != domain.StepApprovalDecided {
		t.Errorf("last step = %s, want the decision sealed", last.Kind)
	}
}

// The heart of it. The account is bound to somebody real who has no business
// approving in this area, and the refusal is the console's own — the channel
// path does not get a laxer one.
func TestSlackInteraction_boundToSomebodyWithoutApproval_isRefusedLikeTheConsole(t *testing.T) {
	t.Parallel()
	store := ledger.NewMemory()
	park(t, store, "run-1")

	hooks, api := hooksFor(t, store, map[string]domain.UserID{"U024": "usr_bob"},
		principal("usr_bob", domain.RoleAuthor, "acme", "cx"))

	rec := press(t, hooks, "acme-slack", "U024", "approve:run-1:2")
	if !strings.Contains(rec.Body.String(), string(slack.AnswerForbidden)) {
		t.Fatalf("answer = %s, want the same refusal the console gives", rec.Body.String())
	}

	steps, _ := api.store.Read(t.Context(), "run-1", domain.FirstSeq)
	for _, step := range steps {
		if step.Kind == domain.StepApprovalDecided {
			t.Fatal("a decision was sealed for somebody who cannot approve")
		}
	}
}

func TestSlackInteraction_accountNobodyBound_decidesNothing(t *testing.T) {
	t.Parallel()
	store := ledger.NewMemory()
	park(t, store, "run-1")

	hooks, _ := hooksFor(t, store, map[string]domain.UserID{}, domain.Principal{})

	rec := press(t, hooks, "acme-slack", "U999", "approve:run-1:2")
	if !strings.Contains(rec.Body.String(), "not linked") {
		t.Fatalf("answer = %s, want it to say the account is not linked", rec.Body.String())
	}
}

// A message keeps its buttons for ever. Answering a step the run has moved past
// is the stale-tab problem with a longer fuse, and the console's own conflict
// check is what stops it.
func TestSlackInteraction_answersAStepTheRunHasMovedPast_isRefused(t *testing.T) {
	t.Parallel()
	store := ledger.NewMemory()
	park(t, store, "run-1")

	hooks, _ := hooksFor(t, store, map[string]domain.UserID{"U024": "usr_ana"},
		principal("usr_ana", domain.RoleApprover, "acme", "cx"))

	rec := press(t, hooks, "acme-slack", "U024", "approve:run-1:97")
	if !strings.Contains(rec.Body.String(), string(slack.AnswerDecided)) {
		t.Fatalf("answer = %s, want the conflict the console reports", rec.Body.String())
	}
}

func TestSlackInteraction_unsigned_neverReachesTheDecision(t *testing.T) {
	t.Parallel()
	store := ledger.NewMemory()
	park(t, store, "run-1")

	hooks, api := hooksFor(t, store, map[string]domain.UserID{"U024": "usr_ana"},
		principal("usr_ana", domain.RoleApprover, "acme", "cx"))

	body := payload("U024", "approve:run-1:2")
	req := httptest.NewRequest("POST", "/hooks/channel/acme-slack/slack", strings.NewReader(body))
	req.SetPathValue("channel", "acme-slack")
	rec := httptest.NewRecorder()
	hooks.slackInteraction(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want an unsigned request refused", rec.Code)
	}
	steps, _ := api.store.Read(t.Context(), "run-1", domain.FirstSeq)
	for _, step := range steps {
		if step.Kind == domain.StepApprovalDecided {
			t.Fatal("an unsigned request decided a run")
		}
	}
}

// --- the harness ------------------------------------------------------------

func hooksFor(
	t *testing.T, store *ledger.Memory,
	bound map[string]domain.UserID, who domain.Principal,
) (*ChannelHooks, *Server) {
	t.Helper()
	api := NewServer(store, "test")
	hooks := NewChannelHooks(api,
		&bindingSpy{bound: bound}, &directorySpy{who: who},
		func() time.Time { return time.Now() }, nil)
	return hooks, api
}

func press(t *testing.T, hooks *ChannelHooks, name, user, action string) *httptest.ResponseRecorder {
	t.Helper()
	body := payload(user, action)
	at := time.Now()

	req := httptest.NewRequest("POST", "/hooks/channel/"+name+"/slack", strings.NewReader(body))
	req.SetPathValue("channel", name)
	req.Header.Set("X-Slack-Request-Timestamp", fmt.Sprint(at.Unix()))
	req.Header.Set("X-Slack-Signature", signBody(at, body))

	rec := httptest.NewRecorder()
	hooks.slackInteraction(rec, req)
	return rec
}

func payload(user, action string) string {
	doc := fmt.Sprintf(
		`{"user":{"id":%q},"channel":{"name":"ops"},"actions":[{"value":%q}]}`, user, action)
	return "payload=" + url.QueryEscape(doc)
}

func signBody(at time.Time, body string) string {
	mac := hmac.New(sha256.New, []byte(signingSecret))
	fmt.Fprintf(mac, "v0:%d:%s", at.Unix(), body)
	return "v0=" + hex.EncodeToString(mac.Sum(nil))
}

func park(t *testing.T, store *ledger.Memory, run string) {
	t.Helper()
	scope := domain.Scope{Company: "acme", Area: "cx"}
	for _, step := range []domain.Step{
		{RunID: domain.RunID(run), Kind: domain.StepRunStarted, At: time.Now(),
			Scope: scope, AgentID: "triage", VersionID: "v1"},
		{RunID: domain.RunID(run), Kind: domain.StepApprovalRequested, At: time.Now(),
			Scope: scope, AgentID: "triage", VersionID: "v1",
			Payload: []byte(`{"tool":"crm.reply","rule":"write"}`)},
	} {
		if _, err := store.Append(context.Background(), step); err != nil {
			t.Fatalf("park: %v", err)
		}
	}
}

func principal(id string, role domain.Role, company, area string) domain.Principal {
	return domain.Principal{
		ID: domain.UserID(id), Kind: domain.PrincipalUser, Display: "Ana",
		Grants: []domain.Grant{{
			Scope: domain.Scope{Company: domain.CompanyID(company), Area: domain.AreaID(area)},
			Role:  role,
		}},
	}
}

type bindingSpy struct {
	bound map[string]domain.UserID
	// servesAt is the scope the connection serves; the zero value is the
	// installation's, which serves every scope.
	servesAt domain.Scope
	// err is a store that was away, which is not an account nobody bound.
	err error
	// onlyIn is the one conversation the accounts are bound in, as a binding
	// made inside a conversation is; empty is a binding on the connection.
	onlyIn string
}

func (b *bindingSpy) PrincipalFor(
	_ context.Context, _, conversation, account string,
) (domain.UserID, bool, error) {
	if b.err != nil {
		return "", false, b.err
	}
	if b.onlyIn != "" && conversation != b.onlyIn {
		return "", false, nil
	}
	id, ok := b.bound[account]
	return id, ok, nil
}

func (b *bindingSpy) Secrets(context.Context, string) (channel.Held, bool) {
	scope := b.servesAt
	if scope == (domain.Scope{}) {
		scope = domain.Scope{Company: domain.Installation}
	}
	return channel.Held{
		Credentials: channel.Credentials{Token: "xoxb-1", Signing: signingSecret},
		Scope:       scope,
	}, true
}

type directorySpy struct{ who domain.Principal }

func (d *directorySpy) PrincipalByID(
	_ context.Context, id domain.UserID,
) (domain.Principal, error) {
	if d.who.ID != id {
		return domain.Principal{}, fmt.Errorf("no such principal")
	}
	return d.who, nil
}

/*
The door acknowledges only what it has already written down.

Slack wants a 2xx in three seconds and retries what it does not get, so nothing
here opens a run. Moving the work off the request solves the retry and not the
crash: between acknowledging and opening there is a window, and a process that
dies inside it has told Slack the ask arrived and holds no record that it did.
The sender is satisfied and the question is gone.
*/
func TestSlackEvent_anAsk_isWrittenDownBeforeItIsAcknowledged(t *testing.T) {
	t.Parallel()
	hooks, _ := hooksFor(t, ledger.NewMemory(), nil, domain.Principal{})
	inbox := &inboxSpy{}
	hooks.WithArrivals(inbox)

	rec := deliver(t, hooks, "acme-slack", mentionEvent("Ev1"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want the ask acknowledged", rec.Code)
	}
	if len(inbox.received) != 1 || inbox.received[0].EventID != "Ev1" {
		t.Errorf("received = %+v, want the ask written down", inbox.received)
	}
}

func TestSlackEvent_aTicketDecisionIsWrittenBeforeSlackIsAcknowledged(t *testing.T) {
	t.Parallel()
	hooks, _ := hooksFor(t, ledger.NewMemory(), nil, domain.Principal{})
	inbox := &inboxSpy{}
	intent := channel.TicketIntent{
		Key: "ticket-key", Root: true,
		Scope: domain.Scope{Company: "acme", Area: "support"},
		Agent: "gateway-support", RunAs: "usr_gateway", AddressedBy: "bot:B-approvals",
	}
	hooks.WithArrivals(inbox).WithTicketRoutes(ticketRouterStub{intent: intent, routed: true})

	rec := deliver(t, hooks, "acme-slack", `{"type":"event_callback","event_id":"Ev-ticket",
	  "event":{"type":"message","channel":"C-tickets","user":"U9",
	           "text":"create an api key","ts":"1786.7"}}`)

	if rec.Code != http.StatusOK || len(inbox.received) != 1 {
		t.Fatalf("status=%d arrivals=%d", rec.Code, len(inbox.received))
	}
	if inbox.received[0].Ticket == nil || *inbox.received[0].Ticket != intent {
		t.Fatalf("ticket = %+v, want %+v", inbox.received[0].Ticket, intent)
	}
}

func TestSlackEvent_aTicketRouteThatCannotBeReadIsNotAcknowledged(t *testing.T) {
	t.Parallel()
	hooks, _ := hooksFor(t, ledger.NewMemory(), nil, domain.Principal{})
	inbox := &inboxSpy{}
	hooks.WithArrivals(inbox).WithTicketRoutes(ticketRouterStub{err: errors.New("settings unavailable")})

	rec := deliver(t, hooks, "acme-slack", `{"type":"event_callback","event_id":"Ev-ticket-failed",
	  "event":{"type":"message","channel":"C-tickets","user":"U9",
	           "text":"create an api key","ts":"1786.8"}}`)
	if rec.Code == http.StatusOK || len(inbox.received) != 0 {
		t.Fatalf("status=%d arrivals=%d; Slack would stop retrying", rec.Code, len(inbox.received))
	}
}

func TestSlackEvent_aMentionMarksTheSlackAccountAsSeen(t *testing.T) {
	t.Parallel()
	hooks, _ := hooksFor(t, ledger.NewMemory(), nil, domain.Principal{})
	inbox := &inboxSpy{}
	seen := &seenSpy{}
	hooks.WithArrivals(inbox).WithSeenAccounts(seen)

	rec := deliver(t, hooks, "acme-slack", mentionEvent("Ev-seen"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if seen.channel != "acme-slack" || seen.account != "U9" || seen.conversation != "C07-ops" {
		t.Fatalf("seen = %s/%s/%s, want the signed Slack account", seen.channel, seen.account, seen.conversation)
	}
	if len(inbox.received) != 1 {
		t.Fatalf("received = %+v, want the ask still written", inbox.received)
	}
}

// A write that did not happen is the one failure where the sender doing it
// again is what we want, so it is refused rather than acknowledged.
func TestSlackEvent_theInboxRefusesTheWrite_soDoesTheDoor(t *testing.T) {
	t.Parallel()
	hooks, _ := hooksFor(t, ledger.NewMemory(), nil, domain.Principal{})
	hooks.WithArrivals(&inboxSpy{err: errors.New("the database is away")})

	if rec := deliver(t, hooks, "acme-slack", mentionEvent("Ev2")); rec.Code == http.StatusOK {
		t.Error("an ask nobody wrote down was acknowledged")
	}
}

// And with nowhere to hold it at all. Acknowledging a question the platform
// will lose is worse than making the sender retry.
func TestSlackEvent_withNoInbox_refusesRatherThanLosingTheAsk(t *testing.T) {
	t.Parallel()
	hooks, _ := hooksFor(t, ledger.NewMemory(), nil, domain.Principal{})

	if rec := deliver(t, hooks, "acme-slack", mentionEvent("Ev3")); rec.Code == http.StatusOK {
		t.Error("an ask was acknowledged with nowhere to put it")
	}
}

// An unsigned delivery writes nothing. The handshake is answered only after
// the signature checks out, so a caller who guesses the path learns nothing
// from it either.
func TestSlackEvent_unsigned_writesNothing(t *testing.T) {
	t.Parallel()
	hooks, _ := hooksFor(t, ledger.NewMemory(), nil, domain.Principal{})
	inbox := &inboxSpy{}
	hooks.WithArrivals(inbox)

	req := httptest.NewRequest("POST", "/hooks/channel/acme-slack/slack/events",
		strings.NewReader(mentionEvent("Ev4")))
	req.SetPathValue("channel", "acme-slack")
	rec := httptest.NewRecorder()
	hooks.slackEvent(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want unauthorized", rec.Code)
	}
	if len(inbox.received) != 0 {
		t.Error("an unsigned delivery was written down")
	}
}

func TestSlackEvent_theHandshake_isAnsweredAndStoresNothing(t *testing.T) {
	t.Parallel()
	hooks, _ := hooksFor(t, ledger.NewMemory(), nil, domain.Principal{})
	inbox := &inboxSpy{}
	hooks.WithArrivals(inbox)

	rec := deliver(t, hooks, "acme-slack",
		`{"type":"url_verification","challenge":"abc123"}`)

	if !strings.Contains(rec.Body.String(), "abc123") {
		t.Errorf("body = %s, want the challenge echoed", rec.Body.String())
	}
	if len(inbox.received) != 0 {
		t.Error("a handshake was filed as an ask")
	}
}

func mentionEvent(id string) string {
	return fmt.Sprintf(`{"type":"event_callback","event_id":%q,
	  "event":{"type":"app_mention","channel":"C07-ops","user":"U9",
	           "text":"<@U07BOT> triagem esse chamado","ts":"1786.1"}}`, id)
}

func deliver(t *testing.T, hooks *ChannelHooks, name, body string) *httptest.ResponseRecorder {
	t.Helper()
	at := time.Now()
	req := httptest.NewRequest("POST", "/hooks/channel/"+name+"/slack/events",
		strings.NewReader(body))
	req.SetPathValue("channel", name)
	req.Header.Set("X-Slack-Request-Timestamp", fmt.Sprint(at.Unix()))
	req.Header.Set("X-Slack-Signature", signBody(at, body))

	rec := httptest.NewRecorder()
	hooks.slackEvent(rec, req)
	return rec
}

type inboxSpy struct {
	received []channel.Arrival
	err      error
}

type ticketRouterStub struct {
	intent channel.TicketIntent
	routed bool
	err    error
}

func (r ticketRouterStub) Route(
	context.Context, channel.TicketCandidate,
) (channel.TicketIntent, bool, error) {
	return r.intent, r.routed, r.err
}

func (i *inboxSpy) Receive(_ context.Context, a channel.Arrival) (bool, error) {
	if i.err != nil {
		return false, i.err
	}
	i.received = append(i.received, a)
	return true, nil
}

type seenSpy struct {
	channel      string
	account      string
	conversation string
}

func (s *seenSpy) MarkAccountSeen(
	_ context.Context, channelName, account, conversation string, _ time.Time,
) error {
	s.channel, s.account, s.conversation = channelName, account, conversation
	return nil
}

/*
A mention nobody can read is said out loud, not acknowledged quietly.

A message that is legitimately not for us — an ordinary line, a bot, an edit —
is acknowledged and forgotten, because there is nothing to fix and a retry
would deliver it forever. One we could not read is different: nobody sends
these on purpose, so somebody wants to know, and a silent 200 makes it
invisible to whatever produced it.
*/
func TestSlackEvent_aMentionWithNoConversation_isRefusedRatherThanSwallowed(t *testing.T) {
	t.Parallel()
	hooks, _ := hooksFor(t, ledger.NewMemory(), nil, domain.Principal{})
	inbox := &inboxSpy{}
	hooks.WithArrivals(inbox)

	rec := deliver(t, hooks, "acme-slack", `{"type":"event_callback","event_id":"Ev300",
	  "event":{"type":"app_mention","user":"U9","text":"<@U07BOT> triagem","ts":"1786.1"}}`)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want it refused", rec.Code)
	}
	if len(inbox.received) != 0 {
		t.Error("a mention with no conversation was filed")
	}
}

// And an ordinary message still is. It is not a failure and nothing about it
// will be different next time.
func TestSlackEvent_anOrdinaryMessage_isAcknowledgedAndForgotten(t *testing.T) {
	t.Parallel()
	hooks, _ := hooksFor(t, ledger.NewMemory(), nil, domain.Principal{})
	inbox := &inboxSpy{}
	seen := &seenSpy{}
	hooks.WithArrivals(inbox).WithSeenAccounts(seen)

	rec := deliver(t, hooks, "acme-slack", `{"type":"event_callback","event_id":"Ev301",
	  "event":{"type":"message","channel":"C07-ops","user":"U9","text":"bom dia","ts":"1786.2"}}`)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want it acknowledged", rec.Code)
	}
	if len(inbox.received) != 0 {
		t.Error("an ordinary message was filed as an ask")
	}
	if seen.account != "" {
		t.Fatalf("seen = %s, want ordinary channel chatter not recorded", seen.account)
	}
}

/*
A store that was away is not an account nobody bound.

Answered "not linked", somebody goes and asks an administrator to link an
account that is already linked, and the platform told them to. The two answers
look alike from here and mean opposite things to the person reading them.
*/
func TestSlackInteraction_theBindingCouldNotBeRead_doesNotSayUnbound(t *testing.T) {
	t.Parallel()
	store := ledger.NewMemory()
	park(t, store, "run-1")

	hooks, _ := hooksFor(t, store, nil, domain.Principal{})
	hooks.bindings = &bindingSpy{err: errors.New("the settings store is away")}

	rec := press(t, hooks, "acme-slack", "U9", "approve:run-1:2")

	body := rec.Body.String()
	// Neither of the two specific claims: not "unlinked", which sends somebody
	// to link an account that is already linked, and not "the directory lost
	// them", which the failure did not prove either. This message replaces the
	// original, so it is the last thing the reader is told.
	if strings.Contains(body, string(slack.AnswerUnbound)) {
		t.Errorf("body = %s, want it not to claim the account is unlinked", body)
	}
	if strings.Contains(body, string(slack.AnswerUnknown)) {
		t.Errorf("body = %s, want it not to claim the directory lost them", body)
	}
	// And it says the one thing that is true and useful: try again.
	if !strings.Contains(body, "try again") {
		t.Errorf("body = %s, want it to say the button is worth pressing again", body)
	}
}

package httpapi

import (
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/channel/slack"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/ledger"
)

/*
A press is judged in the conversation it was pressed in.

An account linked only inside one conversation decides there, and a press
anywhere else, a private message included, is from an account nobody linked.
The conversation is the channel's id: Slack also sends the name, and a name is
not what a binding is looked up by.
*/

func TestSlackInteraction_anAccountLinkedInTheConversation_decidesThere(t *testing.T) {
	t.Parallel()
	store := ledger.NewMemory()
	park(t, store, "run-here")
	hooks := conversationHooks(t, store)

	rec := pressIn(t, hooks, "C-sec", "approve:run-here:2")

	if !strings.Contains(rec.Body.String(), string(slack.AnswerApproved)) {
		t.Fatalf("answer = %s, want the run approved", rec.Body.String())
	}
}

func TestSlackInteraction_anAccountLinkedInAnotherConversation_isUnbound(t *testing.T) {
	t.Parallel()
	for _, elsewhere := range []string{"C-alerts", "D-private"} {
		store := ledger.NewMemory()
		park(t, store, "run-there")
		hooks := conversationHooks(t, store)

		rec := pressIn(t, hooks, elsewhere, "approve:run-there:2")

		if !strings.Contains(rec.Body.String(), string(slack.AnswerUnbound)) {
			t.Fatalf("in %s answer = %s, want the account refused as unbound", elsewhere, rec.Body.String())
		}
	}
}

func conversationHooks(t *testing.T, store *ledger.Memory) *ChannelHooks {
	t.Helper()
	ana := domain.Principal{
		ID: "usr_ana", Kind: domain.PrincipalUser, Display: "Ana",
		Grants: []domain.Grant{{Scope: domain.Scope{Company: "acme", Area: "cx"}, Role: domain.RoleApprover}},
	}
	return NewChannelHooks(NewServer(store, "test"),
		&bindingSpy{bound: map[string]domain.UserID{"U024": "usr_ana"}, onlyIn: "C-sec"},
		&directorySpy{who: ana}, func() time.Time { return time.Now() }, nil)
}

// pressIn is a press from U024 in a conversation Slack names by id and by a
// name that is not it.
func pressIn(t *testing.T, hooks *ChannelHooks, conversation, action string) *httptest.ResponseRecorder {
	t.Helper()
	doc := fmt.Sprintf(`{"user":{"id":"U024"},"channel":{"id":%q,"name":"renamed"},"actions":[{"value":%q}]}`,
		conversation, action)
	body := "payload=" + url.QueryEscape(doc)
	at := time.Now()
	req := httptest.NewRequest("POST", "/hooks/channel/acme-slack/slack", strings.NewReader(body))
	req.SetPathValue("channel", "acme-slack")
	req.Header.Set("X-Slack-Request-Timestamp", fmt.Sprint(at.Unix()))
	req.Header.Set("X-Slack-Signature", signBody(at, body))
	rec := httptest.NewRecorder()
	hooks.slackInteraction(rec, req)
	return rec
}

package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/ledger"
)

/*
The HTTP door keeps the socket's rule: a watched source replying inside its own
thread starts nothing.

Two doors read the same Slack events, and a rule only one of them holds is a
rule an installation escapes by switching transport. The reply is the second
half of a headlined announcement (#166); opening a run for it is the duplicate
triage this guards against.
*/
func TestSlackEvent_aWatchedSourceReplyingInsideAThread_startsNothing(t *testing.T) {
	t.Parallel()
	inbox := watchedHooks(t)

	rec := deliver(t, inbox.hooks, "acme-slack", watchedBotEvent("Ev-reply", "1786.51", "1786.50"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want the reply acknowledged", rec.Code)
	}
	if len(inbox.spy.received) != 0 {
		t.Fatalf("received = %+v, want a thread reply kept out of the inbox", inbox.spy.received)
	}
}

// The anchor: the same source and rule, the message that opens the thread.
func TestSlackEvent_aWatchedSourceOpeningAThread_isRecorded(t *testing.T) {
	t.Parallel()
	inbox := watchedHooks(t)

	rec := deliver(t, inbox.hooks, "acme-slack", watchedBotEvent("Ev-root", "1786.50", ""))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if len(inbox.spy.received) != 1 || inbox.spy.received[0].Agent != "troubleshooting-sre" {
		t.Fatalf("received = %+v, want the alert recorded for the watching agent", inbox.spy.received)
	}
}

type watchedDoor struct {
	hooks *ChannelHooks
	spy   *inboxSpy
}

func watchedHooks(t *testing.T) watchedDoor {
	t.Helper()
	hooks, _ := hooksFor(t, ledger.NewMemory(), nil, domain.Principal{})
	spy := &inboxSpy{}
	hooks.WithArrivals(spy).WithWatchRules(watchRulesStub{source: "B-alerts"})
	return watchedDoor{hooks: hooks, spy: spy}
}

type watchRulesStub struct {
	source      string
	attachments bool
}

func (r watchRulesStub) WatchFor(
	_ context.Context, _ channel.Via, _ string, source channel.Source,
) (channel.WatchRule, bool, error) {
	if !source.Matches([]string{r.source}) {
		return channel.WatchRule{}, false, nil
	}
	return channel.WatchRule{
		Agent: "troubleshooting-sre", RunAs: "usr_opsbot", Sources: []string{r.source},
		Attachments: r.attachments,
	}, true, nil
}

func watchedBotEvent(eventID, ts, thread string) string {
	threadField := ""
	if thread != "" {
		threadField = fmt.Sprintf(`,"thread_ts":%q`, thread)
	}
	return fmt.Sprintf(`{"type":"event_callback","event_id":%q,
	  "event":{"type":"message","subtype":"bot_message","channel":"C07","bot_id":"B-alerts",
	  "text":"security-sentinel finished","ts":%q%s}}`, eventID, ts, threadField)
}

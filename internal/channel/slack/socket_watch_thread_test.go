package slack_test

import (
	"context"
	"testing"

	"github.com/fuseone/agents/internal/channel/slack"
)

/*
A watched source answering inside its own thread starts nothing.

The platform's own announcement is the case that found this: a run that
declares a headline posts it to the channel and hangs the answer in its thread
(#166), two messages from one bot 70 ms apart. Each has its own event id, so
the inbox's dedupe lets both through, and a conversation watching that bot
opened two runs that answered the same thread twice. A watch is for new alerts
in the channel; a reply belongs to the alert it hangs from.
*/
func TestSocketReceiver_aWatchedSourceReplyingInsideAThread_startsNothing(t *testing.T) {
	t.Parallel()
	inbox := &socketInbox{}

	ack, err := watchedSocket(inbox).Handle(context.Background(),
		socketFrame("env-reply", watchedBotMessage("Ev-reply", "1786.51", "1786.50")))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if string(ack) != `{"envelope_id":"env-reply"}` {
		t.Fatalf("ack = %s, want the reply acknowledged so Slack stops retrying", ack)
	}
	if inbox.got.EventID != "" {
		t.Fatalf("arrival = %+v, want a thread reply kept out of the inbox", inbox.got)
	}
}

// The anchor for the test above: the same source, the same rule, the message
// that opens the thread. Without it, a watch that stopped matching anything
// would pass the reply test too.
func TestSocketReceiver_aWatchedSourceOpeningAThread_isRecorded(t *testing.T) {
	t.Parallel()
	inbox := &socketInbox{}

	_, err := watchedSocket(inbox).Handle(context.Background(),
		socketFrame("env-root", watchedBotMessage("Ev-root", "1786.50", "")))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if inbox.got.EventID != "Ev-root" || inbox.got.Agent != "troubleshooting-sre" {
		t.Fatalf("arrival = %+v, want the alert recorded for the watching agent", inbox.got)
	}
}

// Slack marks the parent of a thread with thread_ts equal to its own ts on
// some deliveries. That is still the message that opened the thread.
func TestSocketReceiver_aWatchedMessageThatIsItsOwnThreadParent_isRecorded(t *testing.T) {
	t.Parallel()
	inbox := &socketInbox{}

	_, err := watchedSocket(inbox).Handle(context.Background(),
		socketFrame("env-parent", watchedBotMessage("Ev-parent", "1786.50", "1786.50")))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if inbox.got.EventID != "Ev-parent" {
		t.Fatalf("arrival = %+v, want the thread parent recorded", inbox.got)
	}
}

func watchedSocket(inbox *socketInbox) slack.SocketReceiver {
	return slack.SocketReceiver{
		Channel: "acme-slack",
		Inbox:   inbox,
		Rules: socketRules{
			source: "B-alerts", agent: "troubleshooting-sre", runAs: "usr_opsbot",
		},
	}
}

// watchedBotMessage is a bot post from the watched source; thread is empty for
// a message posted straight to the channel.
func watchedBotMessage(eventID, ts, thread string) map[string]any {
	event := map[string]any{
		"type": "message", "subtype": "bot_message",
		"channel": "C07", "bot_id": "B-alerts",
		"text": "security-sentinel finished", "ts": ts,
	}
	if thread != "" {
		event["thread_ts"] = thread
	}
	return map[string]any{
		"type": "event_callback", "event_id": eventID, "event": event,
	}
}

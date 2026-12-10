package slack_test

import (
	"context"
	"testing"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channel/slack"
)

// The socket door keeps the HTTP door's rule: a file share opens a run only
// where the conversation reads attachments, and is never offered to tickets.
func TestSocketReceiver_aFileShareWithoutTheAttachmentsChoice_startsNothing(t *testing.T) {
	t.Parallel()
	inbox := &socketInbox{}

	ack, err := fileShareSocket(inbox, false, nil).Handle(context.Background(),
		socketFrame("env-file-off", fileShareMessage("Ev-file-off")))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if string(ack) != `{"envelope_id":"env-file-off"}` || inbox.got.EventID != "" {
		t.Fatalf("ack = %s, arrival = %+v, want acknowledged and kept out", ack, inbox.got)
	}
}

func TestSocketReceiver_aFileShareWithTheAttachmentsChoice_isRecorded(t *testing.T) {
	t.Parallel()
	inbox := &socketInbox{}

	_, err := fileShareSocket(inbox, true, nil).Handle(context.Background(),
		socketFrame("env-file-on", fileShareMessage("Ev-file-on")))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if inbox.got.EventID != "Ev-file-on" || inbox.got.Agent != "troubleshooting-sre" {
		t.Fatalf("arrival = %+v, want the file share recorded", inbox.got)
	}
}

func TestSocketReceiver_aFileShare_isNotOfferedToTickets(t *testing.T) {
	t.Parallel()
	inbox := &socketInbox{}
	// A router that claims everything: if it were asked, the arrival would
	// carry its ticket.
	router := socketTicketRouter{routed: true, intent: channel.TicketIntent{Key: "tk-1"}}

	_, err := fileShareSocket(inbox, true, router).Handle(context.Background(),
		socketFrame("env-file-ticket", fileShareMessage("Ev-file-ticket")))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if inbox.got.Ticket != nil {
		t.Fatalf("arrival = %+v, want no ticket for a file share", inbox.got)
	}
}

func fileShareSocket(inbox *socketInbox, attachments bool, tickets channel.TicketRouter) slack.SocketReceiver {
	return slack.SocketReceiver{
		Channel: "acme-slack",
		Inbox:   inbox,
		Tickets: tickets,
		Rules: socketRules{
			source: "U-ops", agent: "troubleshooting-sre", runAs: "usr_opsbot",
			attachments: attachments,
		},
	}
}

func fileShareMessage(eventID string) map[string]any {
	return map[string]any{
		"type": "event_callback", "event_id": eventID,
		"event": map[string]any{
			"type": "message", "subtype": "file_share", "channel": "C07",
			"user": "U-ops", "text": "o log", "ts": "1786.60",
			"files": []map[string]any{{"id": "F1"}},
		},
	}
}

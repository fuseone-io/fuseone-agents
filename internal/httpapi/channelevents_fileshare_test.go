package httpapi

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/ledger"
)

/*
A file shared in a watched conversation opens a run only where the conversation
reads attachments.

Before attachments existed the parser dropped every file share. Letting them
through to the watch filter must not change what a conversation that never
asked for files receives: there the door drops it exactly as before.
*/
func TestSlackEvent_aFileShareWithoutTheAttachmentsChoice_startsNothing(t *testing.T) {
	t.Parallel()
	door := fileShareHooks(t, false, nil)

	rec := deliver(t, door.hooks, "acme-slack", fileShareEvent("Ev-file-off"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want the file share acknowledged", rec.Code)
	}
	if len(door.spy.received) != 0 {
		t.Fatalf("received = %+v, want the file share kept out of the inbox", door.spy.received)
	}
}

// The anchor: the same message, a conversation that reads attachments.
func TestSlackEvent_aFileShareWithTheAttachmentsChoice_isRecorded(t *testing.T) {
	t.Parallel()
	door := fileShareHooks(t, true, nil)

	deliver(t, door.hooks, "acme-slack", fileShareEvent("Ev-file-on"))

	if len(door.spy.received) != 1 || door.spy.received[0].Agent != "troubleshooting-sre" {
		t.Fatalf("received = %+v, want the file share recorded for the watching agent", door.spy.received)
	}
}

// A file share is never a ticket message: tickets kept reading what they read
// before attachments, and the router is not asked.
func TestSlackEvent_aFileShare_isNotOfferedToTickets(t *testing.T) {
	t.Parallel()
	tickets := &scopedTicketRoutes{}
	door := fileShareHooks(t, true, tickets)

	deliver(t, door.hooks, "acme-slack", fileShareEvent("Ev-file-ticket"))

	if tickets.got.Message != "" {
		t.Fatalf("ticket candidate = %+v, want the router never asked", tickets.got)
	}
}

func fileShareHooks(t *testing.T, attachments bool, tickets channel.TicketRouter) watchedDoor {
	t.Helper()
	hooks, _ := hooksFor(t, ledger.NewMemory(), nil, domain.Principal{})
	spy := &inboxSpy{}
	hooks.WithArrivals(spy).WithWatchRules(watchRulesStub{source: "U-ops", attachments: attachments})
	if tickets != nil {
		hooks.WithTicketRoutes(tickets)
	}
	return watchedDoor{hooks: hooks, spy: spy}
}

func fileShareEvent(eventID string) string {
	return fmt.Sprintf(`{"type":"event_callback","event_id":%q,
	  "event":{"type":"message","subtype":"file_share","channel":"C07","user":"U-ops",
	  "text":"o log","ts":"1786.60","files":[{"id":"F1"}]}}`, eventID)
}

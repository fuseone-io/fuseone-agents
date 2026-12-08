package connect

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channel/slack"
)

/*
The driver a connection is built with is what decides whether its cards carry
buttons. A socket connection with an app-level token receives presses down its
session, so the card the driver posts offers both answers; without the token
nothing would come back, and the card offers none.
*/
func TestSlackDriver_buttonsFollowWhetherPressesCanArrive(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		conn  channel.Connection
		creds channel.Credentials
		want  bool
	}{
		{"socket with an app-level token", channel.Connection{DeliveryMode: channel.DeliverySocket},
			channel.Credentials{Token: "xoxb", AppToken: "xapp"}, true},
		{"socket without one", channel.Connection{DeliveryMode: channel.DeliverySocket},
			channel.Credentials{Token: "xoxb", Signing: "s"}, false},
		{"http with a signing secret", channel.Connection{DeliveryMode: channel.DeliveryHTTP},
			channel.Credentials{Token: "xoxb", Signing: "s"}, true},
	} {
		sent := postedBy(t, drivers["slack"](tc.conn, tc.creds))
		if got := strings.Contains(sent, `"type":"actions"`); got != tc.want {
			t.Errorf("%s: buttons offered = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func postedBy(t *testing.T, driver Driver) string {
	t.Helper()
	body := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true,"ts":"1.1"}`)
	}))
	defer server.Close()

	poster, ok := driver.(*slack.Poster)
	if !ok {
		t.Fatalf("driver = %T, want the Slack poster", driver)
	}
	if _, err := poster.WithEndpointBase(server.URL).Post(t.Context(), channel.Conversation{ID: "C07"},
		channel.Message{Event: channel.EventParked, RunID: "run-1", Tool: "crm.reply", AtSeq: 12,
			AwaitingDecision: true}); err != nil {
		t.Fatalf("post: %v", err)
	}
	return body
}

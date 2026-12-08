package channel_test

import (
	"testing"

	"github.com/fuseone/agents/internal/channel"
)

/*
Whether a connection's messages may carry buttons.

A button is a promise that pressing it does something, so it is offered only
where a press can come back and be proved genuine: over HTTP, by the signing
secret; over Socket Mode, by the session the app-level token opens. A socket
connection used to be refused outright, which left every installation that
cannot expose a public URL with no way to decide from a conversation.
*/
func TestReceivesPresses(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		mode  string
		creds channel.Credentials
		want  bool
	}{
		{"http with a signing secret", channel.DeliveryHTTP, channel.Credentials{Signing: "s"}, true},
		{"unset mode reads as http", "", channel.Credentials{Signing: "s"}, true},
		{"http without a signing secret", channel.DeliveryHTTP, channel.Credentials{AppToken: "xapp"}, false},
		{"socket with an app-level token", channel.DeliverySocket, channel.Credentials{AppToken: "xapp"}, true},
		// A signing secret proves nothing on a session that never opens.
		{"socket without an app-level token", channel.DeliverySocket, channel.Credentials{Signing: "s"}, false},
		// A mode this version does not know opens nothing, buttons included.
		{"unknown mode", "carrier-pigeon", channel.Credentials{Signing: "s", AppToken: "xapp"}, false},
	} {
		got := channel.ReceivesPresses(channel.Connection{DeliveryMode: tc.mode}, tc.creds)
		if got != tc.want {
			t.Errorf("%s: ReceivesPresses = %v, want %v", tc.name, got, tc.want)
		}
	}
}

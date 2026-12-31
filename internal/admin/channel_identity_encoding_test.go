package admin_test

import (
	"encoding/json"
	"testing"

	"github.com/fuseone/agents/internal/admin"
)

// A connection's revision is a digest over the bindings attached to it, encoded like this. A
// binding on the connection has to encode exactly as it did before bindings could be made in
// a conversation: otherwise every connection's revision moves on upgrade, and every console
// holding one is refused its next save for a change nobody made.
func TestChannelIdentityEncoding_aBindingOnTheConnection_isAsBeforeConversationBindings(t *testing.T) {
	t.Parallel()
	got, err := json.Marshal(admin.ChannelIdentity{
		Channel: "acme-slack", Account: "U1", Principal: "usr_ana", Display: "Ana",
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	const before = `{"Channel":"acme-slack","Account":"U1","Principal":"usr_ana","Display":"Ana","Unreadable":false,"Misplaced":false}`
	if string(got) != before {
		t.Fatalf("encoding = %s, want the encoding before conversation bindings %s", got, before)
	}
}

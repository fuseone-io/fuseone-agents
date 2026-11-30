package httpapi

import (
	"testing"

	"github.com/fuseone/agents/internal/domain"
)

// A credential the provider refused to renew says so, for the person to
// reconnect; one that holds says nothing.
func TestMCPUserCredentialOf_saysWhenThePersonMustReconnect(t *testing.T) {
	if got := mcpUserCredentialOf(domain.MCPPersonalCredential{Server: "crm", NeedsReconnect: true}); !valueOr(got.NeedsReconnect) {
		t.Errorf("needsReconnect = %v, want true", got.NeedsReconnect)
	}
	if got := mcpUserCredentialOf(domain.MCPPersonalCredential{Server: "crm"}); got.NeedsReconnect != nil {
		t.Errorf("needsReconnect = %v, want it absent", *got.NeedsReconnect)
	}
}

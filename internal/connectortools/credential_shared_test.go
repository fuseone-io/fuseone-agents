package connectortools

import (
	"context"
	"testing"

	"github.com/fuseone/agents/internal/domain"
)

/*
A SQL instance shared with an area is shared with its authority (NT-020): it is
found by its reach against the run, and its Vault by the SQL instance's own
origin, the rule ValidateBindings applies when the binding is saved. The Vault
itself is never widened to the shared area.
*/

func sharedSQL() []Instance {
	cx := area("acme", "cx")
	vault := vaultInstance("prod", cx)
	vault.Token, vault.HasToken = "", true
	sql := sqlInstance(cx, vaultRole("prod"))
	sql.SharedWith = []domain.AreaID{"fin"}
	return []Instance{vault, sql}
}

func TestCredentialResolver_aSharedArea_getsTheAuthorityTheOriginBound(t *testing.T) {
	t.Parallel()
	resolver := configured(sharedSQL()...)
	authority, err := resolver.Resolve(context.Background(), "app-x", area("acme", "fin"))
	if err != nil {
		t.Fatalf("Resolve from the shared area: %v", err)
	}
	if authority.Issuance().VaultInstance != "prod" {
		t.Errorf("issuance = %+v, want the vault the origin bound", authority.Issuance())
	}
}

func TestCredentialResolver_anAreaItIsNotSharedWith_isRefusedBeforeVault(t *testing.T) {
	t.Parallel()
	spy := issuer()
	resolver := NewCredentialResolver(staticConfig(sharedSQL()), tokenFor(sharedSQL()), spy)
	if _, err := resolver.Resolve(context.Background(), "app-x", area("acme", "ops")); err == nil {
		t.Fatal("an area the instance is not shared with was given a credential")
	}
	if spy.calls != 0 {
		t.Fatalf("vault was contacted %d times for a run out of reach", spy.calls)
	}
}

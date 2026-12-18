package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/settings"
)

func writeAt(t *testing.T, instances *admin.ConnectorInstances, instance connectortools.Instance, token *string) error {
	t.Helper()
	_, err := instances.WriteConnectorInstance(context.Background(), admin.ConnectorWrite{
		By: "usr_ana", ScopeKind: settings.ScopeArea, Scope: sharedOrigin, Instance: instance, Token: token,
	})
	return err
}

func storedToken(t *testing.T, instances *admin.ConnectorInstances, name string) bool {
	t.Helper()
	listed, err := instances.ConnectorInstances(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, instance := range listed {
		if instance.Name == name {
			return instance.HasToken
		}
	}
	t.Fatalf("instance %s not listed", name)
	return false
}

// A stored token belongs to the endpoint it was given for: a write that changes
// where the token goes and leaves the token out is refused, and the same write
// with the token passes.
func TestWriteConnectorInstance_endpointChangedWithoutToken_refused(t *testing.T) {
	moves := map[string]struct {
		instance func() connectortools.Instance
		move     func(*connectortools.Instance)
	}{
		"vault address": {func() connectortools.Instance { return vaultInstance("certs", true) },
			func(i *connectortools.Instance) { i.Vault.Address = "https://vault-2.example" }},
		"cloudflare base url": {cloudflareInstance,
			func(i *connectortools.Instance) { i.Cloudflare.BaseURL = "https://cf.other.example/client/v4" }},
	}
	for name, tc := range moves {
		t.Run(name, func(t *testing.T) {
			instances, _ := sharedFixture(t)
			token := "the-token"
			if err := writeAt(t, instances, tc.instance(), &token); err != nil {
				t.Fatalf("first write: %v", err)
			}
			moved := tc.instance()
			tc.move(&moved)
			if err := writeAt(t, instances, moved, nil); !errors.Is(err, admin.ErrCredentialBound) {
				t.Fatalf("err = %v, want the token bound to its endpoint", err)
			}
			if err := writeAt(t, instances, moved, &token); err != nil {
				t.Fatalf("the same change with the token: %v", err)
			}
		})
	}
}

// A change that leaves the endpoint alone keeps the stored token.
func TestWriteConnectorInstance_endpointKeptWithoutToken_keepsTheToken(t *testing.T) {
	instances, _ := sharedFixture(t)
	token := "the-token"
	if err := writeAt(t, instances, vaultInstance("certs", true), &token); err != nil {
		t.Fatalf("first write: %v", err)
	}
	edited := vaultInstance("certs", true)
	edited.Vault.Address += "/"
	edited.Vault.AllowedPathPrefixes = []string{"certs", "keys"}
	if err := writeAt(t, instances, edited, nil); err != nil {
		t.Fatalf("edit without the token: %v", err)
	}
	if !storedToken(t, instances, "certs") {
		t.Fatal("the token was dropped")
	}
}

// A change of connector is a change of endpoint.
func TestWriteConnectorInstance_connectorChangedWithoutToken_refused(t *testing.T) {
	instances, _ := sharedFixture(t)
	token := "the-token"
	edge := cloudflareInstance()
	if err := writeAt(t, instances, edge, &token); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if err := writeAt(t, instances, vaultInstance(edge.Name, true), nil); !errors.Is(err, admin.ErrCredentialBound) {
		t.Fatalf("err = %v, want the token bound to its endpoint", err)
	}
}

// A disabled instance keeps its token too, so it is bound all the same: the
// rule is about the stored token, not about whether it is used today.
func TestWriteConnectorInstance_disabledEndpointChangedWithoutToken_refused(t *testing.T) {
	instances, _ := sharedFixture(t)
	token := "the-token"
	if err := writeAt(t, instances, vaultInstance("certs", false), &token); err != nil {
		t.Fatalf("first write: %v", err)
	}
	moved := vaultInstance("certs", false)
	moved.Vault.Address = "https://vault-2.example"
	if err := writeAt(t, instances, moved, nil); !errors.Is(err, admin.ErrCredentialBound) {
		t.Fatalf("err = %v, want the token bound to its endpoint", err)
	}
}

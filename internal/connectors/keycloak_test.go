package connectors

import "testing"

// The writes are write, not destructive: every disable is undone by an
// enable. Neither is ever served from a cache, and a policy decides whether a
// person must approve (NT-021).
func TestCatalog_keycloakHasTwoReadsAndTwoPolicyWritesNeverCached(t *testing.T) {
	t.Parallel()

	connector := connectorByID(t, "keycloak")
	want := map[string]struct {
		effect   Effect
		approval Approval
	}{
		"keycloak.list_clients":   {EffectRead, ApprovalNone},
		"keycloak.get_client":     {EffectRead, ApprovalNone},
		"keycloak.disable_client": {EffectWrite, ApprovalPolicy},
		"keycloak.enable_client":  {EffectWrite, ApprovalPolicy},
	}
	if len(connector.Operations) != len(want) {
		t.Fatalf("keycloak operations = %d, want %d", len(connector.Operations), len(want))
	}
	for id, w := range want {
		op := operationByID(t, connector, id)
		if len(op.Effects) != 1 || op.Effects[0] != w.effect {
			t.Errorf("%s effects = %v, want only %s", id, op.Effects, w.effect)
		}
		if op.Approval != w.approval {
			t.Errorf("%s approval = %q, want %q", id, op.Approval, w.approval)
		}
		if op.CachePolicy != CacheNever {
			t.Errorf("%s cache policy = %q, want never", id, op.CachePolicy)
		}
		if op.SecretHandling != SecretNone {
			t.Errorf("%s secret handling = %q, want none", id, op.SecretHandling)
		}
	}
}

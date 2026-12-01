package connectortools

import (
	"context"
	"errors"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/ticket"
)

/*
The attempt fence (NT-020) admits a Gravitee attempt only while the stored
instance is a Gravitee instance, enabled, whose reach reaches the call. It reads
the row it locks, never a worker's copy: a worker can hold an old reach for 30
seconds.
*/
func TestGraviteeAttemptFence_admitsOnlyWhatTheStoredRowReaches(t *testing.T) {
	pool := graviteeTestPool(t)
	store := graviteeSettingsStore(t, pool)
	origin := area("gravitee-authority-test", "runtime")
	partner := area("gravitee-authority-test", "partner")
	elsewhere := area("gravitee-authority-test", "elsewhere")
	writeConnectorSetting(t, store, settings.ScopeArea, origin, graviteeVault("secrets", origin), "vault-token")
	stored := func(change func(*Instance)) {
		t.Helper()
		instance := graviteeInstance(origin, graviteeSource("secrets"))
		instance.SharedWith = []domain.AreaID{"partner"}
		change(&instance)
		writeConnectorSetting(t, store, settings.ScopeArea, origin, instance, "")
	}
	admit := func(scope domain.Scope) error {
		t.Helper()
		tx, err := pool.Begin(t.Context())
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		return GraviteeAttemptFence{}.Admit(t.Context(), tx, ticket.ExternalAttemptInput{Instance: "apim", Scope: scope})
	}

	stored(func(*Instance) {})
	for name, one := range map[string]struct {
		scope domain.Scope
		want  error
	}{
		"the origin":                    {origin, nil},
		"an area it is shared with":     {partner, nil},
		"an area it is not shared with": {elsewhere, ErrAttemptOutOfReach},
	} {
		if err := admit(one.scope); !errors.Is(err, one.want) || (one.want == nil && err != nil) {
			t.Errorf("%s: err = %v, want %v", name, err, one.want)
		}
	}

	stored(func(i *Instance) { i.Enabled = false })
	if err := admit(origin); !errors.Is(err, ErrAttemptAuthorityChanged) {
		t.Errorf("disabled: err = %v, want the authority changed", err)
	}
	if _, err := pool.Exec(t.Context(), `update settings set value = jsonb_set(value, '{connector}', '"cloudflare"'), enabled = true
		where kind = 'connector_instance' and name = 'apim'`); err != nil {
		t.Fatalf("change the connector: %v", err)
	}
	if err := admit(origin); !errors.Is(err, ErrAttemptAuthorityChanged) {
		t.Errorf("another connector: err = %v, want the authority changed", err)
	}
	if _, err := pool.Exec(t.Context(), `delete from settings where kind = 'connector_instance' and name = 'apim'`); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := admit(origin); !errors.Is(err, ErrAttemptAuthorityChanged) {
		t.Errorf("no row: err = %v, want the authority changed", err)
	}
}

// What the fence cannot read is not a refusal: it propagates, and the call
// does not report a change of authority nobody made.
func TestGraviteeAttemptFence_anUnreadableRow_propagates(t *testing.T) {
	pool := graviteeTestPool(t)
	store := graviteeSettingsStore(t, pool)
	origin := area("gravitee-authority-test", "runtime")
	writeConnectorSetting(t, store, settings.ScopeArea, origin, graviteeInstance(origin, graviteeSource("secrets")), "")
	if _, err := pool.Exec(t.Context(), `update settings set value = '{"connector": 7}'
		where kind = 'connector_instance' and name = 'apim'`); err != nil {
		t.Fatalf("corrupt the row: %v", err)
	}
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	err = GraviteeAttemptFence{}.Admit(t.Context(), tx, ticket.ExternalAttemptInput{Instance: "apim", Scope: origin})
	if !errors.Is(err, ErrAttemptFenceRead) || errors.Is(err, ErrAttemptAuthorityChanged) || errors.Is(err, ErrAttemptOutOfReach) {
		t.Fatalf("err = %v, want it propagated as unreadable", err)
	}
	if err := (GraviteeAttemptFence{}).Admit(t.Context(), nil, ticket.ExternalAttemptInput{Instance: "apim", Scope: origin}); err == nil {
		t.Fatal("the fence admitted an attempt with no transaction to lock in")
	}
}

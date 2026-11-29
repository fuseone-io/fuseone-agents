package admin_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
)

/*
A personal grant the provider refuses to renew (invalid_grant) is over: no
retry can bring it back, only the person signing in again. It is marked so,
used by nobody, neither for calls nor to discover the server, and said to the
person in Credentials, until they reconnect. Any other failure is not that.
*/

func refusedBy(err error) func(context.Context, domain.MCPOAuthGrant) (domain.MCPOAuthGrant, error) {
	return func(context.Context, domain.MCPOAuthGrant) (domain.MCPOAuthGrant, error) {
		return domain.MCPOAuthGrant{}, err
	}
}

var invalidGrant = fmt.Errorf("oauth refresh: %w", admin.ErrGrantRefused)

func (w renewWorld) listed(t *testing.T, principal domain.UserID) domain.MCPPersonalCredential {
	t.Helper()
	all, err := w.i.MCPPersonalCredentials(context.Background(), principal)
	if err != nil || len(all) != 1 {
		t.Fatalf("MCPPersonalCredentials = %+v, %v", all, err)
	}
	return all[0]
}

func TestRenewMCPOAuth_aPersonalGrantTheProviderRefuses_isUsedByNobodyUntilReconnected(t *testing.T) {
	w := newRenewWorld(t)
	ctx := context.Background()
	if _, err := w.i.RenewMCPOAuth(ctx, renewal("usr_ana", refusedBy(invalidGrant))); !errors.Is(err, admin.ErrGrantRefused) {
		t.Fatalf("RenewMCPOAuth = %v, want the refusal", err)
	}

	if _, found, err := w.i.MCPPersonalCredential(ctx, domain.Scope{}, "crm", "usr_ana"); err != nil || found {
		t.Errorf("MCPPersonalCredential = found %v, %v; want it used by nobody", found, err)
	}
	if who, found, err := w.i.MCPPersonalDiscoverer(ctx, domain.Scope{}, "crm"); err != nil || found {
		t.Errorf("MCPPersonalDiscoverer = %q %v, %v; want nobody to discover as", who, found, err)
	}
	if present, err := w.i.MCPPersonalCredentialPresence(ctx, "usr_ana", []string{"crm"}); err != nil || present["crm"] {
		t.Errorf("presence = %v, %v; want none", present, err)
	}
	if got := w.listed(t, "usr_ana"); !got.NeedsReconnect {
		t.Errorf("listed = %+v, want it said to need reconnecting", got)
	}
	var events int
	if err := w.pool.QueryRow(ctx, `select count(*) from admin_events
		where action = 'mcp_personal_oauth.refused' and target = 'crm'`).Scan(&events); err != nil || events != 1 {
		t.Errorf("refusal events = %d, %v; want one", events, err)
	}

	fresh := grant("ana-new", "ana-refresh-9", spentAt.Add(time.Hour))
	if err := w.i.PutMCPPersonalCredential(ctx, "usr_ana", platform, "crm", domain.MCPCredentialPatch{OAuth: &fresh}); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	if _, found, _ := w.i.MCPPersonalCredential(ctx, domain.Scope{}, "crm", "usr_ana"); !found {
		t.Error("the credential stayed unusable after reconnecting")
	}
	if got := w.listed(t, "usr_ana"); got.NeedsReconnect {
		t.Errorf("listed = %+v, want reconnecting to clear it", got)
	}
}

func TestRenewMCPOAuth_anyOtherFailure_isNotARefusal(t *testing.T) {
	w := newRenewWorld(t)
	ctx := context.Background()
	if _, err := w.i.RenewMCPOAuth(ctx, renewal("usr_ana", refusedBy(errors.New("the provider did not answer")))); err == nil {
		t.Fatal("RenewMCPOAuth succeeded")
	}
	if _, found, _ := w.i.MCPPersonalCredential(ctx, domain.Scope{}, "crm", "usr_ana"); !found {
		t.Error("a provider that did not answer marked the credential unusable")
	}
}

// The server's own grant is not marked: who reconnects it is a configuration
// question, and the server keeps saying it does not answer, as before.
func TestRenewMCPOAuth_theServersGrantRefused_isNotMarked(t *testing.T) {
	w := newRenewWorld(t)
	was := w.stored(t, "")
	if _, err := w.i.RenewMCPOAuth(context.Background(), renewal("", refusedBy(invalidGrant))); !errors.Is(err, admin.ErrGrantRefused) {
		t.Fatalf("RenewMCPOAuth = %v, want the refusal", err)
	}
	if got := w.stored(t, ""); !got.Equal(was) {
		t.Errorf("shared grant = %+v, want it as it was", got)
	}
}

// A write that leaves the refused grant in place, as an empty one does, keeps
// it set aside: only a grant other than the one refused clears the mark.
func TestRenewMCPOAuth_aWriteKeepingTheRefusedGrant_keepsItSetAside(t *testing.T) {
	w := newRenewWorld(t)
	ctx := context.Background()
	if _, err := w.i.RenewMCPOAuth(ctx, renewal("usr_ana", refusedBy(invalidGrant))); !errors.Is(err, admin.ErrGrantRefused) {
		t.Fatalf("RenewMCPOAuth = %v, want the refusal", err)
	}

	if err := w.i.PutMCPPersonalCredential(ctx, "usr_ana", platform, "crm", domain.MCPCredentialPatch{}); err != nil {
		t.Fatalf("an empty write: %v", err)
	}

	if _, found, _ := w.i.MCPPersonalCredential(ctx, domain.Scope{}, "crm", "usr_ana"); found {
		t.Error("an empty write handed the refused grant back to the worker")
	}
	if got := w.listed(t, "usr_ana"); !got.NeedsReconnect {
		t.Errorf("listed = %+v, want it still needing a reconnect", got)
	}
}

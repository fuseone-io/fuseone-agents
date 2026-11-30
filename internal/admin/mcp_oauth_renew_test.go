package admin_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/testdb"
	"github.com/fuseone/agents/internal/vault"
)

/*
One renewal of a stored grant at a time, across every worker.

A provider that rotates refresh tokens spends the old one on each renewal, and
one that detects reuse may end the whole session when the spent one comes back.
Two workers renewing the same grant at once, as both do right after a deploy,
is exactly that. So a renewal holds the grant's row, reads what is stored now,
and asks the provider only when that is still spent: the worker that waited
takes the grant the other one stored.
*/

var spentAt = time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)

func spent(g domain.MCPOAuthGrant) bool {
	return g.AccessToken == "" || (g.ExpiresAtUnix != 0 && g.ExpiresAtUnix <= spentAt.Unix())
}

func grant(access, refresh string, expires time.Time) domain.MCPOAuthGrant {
	return domain.MCPOAuthGrant{
		AccessToken: access, RefreshToken: refresh, TokenURL: "https://issuer.example/token",
		ExpiresAtUnix: expires.Unix(),
	}
}

type renewWorld struct {
	pool *pgxpool.Pool
	i    *admin.Integrations
}

// newRenewWorld holds the server "crm" with a spent shared grant, and Ana's
// spent personal grant for it.
func newRenewWorld(t *testing.T) renewWorld {
	t.Helper()
	pool := testdb.Isolated(t)
	v, err := vault.New(make([]byte, 32), "test")
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	w := renewWorld{pool: pool, i: admin.NewIntegrations(pool, settings.NewStore(pool, v))}
	ctx := context.Background()
	shared := grant("shared-old", "shared-refresh-1", spentAt.Add(-time.Hour))
	if err := w.i.PutMCPServer(ctx, "usr_curator", platform, domain.MCPServer{
		Name: "crm", Transport: domain.TransportHTTP, URL: "https://mcp.example.com/crm", Enabled: true,
	}, domain.MCPCredentialPatch{OAuth: &shared}); err != nil {
		t.Fatalf("PutMCPServer: %v", err)
	}
	personal := grant("ana-old", "ana-refresh-1", spentAt.Add(-time.Hour))
	if err := w.i.PutMCPPersonalCredential(ctx, "usr_ana", platform, "crm",
		domain.MCPCredentialPatch{OAuth: &personal}); err != nil {
		t.Fatalf("PutMCPPersonalCredential: %v", err)
	}
	return w
}

// stored is the grant held now, Ana's or the server's.
func (w renewWorld) stored(t *testing.T, principal domain.UserID) domain.MCPOAuthGrant {
	t.Helper()
	ctx := context.Background()
	if principal == "" {
		creds, err := w.i.MCPCredentials(ctx, "crm")
		if err != nil || creds.OAuth == nil {
			t.Fatalf("MCPCredentials = %+v, %v", creds, err)
		}
		return *creds.OAuth
	}
	creds, found, err := w.i.MCPPersonalCredential(ctx, domain.Scope{}, "crm", principal)
	if err != nil || !found || creds.OAuth == nil {
		t.Fatalf("MCPPersonalCredential = %+v, %v, %v", creds, found, err)
	}
	return *creds.OAuth
}

func renewal(principal domain.UserID, renew func(context.Context, domain.MCPOAuthGrant) (domain.MCPOAuthGrant, error)) admin.MCPOAuthRenewal {
	return admin.MCPOAuthRenewal{Server: "crm", Principal: principal, Spent: spent, Renew: renew}
}

var whose = map[string]domain.UserID{"the server's": "", "a person's": "usr_ana"}

func TestRenewMCPOAuth_aSpentGrant_isRenewedFromWhatIsStored_andStored(t *testing.T) {
	for name, principal := range whose {
		t.Run(name, func(t *testing.T) {
			w := newRenewWorld(t)
			was := w.stored(t, principal)
			var asked domain.MCPOAuthGrant
			got, err := w.i.RenewMCPOAuth(context.Background(), renewal(principal,
				func(_ context.Context, current domain.MCPOAuthGrant) (domain.MCPOAuthGrant, error) {
					asked = current
					next := current
					next.AccessToken, next.RefreshToken = "fresh", "refresh-2"
					next.ExpiresAtUnix = spentAt.Add(time.Hour).Unix()
					return next, nil
				}))
			if err != nil {
				t.Fatalf("RenewMCPOAuth: %v", err)
			}
			if !asked.Equal(was) {
				t.Errorf("renewed from %+v, want the stored %+v", asked, was)
			}
			if got.AccessToken != "fresh" || w.stored(t, principal).RefreshToken != "refresh-2" {
				t.Errorf("renewed = %+v, stored = %+v; want the renewal returned and stored", got, w.stored(t, principal))
			}
		})
	}
}

// Another worker renewed it already: what is stored is used, and the provider
// is not asked again with a refresh token already spent.
func TestRenewMCPOAuth_aGrantRenewedMeanwhile_isTakenWithoutAskingTheProvider(t *testing.T) {
	for name, principal := range whose {
		t.Run(name, func(t *testing.T) {
			w := newRenewWorld(t)
			ctx := context.Background()
			if _, err := w.i.RenewMCPOAuth(ctx, renewal(principal, func(_ context.Context, current domain.MCPOAuthGrant) (domain.MCPOAuthGrant, error) {
				next := current
				next.AccessToken, next.ExpiresAtUnix = "by-the-other-worker", spentAt.Add(time.Hour).Unix()
				return next, nil
			})); err != nil {
				t.Fatalf("first renewal: %v", err)
			}

			got, err := w.i.RenewMCPOAuth(ctx, renewal(principal, func(context.Context, domain.MCPOAuthGrant) (domain.MCPOAuthGrant, error) {
				t.Error("the provider was asked again")
				return domain.MCPOAuthGrant{}, errors.New("asked")
			}))
			if err != nil || got.AccessToken != "by-the-other-worker" {
				t.Errorf("RenewMCPOAuth = %+v, %v; want the grant the other worker stored", got, err)
			}
		})
	}
}

// Two renewals at once ask the provider once: the second waits on the row,
// and takes what the first stored.
func TestRenewMCPOAuth_twoAtOnce_askTheProviderOnce(t *testing.T) {
	w := newRenewWorld(t)
	ctx := context.Background()
	var asked atomic.Int32
	release := make(chan struct{})
	renew := func(_ context.Context, current domain.MCPOAuthGrant) (domain.MCPOAuthGrant, error) {
		asked.Add(1)
		<-release
		next := current
		next.AccessToken, next.RefreshToken = "fresh", "ana-refresh-2"
		next.ExpiresAtUnix = spentAt.Add(time.Hour).Unix()
		return next, nil
	}
	first := make(chan error, 1)
	go func() {
		_, err := w.i.RenewMCPOAuth(ctx, renewal("usr_ana", renew))
		first <- err
	}()
	for asked.Load() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	second := make(chan domain.MCPOAuthGrant, 1)
	go func() {
		got, err := w.i.RenewMCPOAuth(ctx, renewal("usr_ana", renew))
		if err != nil {
			t.Errorf("second renewal: %v", err)
		}
		second <- got
	}()
	select {
	case <-waitForRowLock(t, w.pool):
	case <-time.After(10 * time.Second):
		t.Fatal("the second renewal did not come to wait on the grant's row")
	}
	close(release)

	if err := <-first; err != nil {
		t.Fatalf("first renewal: %v", err)
	}
	if got := <-second; got.AccessToken != "fresh" {
		t.Errorf("second renewal = %+v, want the first one's grant", got)
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("the provider was asked %d times, want once", n)
	}
}

func TestRenewMCPOAuth_aRefusedRenewal_storesNothing(t *testing.T) {
	w := newRenewWorld(t)
	was := w.stored(t, "usr_ana")
	refused := errors.New("the provider refused")
	_, err := w.i.RenewMCPOAuth(context.Background(), renewal("usr_ana",
		func(context.Context, domain.MCPOAuthGrant) (domain.MCPOAuthGrant, error) {
			return domain.MCPOAuthGrant{}, refused
		}))
	if !errors.Is(err, refused) {
		t.Errorf("RenewMCPOAuth = %v, want the provider's refusal", err)
	}
	if got := w.stored(t, "usr_ana"); !got.Equal(was) {
		t.Errorf("stored = %+v, want it untouched", got)
	}
}

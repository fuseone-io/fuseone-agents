package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
)

/*
The worker renews a spent grant through the store that holds it, one worker
at a time: the store says whether another worker renewed it meanwhile, and only
otherwise does this worker ask the provider, with the grant stored now.
*/

// renewingStore is a store that renews: taken is a grant another worker
// stored meanwhile, handed without asking; otherwise Renew is called on what
// is stored, as the real store does with the row held.
type renewingStore struct {
	recordingOAuthStore
	stored  domain.MCPOAuthGrant
	taken   *domain.MCPOAuthGrant
	unsaved error
	renewed atomic.Int32
}

func (s *renewingStore) RenewMCPOAuth(ctx context.Context, r admin.MCPOAuthRenewal) (domain.MCPOAuthGrant, error) {
	if s.taken != nil {
		return *s.taken, nil
	}
	if !r.Spent(s.stored) {
		return s.stored, nil
	}
	next, err := r.Renew(ctx, s.stored)
	if err != nil {
		return domain.MCPOAuthGrant{}, err
	}
	s.renewed.Add(1)
	if s.unsaved != nil {
		return domain.MCPOAuthGrant{}, &admin.UnsavedRenewalError{Was: s.stored, Next: next, Err: s.unsaved}
	}
	s.stored = next
	return next, nil
}

var _ OAuthRenewer = (*renewingStore)(nil)

// renewWorld is a provider answering one renewal per request, counted, and
// the server the grant is sent to, recording the bearer it saw.
func renewWorld(t *testing.T) (spentGrant domain.MCPOAuthGrant, asked *atomic.Int32, seen *atomic.Value, server *httptest.Server) {
	t.Helper()
	asked, seen = &atomic.Int32{}, &atomic.Value{}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"from-the-provider","refresh_token":"refresh-2","expires_in":300}`))
	}))
	t.Cleanup(provider.Close)
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Store(r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	spentGrant = domain.MCPOAuthGrant{
		AccessToken: "spent", RefreshToken: "refresh-1", TokenURL: provider.URL,
		ExpiresAtUnix: time.Now().Add(-time.Hour).Unix(),
	}
	return spentGrant, asked, seen, server
}

func call(t *testing.T, transport http.RoundTripper, url string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}
	_ = resp.Body.Close()
}

// Another worker renewed it: its grant is sent, and the provider is not asked
// with a refresh token that one already spent.
func TestOAuthTransport_aGrantAnotherWorkerRenewed_isSentWithoutAskingTheProvider(t *testing.T) {
	t.Parallel()
	spentGrant, asked, seen, server := renewWorld(t)
	fresh := spentGrant
	fresh.AccessToken, fresh.ExpiresAtUnix = "by-the-other-worker", time.Now().Add(time.Hour).Unix()
	store := &renewingStore{stored: spentGrant, taken: &fresh}

	call(t, newOAuthTransport("crm", "usr_ana", spentGrant, store, http.DefaultTransport), server.URL)

	if got := seen.Load(); got != "Bearer by-the-other-worker" {
		t.Errorf("Authorization = %v, want the grant the other worker stored", got)
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("the provider was asked %d times, want never", n)
	}
}

// Nobody renewed it: this worker asks the provider, through the store, once.
func TestOAuthTransport_aSpentGrant_isRenewedThroughTheStore(t *testing.T) {
	t.Parallel()
	spentGrant, asked, seen, server := renewWorld(t)
	store := &renewingStore{stored: spentGrant}
	transport := newOAuthTransport("crm", "usr_ana", spentGrant, store, http.DefaultTransport)

	call(t, transport, server.URL)
	call(t, transport, server.URL)

	if got := seen.Load(); got != "Bearer from-the-provider" {
		t.Errorf("Authorization = %v, want the renewed grant", got)
	}
	if n, r := asked.Load(), store.renewed.Load(); n != 1 || r != 1 {
		t.Errorf("provider asked %d times, store renewed %d; want once each", n, r)
	}
	if store.recordingOAuthStore.name != "" {
		t.Errorf("the old refresh wrote %s too, want the renewal alone", store.recordingOAuthStore.name)
	}
}

// The provider answered and the store did not record it: the renewed grant is
// kept and written again before it is sent, since the refresh token it
// replaced may already be spent.
func TestOAuthTransport_aRenewalNotStored_isWrittenAgainBeforeItIsSent(t *testing.T) {
	t.Parallel()
	spentGrant, _, seen, server := renewWorld(t)
	store := &renewingStore{stored: spentGrant, unsaved: errors.New("the commit failed")}

	call(t, newOAuthTransport("crm", "usr_ana", spentGrant, store, http.DefaultTransport), server.URL)

	rec := store.recordingOAuthStore
	if rec.owner != "usr_ana" || !rec.was.Equal(spentGrant) || rec.next.AccessToken != "from-the-provider" {
		t.Errorf("written again = %s %+v -> %+v, want Ana's renewal over the spent grant", rec.owner, rec.was, rec.next)
	}
	if got := seen.Load(); got != "Bearer from-the-provider" {
		t.Errorf("Authorization = %v, want the renewed grant", got)
	}
}

// A provider that refuses the renewal with invalid_grant tells the store the
// grant is over, so it is set aside rather than asked again every pass; any
// other refusal is not that.
func TestRenewal_aProviderRefusingTheGrant_isToldToTheStoreAsOver(t *testing.T) {
	t.Parallel()
	for code, over := range map[string]bool{"invalid_grant": true, "invalid_client": false} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			spentGrant, _, _, server := renewWorld(t)
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"` + code + `","error_description":"canary"}`))
			}))
			t.Cleanup(provider.Close)
			spentGrant.TokenURL = provider.URL
			store := &refusalStore{renewingStore: renewingStore{stored: spentGrant}}

			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, nil)
			if _, err := newOAuthTransport("crm", "usr_ana", spentGrant, store, http.DefaultTransport).RoundTrip(req); err == nil {
				t.Fatal("a refused renewal sent the request")
			}
			if got := errors.Is(store.renewErr, admin.ErrGrantRefused); got != over {
				t.Errorf("told the store the grant is over = %v (%v), want %v", got, store.renewErr, over)
			}
		})
	}
}

// refusalStore keeps what renewing answered, as the store hears it.
type refusalStore struct {
	renewingStore
	renewErr error
}

func (s *refusalStore) RenewMCPOAuth(ctx context.Context, r admin.MCPOAuthRenewal) (domain.MCPOAuthGrant, error) {
	_, s.renewErr = r.Renew(ctx, s.stored)
	return domain.MCPOAuthGrant{}, s.renewErr
}

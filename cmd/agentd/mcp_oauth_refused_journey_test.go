package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/testdb"
	"github.com/fuseone/agents/internal/tools"
	"github.com/fuseone/agents/internal/vault"
)

/*
From a provider refusing a person's renewal to the server waiting for a person,
through Postgres: the reconciler discovers as Ana, her spent grant is renewed
through the store, the provider answers invalid_grant, and the grant is set
aside. The next pass finds nobody to discover as, so the server waits for a
person, and the provider is not asked again with a grant that is over.
*/
func TestRefusedJourney_aRefusedPersonalGrant_leavesTheServerWaitingForAPerson(t *testing.T) {
	t.Parallel()
	pool := testdb.Isolated(t)
	ctx := context.WithoutCancel(t.Context())
	v, err := vault.New(make([]byte, 32), "test")
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	health := admin.NewHealth(pool)
	integrations := admin.NewIntegrations(pool, settings.NewStore(pool, v)).ForgettingHealth(health)
	var asked atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	}))
	t.Cleanup(provider.Close)
	_, url := newIdentityServer(t)
	installation := domain.Scope{Company: "default", Area: "platform"}
	if _, err := integrations.WriteMCPServer(ctx, admin.MCPServerWrite{
		By: "usr_admin", Scope: installation,
		Server: domain.MCPServer{Name: "crm", Transport: domain.TransportHTTP, URL: url, Enabled: true},
	}); err != nil {
		t.Fatalf("WriteMCPServer: %v", err)
	}
	spentGrant := domain.MCPOAuthGrant{
		AccessToken: "spent", RefreshToken: "over", TokenURL: provider.URL,
		ExpiresAtUnix: time.Now().Add(-time.Hour).Unix(),
	}
	if err := integrations.PutMCPPersonalCredential(ctx, "usr_ana", installation, "crm",
		domain.MCPCredentialPatch{OAuth: &spentGrant}); err != nil {
		t.Fatalf("PutMCPPersonalCredential: %v", err)
	}
	// Held as the worker reads it, at the row of the server it connected:
	// found before the refusal, so its absence after is the refusal's doing.
	if _, found, err := integrations.MCPPersonalCredential(ctx, domain.Scope{}, "crm", "usr_ana"); err != nil || !found {
		t.Fatalf("before any renewal Ana's grant found = %v, %v; want it held", found, err)
	}
	catalog := tools.NewCatalog(engine.NewMemoryContent())
	t.Cleanup(func() { _ = catalog.Close() })
	r := newReconciler(catalog, integrations, health).withCredentialPolicy(everyonePersonal{})
	servers := (&workerParts{integrations: integrations, health: health}).deps(nil, nil).Servers

	r.reconcile(ctx)
	if n := asked.Load(); n == 0 {
		t.Fatal("the provider was never asked to renew Ana's grant")
	}
	if _, found, err := integrations.MCPPersonalCredential(ctx, domain.Scope{}, "crm", "usr_ana"); err != nil || found {
		t.Fatalf("after the refusal Ana's grant found = %v, %v; want it set aside", found, err)
	}

	before := asked.Load()
	r.reconcile(ctx)
	if waiting, err := servers.AwaitingPerson(ctx, "crm"); err != nil || !waiting {
		t.Errorf("AwaitingPerson = %v, %v; want the server waiting for a person", waiting, err)
	}
	if n := asked.Load(); n != before {
		t.Errorf("the provider was asked %d more times with a grant that is over", n-before)
	}
}

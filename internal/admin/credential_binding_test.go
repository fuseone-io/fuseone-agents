package admin_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/vault"
)

/*
A credential left out of a write is kept only while the canonical binding it
was given for stays identical. Each surface names its binding; every test
changes one part of it without the credential (refused), with the credential
(accepted), and back again without it (refused), so the rule holds in both
directions.
*/

func wantBound(t *testing.T, err error, what string) {
	t.Helper()
	if !errors.Is(err, admin.ErrCredentialBound) {
		t.Fatalf("%s: err = %v, want the credential bound to what it was given for", what, err)
	}
}

func wantNoErr(t *testing.T, err error, what string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

// Model providers: the binding is the kind and the base URL.
func TestPutProvider_bindingChangedWithoutKey_refusedBothWays(t *testing.T) {
	moves := map[string]func(*domain.ModelProvider){
		"base url": func(p *domain.ModelProvider) { p.BaseURL = "https://b.example" },
		"kind":     func(p *domain.ModelProvider) { p.Kind = "anthropic" },
	}
	for name, move := range moves {
		t.Run(name, func(t *testing.T) {
			i := newIntegrations(t)
			ctx := context.Background()
			first := domain.ModelProvider{Name: "llm", Kind: "openai_compatible", BaseURL: "https://a.example", Enabled: true}
			wantNoErr(t, i.PutProvider(ctx, "usr_ana", platform, first, "sk-1"), "first write")
			moved := first
			move(&moved)
			wantBound(t, i.PutProvider(ctx, "usr_ana", platform, moved, ""), "moved without key")
			wantNoErr(t, i.PutProvider(ctx, "usr_ana", platform, moved, "sk-2"), "moved with key")
			wantBound(t, i.PutProvider(ctx, "usr_ana", platform, first, ""), "moved back without key")
			if secret, err := i.Credential(ctx, "llm"); err != nil || secret != "sk-2" {
				t.Fatalf("Credential = %q, %v; want the key given for the current binding", secret, err)
			}
		})
	}
}

// Shared MCP credentials: the binding is the transport and the address (the
// URL, or the command and arguments of a local process); a GitHub App's key is
// also bound to its App and API base.
func TestPutMCPServer_bindingChangedWithoutCredential_refusedBothWays(t *testing.T) {
	remote := domain.MCPServer{Name: "crm", Transport: domain.TransportHTTP, URL: "https://mcp.example.com/a", Enabled: true}
	local := domain.MCPServer{Name: "crm", Transport: domain.TransportStdio, Command: "crm-mcp", Args: []string{"--a"}, Enabled: true,
		AcceptsLocalExecution: true}
	token, headers := "tok-1", map[string]string{"Api-Key": "k-1"}
	sharedGrant := grant("shared-1", "shared-refresh-1", spentAt.Add(time.Hour))
	cases := map[string]struct {
		server domain.MCPServer
		given  domain.MCPCredentialPatch
		move   func(*domain.MCPServer)
	}{
		"token, url":    {remote, domain.MCPCredentialPatch{Token: &token}, func(s *domain.MCPServer) { s.URL = "https://mcp.other.example/a" }},
		"headers, url":  {remote, domain.MCPCredentialPatch{Headers: headers}, func(s *domain.MCPServer) { s.URL = "https://mcp.example.com/b" }},
		"env, command":  {local, domain.MCPCredentialPatch{Env: map[string]string{"KEY": "v"}}, func(s *domain.MCPServer) { s.Command = "other" }},
		"env, args":     {local, domain.MCPCredentialPatch{Env: map[string]string{"KEY": "v"}}, func(s *domain.MCPServer) { s.Args = []string{"--b"} }},
		"config, args":  {local, domain.MCPCredentialPatch{ConfigFile: ptr("{}")}, func(s *domain.MCPServer) { s.Args = nil }},
		"token, scheme": {remote, domain.MCPCredentialPatch{Token: &token}, func(s *domain.MCPServer) { s.URL = "http://mcp.example.com/a" }},
		"oauth, url":    {remote, domain.MCPCredentialPatch{OAuth: &sharedGrant}, func(s *domain.MCPServer) { s.URL = "https://mcp.other.example/a" }},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			i := newIntegrations(t)
			ctx := context.Background()
			wantNoErr(t, i.PutMCPServer(ctx, "usr_ana", platform, tc.server, tc.given), "first write")
			moved := tc.server
			tc.move(&moved)
			wantBound(t, i.PutMCPServer(ctx, "usr_ana", platform, moved, domain.MCPCredentialPatch{}), "moved without it")
			wantNoErr(t, i.PutMCPServer(ctx, "usr_ana", platform, moved, tc.given), "moved with it")
			wantBound(t, i.PutMCPServer(ctx, "usr_ana", platform, tc.server, domain.MCPCredentialPatch{}), "moved back without it")
		})
	}
}

func TestPutMCPServer_gitHubAppBindingChangedWithoutKey_refusedBothWays(t *testing.T) {
	key := appKey(t)
	moves := map[string]func(*domain.MCPGitHubApp){
		"api base": func(a *domain.MCPGitHubApp) { a.APIBaseURL = "https://ghe.other.example/api/v3" },
		"app id":   func(a *domain.MCPGitHubApp) { a.AppID = 7770800 },
	}
	for name, move := range moves {
		t.Run(name, func(t *testing.T) {
			i := newIntegrations(t)
			ctx := context.Background()
			first := domain.MCPGitHubApp{AppID: 5550600, InstallationID: 91, PrivateKey: key,
				APIBaseURL: "https://ghe.example.com/api/v3"}
			wantNoErr(t, i.PutMCPServer(ctx, "usr_ana", platform, githubServer(),
				domain.MCPCredentialPatch{GitHubApp: &first}), "first write")
			moved := first
			moved.PrivateKey = ""
			move(&moved)
			wantBound(t, i.PutMCPServer(ctx, "usr_ana", platform, githubServer(),
				domain.MCPCredentialPatch{GitHubApp: &moved}), "moved without key")
			moved.PrivateKey = key
			wantNoErr(t, i.PutMCPServer(ctx, "usr_ana", platform, githubServer(),
				domain.MCPCredentialPatch{GitHubApp: &moved}), "moved with key")
			back := first
			back.PrivateKey = ""
			wantBound(t, i.PutMCPServer(ctx, "usr_ana", platform, githubServer(),
				domain.MCPCredentialPatch{GitHubApp: &back}), "moved back without key")
		})
	}
}

// A GitHub App key is sent, as the token it mints, to the server too: moving
// the server's URL without the key is refused like any other address change.
func TestPutMCPServer_gitHubAppServerMovedWithoutKey_refusedBothWays(t *testing.T) {
	i := newIntegrations(t)
	ctx := context.Background()
	key := appKey(t)
	app := domain.MCPGitHubApp{AppID: 5550600, InstallationID: 91, PrivateKey: key}
	keyless := app
	keyless.PrivateKey = ""
	first := githubServer()
	moved := first
	moved.URL = "https://mcp.other.example.com/mcp/"
	wantNoErr(t, i.PutMCPServer(ctx, "usr_ana", platform, first, domain.MCPCredentialPatch{GitHubApp: &app}), "first write")
	wantBound(t, i.PutMCPServer(ctx, "usr_ana", platform, moved, domain.MCPCredentialPatch{GitHubApp: &keyless}), "moved, App resent without key")
	wantBound(t, i.PutMCPServer(ctx, "usr_ana", platform, moved, domain.MCPCredentialPatch{}), "moved, App left out")
	wantNoErr(t, i.PutMCPServer(ctx, "usr_ana", platform, moved, domain.MCPCredentialPatch{GitHubApp: &app}), "moved with key")
	wantBound(t, i.PutMCPServer(ctx, "usr_ana", platform, first, domain.MCPCredentialPatch{}), "moved back without key")
}

// The address that binds a credential depends on the transport: the URL for a
// remote server, the command and arguments for a local one. A field the
// transport does not use is not part of it.
func TestPutMCPServer_fieldTheTransportDoesNotUse_keepsTheCredential(t *testing.T) {
	token := "tok-1"
	cases := map[string]struct {
		server domain.MCPServer
		given  domain.MCPCredentialPatch
		edit   func(*domain.MCPServer)
	}{
		"remote, command": {
			domain.MCPServer{Name: "crm", Transport: domain.TransportHTTP, URL: "https://mcp.example.com/a", Enabled: true},
			domain.MCPCredentialPatch{Token: &token}, func(s *domain.MCPServer) { s.Command = "unused" },
		},
		"local, url": {
			domain.MCPServer{Name: "crm", Transport: domain.TransportStdio, Command: "crm-mcp", Enabled: true, AcceptsLocalExecution: true},
			domain.MCPCredentialPatch{Env: map[string]string{"KEY": "v"}}, func(s *domain.MCPServer) { s.URL = "https://unused.example.com" },
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			i := newIntegrations(t)
			ctx := context.Background()
			wantNoErr(t, i.PutMCPServer(ctx, "usr_ana", platform, tc.server, tc.given), "first write")
			edited := tc.server
			tc.edit(&edited)
			wantNoErr(t, i.PutMCPServer(ctx, "usr_ana", platform, edited, domain.MCPCredentialPatch{}), "edit without the credential")
		})
	}
}

// An edit that leaves the binding alone keeps the credential.
func TestPutMCPServer_bindingKeptWithoutCredential_keepsIt(t *testing.T) {
	i := newIntegrations(t)
	ctx := context.Background()
	token := "tok-1"
	server := domain.MCPServer{Name: "crm", Transport: domain.TransportHTTP, URL: "https://mcp.example.com/a", Enabled: true}
	wantNoErr(t, i.PutMCPServer(ctx, "usr_ana", platform, server, domain.MCPCredentialPatch{Token: &token}), "first write")
	server.Enabled = false
	wantNoErr(t, i.PutMCPServer(ctx, "usr_ana", platform, server, domain.MCPCredentialPatch{}), "edit")
	if creds, err := i.MCPCredentials(ctx, "crm"); err != nil || creds.Token != token {
		t.Fatalf("MCPCredentials = %+v, %v; want the token kept", creds, err)
	}
}

// Personal credentials were given by each person for the server as it was:
// a change of its transport or URL takes them all away, in both directions.
func TestPutMCPServer_bindingChanged_personalCredentialsGo(t *testing.T) {
	w := newRenewWorld(t)
	ctx := context.Background()
	shared := grant("shared-new", "shared-refresh-2", spentAt)
	first := domain.MCPServer{Name: "crm", Transport: domain.TransportHTTP, URL: "https://mcp.example.com/crm", Enabled: true}
	moved := first
	moved.URL = "https://mcp.other.example/crm"
	wantNoErr(t, w.i.PutMCPServer(ctx, "usr_curator", platform, moved, domain.MCPCredentialPatch{OAuth: &shared}), "move")
	if _, found, err := w.i.MCPPersonalCredential(ctx, domain.Scope{}, "crm", "usr_ana"); err != nil || found {
		t.Fatalf("after the move: found %v, %v; want the personal credential gone", found, err)
	}
	personal := grant("ana-2", "ana-refresh-2", spentAt)
	wantNoErr(t, w.i.PutMCPPersonalCredential(ctx, "usr_ana", platform, "crm",
		domain.MCPCredentialPatch{OAuth: &personal}), "reconnect")
	wantNoErr(t, w.i.PutMCPServer(ctx, "usr_curator", platform, first, domain.MCPCredentialPatch{OAuth: &shared}), "move back")
	if _, found, err := w.i.MCPPersonalCredential(ctx, domain.Scope{}, "crm", "usr_ana"); err != nil || found {
		t.Fatalf("after the move back: found %v, %v; want the personal credential gone", found, err)
	}
}

func TestPutMCPServer_bindingKept_personalCredentialsStay(t *testing.T) {
	w := newRenewWorld(t)
	ctx := context.Background()
	server := domain.MCPServer{Name: "crm", Transport: domain.TransportHTTP, URL: "https://mcp.example.com/crm", Enabled: false}
	wantNoErr(t, w.i.PutMCPServer(ctx, "usr_curator", platform, server, domain.MCPCredentialPatch{}), "edit")
	if _, found, err := w.i.MCPPersonalCredential(ctx, domain.Scope{}, "crm", "usr_ana"); err != nil || !found {
		t.Fatalf("found %v, %v; want the personal credential kept", found, err)
	}
}

// The sign-in's client secret: the binding is the client id, the token
// endpoint and how the secret is presented there, and the server URL when the
// token endpoint is discovered from it.
func TestWriteMCPServer_signInBindingChangedWithoutSecret_refusedBothWays(t *testing.T) {
	explicit := domain.MCPOAuthLoginPatch{ClientID: "agents", ClientSecret: ptr("s-1"),
		AuthorizeURL: "https://idp.example.com/authorize", TokenURL: "https://idp.example.com/token"}
	discovered := domain.MCPOAuthLoginPatch{ClientID: "agents", ClientSecret: ptr("s-1")}
	cases := map[string]struct {
		login      domain.MCPOAuthLoginPatch
		move       func(*domain.MCPOAuthLoginPatch)
		moveServer func(*domain.MCPServer)
	}{
		"client id":    {explicit, func(l *domain.MCPOAuthLoginPatch) { l.ClientID = "other" }, nil},
		"token url":    {explicit, func(l *domain.MCPOAuthLoginPatch) { l.TokenURL = "https://idp.example.com/token2" }, nil},
		"auth method":  {explicit, func(l *domain.MCPOAuthLoginPatch) { l.TokenAuthMethod = domain.TokenAuthClientSecretPost }, nil},
		"discovery at": {discovered, nil, func(s *domain.MCPServer) { s.URL = "https://mcp.example.com/other" }},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			w := withSigninWorld(t)
			write := func(server domain.MCPServer, login domain.MCPOAuthLoginPatch) error {
				_, err := w.integrations.WriteMCPServer(context.Background(), admin.MCPServerWrite{
					By: "usr_ana", Scope: platform, Server: server, Login: &login,
				})
				return err
			}
			server := signinServer()
			wantNoErr(t, write(server, tc.login), "first write")
			moved, movedServer := tc.login, server
			moved.ClientSecret = nil
			if tc.move != nil {
				tc.move(&moved)
			}
			if tc.moveServer != nil {
				tc.moveServer(&movedServer)
			}
			wantBound(t, write(movedServer, moved), "moved without secret")
			withSecret := moved
			withSecret.ClientSecret = ptr("s-2")
			wantNoErr(t, write(movedServer, withSecret), "moved with secret")
			back := tc.login
			back.ClientSecret = nil
			wantBound(t, write(server, back), "moved back without secret")
			if secret, err := loginSecretAt(w, settings.ScopeInstallation, domain.Scope{}); err != nil || secret != "s-2" {
				t.Fatalf("secret = %q, %v; want the one given for the current binding", secret, err)
			}
		})
	}
}

// Identity providers: the binding is the issuer and the client id, judged in
// the write's own transaction.
func TestPutIdentityProvider_bindingChangedWithoutSecret_refusedBothWays(t *testing.T) {
	moves := map[string]func(*domain.IdentityProvider){
		"issuer":    func(p *domain.IdentityProvider) { p.Issuer = "https://idp.other.example" },
		"client id": func(p *domain.IdentityProvider) { p.ClientID = "other" },
	}
	for name, move := range moves {
		t.Run(name, func(t *testing.T) {
			id, _ := newIdentity(t)
			ctx := context.Background()
			first := domain.IdentityProvider{ID: "corp", Issuer: "https://idp.example", ClientID: "agents", Enabled: true}
			wantNoErr(t, id.PutIdentityProvider(ctx, "usr_ana", platform, first, "s-1"), "first write")
			moved := first
			move(&moved)
			wantBound(t, id.PutIdentityProvider(ctx, "usr_ana", platform, moved, ""), "moved without secret")
			wantNoErr(t, id.PutIdentityProvider(ctx, "usr_ana", platform, moved, "s-2"), "moved with secret")
			wantBound(t, id.PutIdentityProvider(ctx, "usr_ana", platform, first, ""), "moved back without secret")
		})
	}
}

// A new secret replaces the stored one without opening it: after the vault's
// key is lost or rotated incompatibly, the stored secret cannot be read, and
// sending a fresh one is how the provider is recovered.
func TestPutIdentityProvider_newSecretUnderAnotherVault_replacesWithoutOpeningTheOld(t *testing.T) {
	before, pool := newIdentity(t)
	ctx := context.Background()
	provider := domain.IdentityProvider{ID: "corp", Issuer: "https://idp.example", ClientID: "agents", Enabled: true}
	wantNoErr(t, before.PutIdentityProvider(ctx, "usr_ana", platform, provider, "s-under-a"), "write under vault A")

	other, err := vault.New(bytes.Repeat([]byte{7}, 32), "test")
	if err != nil {
		t.Fatalf("vault B: %v", err)
	}
	after := admin.NewIdentity(pool, settings.NewStore(pool, other))
	wantNoErr(t, after.PutIdentityProvider(ctx, "usr_ana", platform, provider, "s-under-b"), "replace under vault B")
	if secret, err := after.IdentitySecret(ctx, "corp"); err != nil || secret != "s-under-b" {
		t.Fatalf("IdentitySecret under vault B = %q, %v; want the new secret", secret, err)
	}
	// Without a new secret the stored one has to be opened to judge its
	// binding, so under the other vault the write cannot pretend it holds.
	if err := before.PutIdentityProvider(ctx, "usr_ana", platform, provider, ""); err == nil {
		t.Fatal("a write without a secret kept one its vault cannot open")
	}
}

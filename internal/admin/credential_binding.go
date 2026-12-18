package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

// ErrCredentialBound refuses a write that leaves a stored credential out while
// changing the destination or the identity that credential was given for.
var ErrCredentialBound = errors.New(
	"admin: a credential left out is kept only while what it was given for stays the same; send it again")

/*
A credential left out of a write is kept only while its canonical binding stays
identical: the fields that decide where the credential is sent, how it is
presented there, and whom it identifies. Each surface names its own:

  - connector instances: connectortools.SecretEndpoint;
  - model providers: the kind and the base URL;
  - shared MCP credentials: the transport and the address (the URL, or the
    command and arguments of a local process), and for a GitHub App also the
    App and its API base;
  - personal MCP credentials: the server's transport and URL; a change takes
    them away, since the person who gave them did not make it;
  - an MCP sign-in's client secret: the client id, the token endpoint and the
    authentication method, and the server URL when the token endpoint is
    discovered from it;
  - identity providers: the issuer and the client id.

Bindings are compared exactly. One compared too strictly only asks for the
credential again.
*/
func binding(parts ...string) string { return strings.Join(parts, "\x00") }

func boundTo(before, after string) error {
	if before != after {
		return ErrCredentialBound
	}
	return nil
}

// keepsStored is a write that sends no credential where one is stored.
func keepsStored(stored settings.Setting, sent bool) bool {
	return !sent && stored.Kind != "" && stored.HasSecret
}

func providerBinding(kind, baseURL string) string { return binding(kind, baseURL) }

func providerKeyStays(stored settings.Setting, after domain.ModelProvider, sent bool) error {
	if !keepsStored(stored, sent) {
		return nil
	}
	var was storedProvider
	if err := json.Unmarshal(stored.Value, &was); err != nil {
		return fmt.Errorf("admin: read the stored provider %s: %w", stored.Name, err)
	}
	return boundTo(providerBinding(was.Kind, was.BaseURL), providerBinding(after.Kind, after.BaseURL))
}

func identityBinding(issuer, clientID string) string { return binding(issuer, clientID) }

func identitySecretStays(stored settings.Setting, after domain.IdentityProvider, sent bool) error {
	if !keepsStored(stored, sent) {
		return nil
	}
	var was storedProviderConfig
	if err := json.Unmarshal(stored.Value, &was); err != nil {
		return fmt.Errorf("admin: read the stored identity provider %s: %w", stored.Name, err)
	}
	return boundTo(identityBinding(was.Issuer, was.ClientID), identityBinding(after.Issuer, after.ClientID))
}

// mcpAddress is where a server's credentials go: its transport and URL, or the
// program a local server runs.
type mcpAddress struct {
	transport, url, command string
	args                    []string
}

func storedAddress(was storedServer) mcpAddress {
	return mcpAddress{
		transport: domain.MCPServer{Transport: was.Transport}.TransportOf(),
		url:       was.URL, command: was.Command, args: was.Args,
	}
}

func serverAddress(s domain.MCPServer) mcpAddress {
	return mcpAddress{transport: s.TransportOf(), url: s.URL, command: s.Command, args: s.Args}
}

// remote is where a remote server's credentials go, and the only address a
// person's own credential is ever sent to.
func (a mcpAddress) remote() string { return binding(a.transport, a.url) }

// full is the address of whichever transport the server uses: the URL of a
// remote one, the command and arguments of a local one. A field the transport
// does not use is not part of it.
func (a mcpAddress) full() string {
	if a.transport != domain.TransportStdio {
		return a.remote()
	}
	args, _ := json.Marshal(a.args) // a []string always encodes
	return binding(a.transport, a.command, string(args))
}

func gitHubAppBinding(app *domain.MCPGitHubApp) string {
	if app == nil {
		return ""
	}
	return binding(fmt.Sprint(app.AppID), app.APIBaseURL)
}

/*
mcpCredentialStays judges the credential a server write will store against the
one it held. Any part the write left out and the merge kept must still be
bound to the same address, and a kept GitHub App key to the same App.
*/
func mcpCredentialStays(
	was, now mcpAddress, held domain.MCPCredentials, given domain.MCPCredentialPatch, merged domain.MCPCredentials,
) error {
	if !keptAny(given, merged) {
		return nil
	}
	if err := boundTo(was.full(), now.full()); err != nil {
		return err
	}
	if keptAppKey(given, merged) {
		return boundTo(gitHubAppBinding(held.GitHubApp), gitHubAppBinding(merged.GitHubApp))
	}
	return nil
}

func keptAny(given domain.MCPCredentialPatch, merged domain.MCPCredentials) bool {
	return (given.Token == nil && merged.Token != "") ||
		(given.Headers == nil && len(merged.Headers) > 0) ||
		(given.OAuth == nil && merged.OAuth != nil && !merged.OAuth.Empty()) ||
		(given.Env == nil && len(merged.Env) > 0) ||
		(given.ConfigFile == nil && merged.ConfigFile != "") ||
		keptAppKey(given, merged)
}

func keptAppKey(given domain.MCPCredentialPatch, merged domain.MCPCredentials) bool {
	if merged.GitHubApp == nil || merged.GitHubApp.PrivateKey == "" {
		return false
	}
	return given.GitHubApp == nil || given.GitHubApp.PrivateKey == ""
}

/*
loginSecretStays judges a sign-in's kept client secret. The secret goes to the
token endpoint, or to the one discovered from the server's URL when none is
named, presented in the configured way, as the configured client.
*/
func loginSecretStays(was *storedOAuthLogin, wasURL string, now *storedOAuthLogin, nowURL string, change domain.LoginSecretChange) error {
	if change.Set != nil || change.Remove || was == nil || now == nil || !was.HasClientSecret || !now.HasClientSecret {
		return nil
	}
	return boundTo(loginBinding(was, wasURL), loginBinding(now, nowURL))
}

func loginBinding(l *storedOAuthLogin, serverURL string) string {
	authority := l.TokenURL
	if authority == "" {
		authority = "discovered:" + serverURL
	}
	return binding(l.ClientID, authority, l.TokenAuthMethod)
}

package mcpauth_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/mcpauth"
)

/*
What a sign-in asks for. A server that names the scopes its tools need, in its
protected resource metadata, is asked for those when the administrator named
none: left out, the provider issues a token with its defaults, which such a
server refuses, and nothing says why. What the administrator named wins.
*/

func TestScopes_noneConfigured_areTheOnesTheServerAdvertises(t *testing.T) {
	t.Parallel()
	srv, server := discoveryWorld(t)
	got := mcpauth.Scopes(t0(), srv.Client(), server, domain.MCPOAuthLogin{ClientID: "agents"})
	if want := []string{"openid", "mcp:tools"}; !slices.Equal(got, want) {
		t.Errorf("Scopes = %v, want the server's %v", got, want)
	}
}

// Both endpoints configured fetch nothing for the endpoints, and the scopes
// are still the server's: that was the configuration that sent none.
func TestScopes_bothEndpointsConfiguredAndNoScopes_areStillTheServers(t *testing.T) {
	t.Parallel()
	srv, server := discoveryWorld(t)
	got := mcpauth.Scopes(t0(), srv.Client(), server, domain.MCPOAuthLogin{
		ClientID: "agents", AuthorizeURL: "https://idp.example.com/auth", TokenURL: "https://idp.example.com/token",
	})
	if want := []string{"openid", "mcp:tools"}; !slices.Equal(got, want) {
		t.Errorf("Scopes = %v, want the server's %v", got, want)
	}
}

func TestScopes_configured_winAndFetchNothing(t *testing.T) {
	t.Parallel()
	fetched := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { fetched = true }))
	t.Cleanup(srv.Close)
	got := mcpauth.Scopes(t0(), srv.Client(), srv.URL+"/mcp", domain.MCPOAuthLogin{ClientID: "agents", Scopes: []string{"read"}})
	if !slices.Equal(got, []string{"read"}) || fetched {
		t.Errorf("Scopes = %v, fetched %v; want the configured ones and no request", got, fetched)
	}
}

// A server that advertises nothing is asked for nothing, as before: a sign-in
// is not refused for a document the server never had to publish.
func TestScopes_nothingAdvertised_isNone(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	if got := mcpauth.Scopes(t0(), srv.Client(), srv.URL+"/mcp", domain.MCPOAuthLogin{ClientID: "agents"}); len(got) != 0 {
		t.Errorf("Scopes = %v, want none", got)
	}
}

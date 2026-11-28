package mcpauth

import (
	"context"
	"net/http"
	"net/url"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/fuseone/agents/internal/domain"
)

/*
Scopes is what a sign-in asks for: the scopes the administrator configured,
else the ones the server advertises in its protected resource metadata, as
the MCP authorization specification has a client do when nothing else names
them. Left out, the provider issues a token with its own defaults, which a
server needing its own scope refuses with nothing to say why.

It is found even when both endpoints are configured, since that is the
configuration that names no scope. Nothing advertised, or nothing readable,
asks for nothing, as before: a sign-in is not refused for a document the
server never had to publish.
*/
func Scopes(ctx context.Context, hc *http.Client, serverURL string, login domain.MCPOAuthLogin) []string {
	if len(login.Scopes) > 0 {
		return login.Scopes
	}
	u, err := url.Parse(serverURL)
	if err != nil || u.Host == "" {
		return nil
	}
	prm := protectedResource(ctx, hc, u, login.Resource, func(m *oauthex.ProtectedResourceMetadata) bool {
		return len(m.ScopesSupported) > 0
	})
	if prm == nil {
		return nil
	}
	return slices.Clone(prm.ScopesSupported)
}

package main

import (
	"context"
	"errors"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
)

// OAuthRenewer renews a stored grant one worker at a time: it says whether
// another worker renewed it meanwhile, and asks the provider only otherwise.
type OAuthRenewer interface {
	RenewMCPOAuth(ctx context.Context, r admin.MCPOAuthRenewal) (domain.MCPOAuthGrant, error)
}

var _ OAuthRenewer = (*admin.Integrations)(nil)

// grantSpent is a grant that has to be renewed before it is sent.
func grantSpent(g domain.MCPOAuthGrant) bool {
	return g.AccessToken == "" || oauthExpired(g)
}

/*
renewHeld renews the spent grant through the store, with the store's row held,
so two workers never spend the same refresh token. What comes back is the
grant to send: another worker's renewal, or this one's. A renewal the provider
answered and the store did not record is kept and written again before it is
sent, as a refresh always was.

Called with t.mu held.
*/
func (t *oauthTransport) renewHeld(ctx context.Context, renewer OAuthRenewer) (string, string, error) {
	next, err := renewer.RenewMCPOAuth(ctx, admin.MCPOAuthRenewal{
		Server: t.server, Scope: t.scope, Principal: t.owner,
		Spent: grantSpent,
		Renew: func(ctx context.Context, current domain.MCPOAuthGrant) (domain.MCPOAuthGrant, error) {
			if !current.CanRefresh() {
				return domain.MCPOAuthGrant{}, errNoRefreshToken
			}
			t.grant = current
			return t.refreshed(ctx)
		},
	})
	var unsaved *admin.UnsavedRenewalError
	if errors.As(err, &unsaved) {
		t.grant, t.dirty, t.dirtyFrom = unsaved.Next, true, unsaved.Was
		if err := t.persist(ctx); err != nil {
			return "", "", err
		}
		return t.grant.AccessToken, t.grant.AuthorizationScheme(), nil
	}
	if err != nil {
		return "", "", err
	}
	t.grant = next
	return next.AccessToken, next.AuthorizationScheme(), nil
}

var errNoRefreshToken = errors.New("oauth access token expired and no refresh token is configured")

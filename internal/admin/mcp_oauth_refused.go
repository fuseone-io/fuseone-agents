package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

// ErrGrantRefused is a provider refusing to renew a grant (invalid_grant):
// the refresh token is expired, revoked or spent, and no retry brings it
// back, only signing in again.
var ErrGrantRefused = errors.New("admin: the provider refused to renew the grant")

/*
markPersonalRefused marks a person's grant the provider refused to renew, so
nobody uses it until they sign in again, and records that the worker found it
so, by ids alone.

Only the grant that was refused is marked: one the person reconnected, or
another worker renewed, since the refusal is left as it is.
*/
func (i *Integrations) markPersonalRefused(ctx context.Context, r MCPOAuthRenewal, refused domain.MCPOAuthGrant) error {
	name, principal := r.Server, r.Principal
	return writeFolded(ctx, i.pool, i.settings, folded{
		by:     domain.SystemWorker,
		scope:  domain.Scope{Company: domain.Installation},
		action: "mcp_personal_oauth.refused",
		target: name,
		set: settings.Setting{
			ScopeKind: settings.ScopeInstallation,
			Kind:      settings.KindMCPUserCredential, Name: mcpUserCredentialName(name, principal),
			UpdatedBy: string(domain.SystemWorker),
		},
		fold: func(stored settings.Setting) (settings.Setting, any, error) {
			if stored.Kind == "" {
				return settings.Setting{}, nil, ErrOAuthGrantChanged
			}
			held, err := storedPersonalCredential(stored, name, principal)
			if err != nil {
				return settings.Setting{}, nil, err
			}
			creds := domain.ReadMCPCredentials(stored.Secret).ForTransport(domain.TransportHTTP)
			if !sameServerRow(held.serverRuntime(), r.Scope) || creds.OAuth == nil || !creds.OAuth.Equal(refused) {
				return settings.Setting{}, nil, ErrOAuthGrantChanged
			}
			held.Refused = true
			value, err := json.Marshal(held)
			if err != nil {
				return settings.Setting{}, nil, fmt.Errorf("admin: encode personal MCP credential: %w", err)
			}
			return settings.Setting{
				ScopeKind: settings.ScopeInstallation,
				Kind:      settings.KindMCPUserCredential, Name: stored.Name,
				Value: value, Secret: stored.Secret,
				Enabled: stored.Enabled, UpdatedBy: string(domain.SystemWorker),
			}, map[string]any{"server": name, "principal": string(principal)}, nil
		},
	})
}

// stillRefused is a write that leaves in place the grant the provider
// refused, as an empty one does: it stays set aside. A grant other than that
// one, signed in again, pasted or a switch to another shape, clears it.
func stillRefused(held storedMCPUserCredential, kept, merged domain.MCPCredentials) bool {
	return held.Refused && kept.OAuth != nil && merged.OAuth != nil && merged.OAuth.Equal(*kept.OAuth)
}

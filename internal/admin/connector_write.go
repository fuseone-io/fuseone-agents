package admin

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/vault"
)

// ConnectorWrite is an instance being configured, and the precondition it answers.
type ConnectorWrite struct {
	By         domain.UserID
	ScopeKind  settings.ScopeKind
	Scope      domain.Scope
	Instance   connectortools.Instance
	Token      *string
	ClearToken bool
	Expect     domain.IfMatch
	// SharedWith replaces the areas the instance is shared with; nil keeps
	// the stored list, and an empty one removes every area (NT-020).
	SharedWith *[]domain.AreaID
	// Strand removes an area even where published agents name its tools.
	Strand bool
	// KeepCloudflareLists keeps a Cloudflare instance's stored extra lists
	// when the write did not name any; false replaces them with what
	// Instance carries, none included.
	KeepCloudflareLists bool
	// KeepCloudflareMaxEntries keeps the stored list size the same way.
	KeepCloudflareMaxEntries bool
}

// connectorRevised names an instance by its declaration and its token. Workers read these
// whole on a timer and compare nothing, so no write has an effect but the one it states;
// and the write does not need the stored token, so a lost one can be replaced.
func (c *ConnectorInstances) connectorRevised(expect domain.IfMatch) *revised {
	return &revised{
		expect:             expect,
		of:                 func(set settings.Setting) domain.Revision { return c.settings.Revision(set, []byte(set.Secret), nil) },
		ofUnreadable:       func(set settings.Setting) domain.Revision { return c.settings.RevisionUnreadable(set, nil) },
		replacesUnreadable: true,
	}
}

// ErrConnectorInstanceUnknown means no instance is stored under that name in that scope.
var ErrConnectorInstanceUnknown = errors.New("admin: no such connector instance")

/*
ConnectorInstanceNamed reads one stored instance and its revision, both from one row.

Read apart, a write landing between the two answers the old configuration under the new
one's revision, and a client sending the old one back with it is accepted and erases the
write it never saw. A token that will not open still has a revision: reading a declaration
has never needed the token.
*/
func (c *ConnectorInstances) ConnectorInstanceNamed(
	ctx context.Context, scopeKind settings.ScopeKind, scope domain.Scope, name string,
) (connectortools.ConfiguredInstance, domain.Revision, error) {
	storedScope, _, err := connectorScopes(scopeKind, scope)
	if err != nil {
		return connectortools.ConfiguredInstance{}, "", err
	}
	named := c.connectorRevised(domain.IfMatch{})
	kind, revisionOf := settings.KindConnectorInstance, named.of
	row, err := c.settings.Reveal(ctx, scopeKind, storedScope, kind, name)
	if errors.Is(err, vault.ErrCiphertext) || errors.Is(err, settings.ErrNoVault) {
		row, err = c.settings.Get(ctx, scopeKind, storedScope, kind, name)
		revisionOf = named.ofUnreadable
	}
	if errors.Is(err, settings.ErrNotFound) {
		return connectortools.ConfiguredInstance{}, "", fmt.Errorf("%w: %s", ErrConnectorInstanceUnknown, name)
	}
	if err != nil {
		return connectortools.ConfiguredInstance{}, "", err
	}
	configured, err := connectortools.ConfiguredFrom(row)
	if err != nil {
		return connectortools.ConfiguredInstance{}, "", err
	}
	return configured, revisionOf(row), nil
}

// WriteConnectorInstance stores an instance and answers its resulting revision.
func (c *ConnectorInstances) WriteConnectorInstance(ctx context.Context, w ConnectorWrite) (domain.Revision, error) {
	by, scopeKind, scope, instance, token, clearToken := w.By, w.ScopeKind, w.Scope, w.Instance, w.Token, w.ClearToken
	storedScope, runtimeScope, err := connectorScopes(scopeKind, scope)
	if err != nil {
		return "", err
	}
	instance.Scope = runtimeScope
	needsToken := connectortools.RequiresToken(instance.Connector)
	if !needsToken && token != nil && strings.TrimSpace(*token) != "" {
		return "", fmt.Errorf("admin: connector %s must not carry a token; its authority comes from its binding",
			instance.Connector)
	}
	if needsToken && instance.Enabled && token != nil && strings.TrimSpace(*token) == "" {
		return "", ErrConnectorNeedsToken
	}
	if err := connectortools.ValidateInstanceConfig(instance); err != nil {
		return "", err
	}
	if w.SharedWith != nil {
		requested := instance
		requested.SharedWith = *w.SharedWith
		if err := connectortools.ValidateSharedWith(requested); err != nil {
			return "", err
		}
	}
	// A binding names another instance, so it can only be judged against the
	// set. Reads settings, not Vault: saving a configuration must not reach the
	// system it configures, or an operator cannot write down an intention
	// before the thing it points at is reachable.
	if err := c.validateAgainstConfigured(ctx, instance, scopeKind, storedScope); err != nil {
		return "", err
	}
	value, err := connectortools.SettingValue(instance)
	if err != nil {
		return "", err
	}
	secret := ""
	if token != nil {
		secret = *token
	}
	base := settings.Setting{
		ScopeKind: scopeKind, Scope: storedScope,
		Kind: settings.KindConnectorInstance, Name: instance.Name,
		Value: value, Secret: secret,
		Enabled: instance.Enabled, UpdatedBy: string(by),
	}
	var change sharedChange
	var keycloak *keycloakAudit
	return writeRevised(ctx, c.pool, c.settings, folded{
		by: by, scope: runtimeScope, action: "connector_instance.configured", target: instance.Name,
		set: base, revised: c.connectorRevised(w.Expect),
		guard: func(ctx context.Context, tx settings.DB) error {
			if w.SharedWith == nil {
				return nil
			}
			return registeredAreas(ctx, tx, runtimeScope.Company, *w.SharedWith)
		},
		fold: func(stored settings.Setting) (settings.Setting, any, error) {
			// A bound connector never has a secret of its own. Clearing here also
			// removes one left by an older writer when the instance is next edited.
			clear := (!needsToken && stored.HasSecret) || (clearToken && secret == "")
			willHaveSecret := secret != "" || (!clear && stored.HasSecret)
			if needsToken && instance.Enabled && !willHaveSecret {
				return settings.Setting{}, nil, ErrConnectorNeedsToken
			}
			if err := tokenStays(stored, instance, secret != "", clear); err != nil {
				return settings.Setting{}, nil, err
			}
			set := base
			set.ClearSecret = clear
			after, shared, err := sharedAfter(stored, instance, w.SharedWith)
			if err != nil {
				return settings.Setting{}, nil, err
			}
			if after, err = keptCloudflare(stored, after, cloudflareKeep{
				lists: w.KeepCloudflareLists, maxEntries: w.KeepCloudflareMaxEntries,
			}); err != nil {
				return settings.Setting{}, nil, err
			}
			// The list kept is judged as the list sent: a connector changed into
			// a Vault must not carry one out of sight (NT-020).
			if err := connectortools.ValidateSharedWith(after); err != nil {
				return settings.Setting{}, nil, err
			}
			change = shared
			if set.Value, err = connectortools.SettingValue(after); err != nil {
				return settings.Setting{}, nil, err
			}
			// The configuration as stored, kept lists included: the trail says
			// what the instance became, not what the request happened to name.
			detail := connectorInstanceDetail(after, token != nil, clear)
			change.record(detail)
			if keycloak, err = newKeycloakAudit(stored, after, detail); err != nil {
				return settings.Setting{}, nil, err
			}
			return set, detail, nil
		},
		then: func(ctx context.Context, tx settings.DB) error {
			at := instanceAt{name: instance.Name, company: runtimeScope.Company}
			if err := refuseRemoval(ctx, tx, at, change, w.Strand); err != nil {
				return err
			}
			return keycloak.countMandates(ctx, tx)
		},
	})
}

func (c *ConnectorInstances) DeleteConnectorInstance(
	ctx context.Context, by domain.UserID, _ domain.Scope,
	scopeKind settings.ScopeKind, scope domain.Scope, name string,
) error {
	return c.RemoveConnectorInstance(ctx, ConnectorRemoval{By: by, ScopeKind: scopeKind, Scope: scope, Name: name})
}

// ConnectorRemoval is an instance going, and the precondition it answers.
type ConnectorRemoval struct {
	By        domain.UserID
	ScopeKind settings.ScopeKind
	Scope     domain.Scope
	Name      string
	Expect    domain.IfMatch
}

// RemoveConnectorInstance deletes an instance, if it is still at a revision the caller named.
func (c *ConnectorInstances) RemoveConnectorInstance(ctx context.Context, r ConnectorRemoval) error {
	by, scopeKind, scope, name := r.By, r.ScopeKind, r.Scope, r.Name
	if !connectortools.ValidInstanceName(name) {
		return fmt.Errorf("admin: invalid connector instance name %q", name)
	}
	storedScope, runtimeScope, err := connectorScopes(scopeKind, scope)
	if err != nil {
		return err
	}
	return removeRevised(ctx, c.pool, c.settings, removal{
		by: by, at: scopeKind, stored: storedScope, recorded: runtimeScope,
		kind: settings.KindConnectorInstance, name: name, action: "connector_instance.removed",
		revised: c.connectorRevised(r.Expect),
	})
}

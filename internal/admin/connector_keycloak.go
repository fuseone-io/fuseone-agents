package admin

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

// keycloakDetail is the audit's view: the endpoint and the reach, so the
// trail shows which names a change brought into reach (NT-021, amendment 1).
func keycloakDetail(cfg connectortools.KeycloakConfig) map[string]any {
	return map[string]any{
		"baseUrl": cfg.BaseURL, "realm": cfg.Realm, "clientId": cfg.ClientID,
		"clientPrefixes": names(cfg.ClientPrefixes), "excludedClientIds": names(cfg.ExcludedClientIDs),
	}
}

// names is never null in the trail: an empty reach reads as [].
func names(in []string) []string {
	return append([]string{}, in...)
}

// keycloakWriteTools are the operations a standing mandate can release
// without a click (NT-021).
var keycloakWriteTools = []string{"disable_client", "enable_client"}

/*
keycloakAudit completes a Keycloak instance's audit inside the write's own
transaction (NT-021, "the reach widens a mandate").

A standing mandate is bound to a tool, not to a client, so every active
mandate on a write tool reaches every client in reach, those that enter a
prefix later included. The event says which prefixes and exclusions came and
went, and how many active mandates each write tool has, so the trail shows
what a change widened.
*/
type keycloakAudit struct {
	instance connectortools.Instance
	detail   map[string]any
}

// newKeycloakAudit records the prefixes and exclusions added and removed
// against the stored row. Anything else stored under the name, or nothing,
// had no reach.
func newKeycloakAudit(
	stored settings.Setting, after connectortools.Instance, detail map[string]any,
) (*keycloakAudit, error) {
	if after.Connector != "keycloak" {
		return nil, nil
	}
	var was connectortools.KeycloakConfig
	if stored.Kind != "" {
		previous, err := connectortools.SettingInstance(stored)
		if err != nil {
			return nil, err
		}
		if previous.Connector == "keycloak" {
			was = previous.Keycloak
		}
	}
	now := after.Keycloak
	view, _ := detail["keycloak"].(map[string]any)
	if view == nil {
		return nil, fmt.Errorf("admin: the keycloak detail is missing")
	}
	view["prefixesAdded"] = missingFrom(now.ClientPrefixes, was.ClientPrefixes)
	view["prefixesRemoved"] = missingFrom(was.ClientPrefixes, now.ClientPrefixes)
	view["exclusionsAdded"] = missingFrom(now.ExcludedClientIDs, was.ExcludedClientIDs)
	view["exclusionsRemoved"] = missingFrom(was.ExcludedClientIDs, now.ExcludedClientIDs)
	return &keycloakAudit{instance: after, detail: view}, nil
}

// missingFrom answers the names of from that other does not hold, in order.
// Byte for byte: Keycloak's clientId is case-sensitive, so "Portal" and
// "portal" are two names.
func missingFrom(from, other []string) []string {
	out := []string{}
	for _, name := range from {
		if !slices.Contains(other, name) {
			out = append(out, name)
		}
	}
	return out
}

// countMandates records the count in the audit detail, read in the write's own
// transaction, after the row lock.
func (a *keycloakAudit) countMandates(ctx context.Context, tx settings.DB) error {
	if a == nil {
		return nil
	}
	counts, err := keycloakMandateCounts(ctx, tx, a.instance)
	if err != nil {
		return err
	}
	a.detail["mandates"] = counts
	return nil
}

// KeycloakMandates is how many active standing mandates release each write of
// one Keycloak instance. Each of them reaches every client in reach, those
// that enter a prefix later included (NT-021).
type KeycloakMandates struct {
	DisableClient int
	EnableClient  int
}

// KeycloakMandates reads the count the audit records, for the editor to show
// beside the reach. It is a reading, not a fence: a mandate granted or
// revoked after it is not in it.
func (c *ConnectorInstances) KeycloakMandates(
	ctx context.Context, instance connectortools.Instance,
) (KeycloakMandates, error) {
	counts, err := keycloakMandateCounts(ctx, c.pool, instance)
	if err != nil {
		return KeycloakMandates{}, err
	}
	return KeycloakMandates{DisableClient: counts["disable_client"], EnableClient: counts["enable_client"]}, nil
}

/*
KeycloakMandatesFor counts for an instance not stored yet: the mandates that
would release its writes once it is saved under name at the scope. A mandate is
bound to a tool id and a removal does not revoke it, so a name used before
brings its mandates with it; the form must say so before the save. A new
instance is shared with no area, so its reach is its own scope.
*/
func (c *ConnectorInstances) KeycloakMandatesFor(
	ctx context.Context, scopeKind settings.ScopeKind, scope domain.Scope, name string,
) (KeycloakMandates, error) {
	_, runtime, err := connectorScopes(scopeKind, scope)
	if err != nil {
		return KeycloakMandates{}, err
	}
	return c.KeycloakMandates(ctx, connectortools.Instance{Name: name, Connector: "keycloak", Scope: runtime})
}

/*
keycloakMandateCounts counts, per write tool, the active mandates this
instance would honour: the instance's own tool id, unexpired, unrevoked, in a
scope the instance reaches. The reach is the runtime's own rule, not a copy of
it.

clock_timestamp, not now(): inside a write, now() is when the transaction
began, before the row lock was waited for.
*/
func keycloakMandateCounts(
	ctx context.Context, q settings.DB, instance connectortools.Instance,
) (map[string]int, error) {
	tools := make([]string, 0, len(keycloakWriteTools))
	counts := make(map[string]int, len(keycloakWriteTools))
	for _, op := range keycloakWriteTools {
		id, err := instance.ToolID(op)
		if err != nil {
			return nil, err
		}
		tools, counts[op] = append(tools, string(id)), 0
	}
	rows, err := q.Query(ctx, `
		select tool, company_id, area_id from standing_approvals
		where tool = any($1) and status = 'active' and expires_at > clock_timestamp()`, tools)
	if err != nil {
		return nil, fmt.Errorf("admin: count keycloak mandates: %w", err)
	}
	defer rows.Close()
	reach := instance.Reach()
	for rows.Next() {
		var tool, company, area string
		if err := rows.Scan(&tool, &company, &area); err != nil {
			return nil, fmt.Errorf("admin: scan keycloak mandate: %w", err)
		}
		if reach.Reaches(domain.Scope{Company: domain.CompanyID(company), Area: domain.AreaID(area)}) {
			counts[tool[strings.LastIndex(tool, ".")+1:]]++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("admin: read keycloak mandates: %w", err)
	}
	return counts, nil
}

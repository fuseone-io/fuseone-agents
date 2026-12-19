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

// keycloakDetail is the audit's view: the endpoint and the managed clients
// by internal id, so the trail shows which clients a list change reached.
func keycloakDetail(cfg connectortools.KeycloakConfig) map[string]any {
	return map[string]any{
		"baseUrl": cfg.BaseURL, "realm": cfg.Realm, "clientId": cfg.ClientID, "managedClients": managedIDs(cfg),
	}
}

func managedIDs(cfg connectortools.KeycloakConfig) []string {
	ids := make([]string, 0, len(cfg.ManagedClients))
	for _, managed := range cfg.ManagedClients {
		ids = append(ids, managed.ID)
	}
	return ids
}

// keycloakWriteTools are the operations a standing mandate can release
// without a click (NT-021).
var keycloakWriteTools = []string{"disable_client", "enable_client"}

/*
keycloakAudit completes a Keycloak instance's audit inside the write's own
transaction (NT-021, "the managed list widens a mandate").

A standing mandate is bound to a tool, not to a client, so every active
mandate on a write tool reaches every client the list now holds, those just
added included. The event says which ids came and went, and how many active
mandates each write tool has, so the trail shows what a list change widened.
*/
type keycloakAudit struct {
	instance connectortools.Instance
	detail   map[string]any
}

// newKeycloakAudit records the ids added and removed against the stored row.
// Anything else stored under the name, or nothing, had no managed clients.
func newKeycloakAudit(
	stored settings.Setting, after connectortools.Instance, detail map[string]any,
) (*keycloakAudit, error) {
	if after.Connector != "keycloak" {
		return nil, nil
	}
	var was []string
	if stored.Kind != "" {
		previous, err := connectortools.SettingInstance(stored)
		if err != nil {
			return nil, err
		}
		if previous.Connector == "keycloak" {
			was = managedIDs(previous.Keycloak)
		}
	}
	now := managedIDs(after.Keycloak)
	view, _ := detail["keycloak"].(map[string]any)
	if view == nil {
		return nil, fmt.Errorf("admin: the keycloak detail is missing")
	}
	view["added"], view["removed"] = missingFrom(now, was), missingFrom(was, now)
	return &keycloakAudit{instance: after, detail: view}, nil
}

// missingFrom answers the ids of from that other does not hold, in order.
func missingFrom(from, other []string) []string {
	out := []string{}
	for _, id := range from {
		if !slices.ContainsFunc(other, func(o string) bool { return strings.EqualFold(o, id) }) {
			out = append(out, id)
		}
	}
	return out
}

/*
countMandates counts, per write tool, the active mandates this instance would
honour: the instance's own tool id, unexpired, unrevoked, in a scope the
instance reaches. The reach is the runtime's own rule, not a copy of it.

clock_timestamp, not now(): now() is when the transaction began, before the
row lock was waited for.
*/
func (a *keycloakAudit) countMandates(ctx context.Context, tx settings.DB) error {
	if a == nil {
		return nil
	}
	tools := make([]string, 0, len(keycloakWriteTools))
	counts := make(map[string]int, len(keycloakWriteTools))
	for _, op := range keycloakWriteTools {
		id, err := a.instance.ToolID(op)
		if err != nil {
			return err
		}
		tools, counts[op] = append(tools, string(id)), 0
	}
	rows, err := tx.Query(ctx, `
		select tool, company_id, area_id from standing_approvals
		where tool = any($1) and status = 'active' and expires_at > clock_timestamp()`, tools)
	if err != nil {
		return fmt.Errorf("admin: count keycloak mandates: %w", err)
	}
	defer rows.Close()
	reach := a.instance.Reach()
	for rows.Next() {
		var tool, company, area string
		if err := rows.Scan(&tool, &company, &area); err != nil {
			return fmt.Errorf("admin: scan keycloak mandate: %w", err)
		}
		if reach.Reaches(domain.Scope{Company: domain.CompanyID(company), Area: domain.AreaID(area)}) {
			counts[tool[strings.LastIndex(tool, ".")+1:]]++
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("admin: read keycloak mandates: %w", err)
	}
	a.detail["mandates"] = counts
	return nil
}

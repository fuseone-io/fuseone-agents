package admin

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

/*
keptCredentialsStay judges a server write against the credentials it keeps
(see credential_binding.go): the shared credential and the sign-in's client
secret must still be bound to what they were given for, and it answers whether
the server's transport or URL moved under its people's personal credentials.
*/
func (i *Integrations) keptCredentialsStay(
	stored settings.Setting, was storedServer, w MCPServerWrite,
	held, merged domain.MCPCredentials, login foldedLogin,
) (bool, error) {
	if stored.Kind == "" {
		return false, nil
	}
	before, after := storedAddress(was), serverAddress(w.Server)
	if err := mcpCredentialStays(before, after, held, w.Given, merged); err != nil {
		return false, err
	}
	if err := loginSecretStays(was.OAuthLogin, was.URL, login.stored, w.Server.URL, login.secret); err != nil {
		return false, err
	}
	return before.remote() != after.remote(), nil
}

/*
dropPersonalCredentials removes every person's credential for a server whose
address changed, in the server write's transaction. Each was given for the
server as it was, by somebody who did not make the change; they connect again.
*/
func (i *Integrations) dropPersonalCredentials(ctx context.Context, tx settings.DB, server string) error {
	rows, err := i.settings.ListUnderPrefixTx(ctx, tx, settings.KindMCPUserCredential, encodeSettingPart(server)+".")
	if err != nil {
		return err
	}
	for _, row := range rows {
		var stored storedMCPUserCredential
		if err := json.Unmarshal(row.Value, &stored); err != nil {
			return fmt.Errorf("admin: decode personal MCP credential %s: %w", row.Name, err)
		}
		if rowServer(stored, row.Name) != server {
			continue
		}
		if err := i.settings.DeleteTx(ctx, tx, row.ScopeKind, row.Scope, row.Kind, row.Name); err != nil {
			return err
		}
	}
	return nil
}

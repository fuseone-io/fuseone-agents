package admin

import (
	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/settings"
)

/*
tokenStays keeps a stored token with the endpoint it was given for. A write
that omits the token keeps the stored one, which is allowed only while
connectortools.SecretEndpoint stays the same; a change of connector is a change
of endpoint, and an endpoint the connector does not define is never kept.

A write that sends a token, or clears it, carries nothing over and passes.
*/
func tokenStays(stored settings.Setting, after connectortools.Instance, tokenSent, clear bool) error {
	if tokenSent || clear || stored.Kind == "" || !stored.HasSecret {
		return nil
	}
	was, err := connectortools.SettingInstance(stored)
	if err != nil {
		return err
	}
	before, known := connectortools.SecretEndpoint(was)
	now, defined := connectortools.SecretEndpoint(after)
	if !known || !defined || before != now {
		return ErrCredentialBound
	}
	return nil
}

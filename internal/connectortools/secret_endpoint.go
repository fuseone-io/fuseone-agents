package connectortools

import "strings"

/*
SecretEndpoint names where an instance's token is sent and how it is presented
there: the fields that, changed, would hand the same token to someone else.

A stored token belongs to the endpoint it was given for. A write that keeps the
token must keep the endpoint; one that changes the endpoint sends the token
again. Fields that only shape what the instance does with a server it already
trusts (a mount, an index, a list) are not part of it.

The answer is false for a connector that holds no token, and for one that holds
a token and has not said where it goes. Callers treat that as an endpoint that
cannot be kept, so a connector added later without a case here fails closed.
*/
func SecretEndpoint(instance Instance) (string, bool) {
	var fields []string
	switch instance.Connector {
	case "vault":
		fields = []string{endpointURL(instance.Vault.Address), instance.Vault.Namespace}
	case "cloudflare":
		fields = []string{endpointURL(instance.Cloudflare.BaseURL)}
	case "elasticsearch":
		fields = []string{endpointURL(instance.Elasticsearch.BaseURL), instance.Elasticsearch.Username}
	case "evidence":
		cfg := instance.Evidence
		fields = []string{endpointURL(cfg.BaseURL), cfg.AuthHeader, cfg.AuthPrefix}
	case "keycloak":
		cfg := instance.Keycloak
		fields = []string{keycloakBaseURL(cfg), cfg.Realm, cfg.ClientID}
	default:
		return "", false
	}
	// The connector leads, so endpoints of different connectors never meet.
	return strings.Join(append([]string{instance.Connector}, fields...), "\x00"), true
}

// endpointURL ignores a trailing slash, which every client strips before use.
// Nothing else is normalised: an endpoint compared too strictly only asks for
// the token again.
func endpointURL(raw string) string {
	return strings.TrimRight(raw, "/")
}

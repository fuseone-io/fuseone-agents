package connectortools

import (
	"testing"

	"github.com/fuseone/agents/internal/connectors"
)

func endpointOf(t *testing.T, instance Instance) string {
	t.Helper()
	endpoint, ok := SecretEndpoint(instance)
	if !ok {
		t.Fatalf("%s has no secret endpoint", instance.Connector)
	}
	return endpoint
}

func tokenInstances() map[string]Instance {
	return map[string]Instance{
		"vault": {Connector: "vault", Vault: VaultConfig{
			Address: "https://vault.example", Namespace: "team", Mount: "secret",
			AllowedPathPrefixes: []string{"certs"},
		}},
		"cloudflare": {Connector: "cloudflare", Cloudflare: CloudflareConfig{
			BaseURL: "https://api.cloudflare.example/client/v4", AccountID: "acct", ListID: "list",
		}},
		"elasticsearch": {Connector: "elasticsearch", Elasticsearch: ElasticsearchConfig{
			BaseURL: "https://es.example:9200", Username: "reader", Index: "logs-*",
		}},
		"keycloak": {Connector: "keycloak", Keycloak: KeycloakConfig{
			BaseURL: "https://sso.example/auth", Realm: "customers", ClientID: "fuseone-agent",
			ClientPrefixes: []string{"portal"}, ExcludedClientIDs: []string{"portal-core"},
		}},
		"evidence": {Connector: "evidence", Evidence: EvidenceConfig{
			BaseURL: "https://source.example", AuthHeader: "X-Api-Token", AuthPrefix: "Token ",
			Rows: "result",
		}},
	}
}

// Every field that decides where a token is sent, or how it is presented
// there, is part of the endpoint: changing any one of them changes it.
func TestSecretEndpoint_eachFieldThatAddressesTheToken_changesIt(t *testing.T) {
	t.Parallel()
	moves := []struct {
		name, connector string
		move            func(*Instance)
	}{
		{"address", "vault", func(i *Instance) { i.Vault.Address = "https://vault-2.example" }},
		{"namespace", "vault", func(i *Instance) { i.Vault.Namespace = "other" }},
		{"base url", "cloudflare", func(i *Instance) { i.Cloudflare.BaseURL = "https://cf.other.example" }},
		{"base url to the default", "cloudflare", func(i *Instance) { i.Cloudflare.BaseURL = "" }},
		{"base url", "elasticsearch", func(i *Instance) { i.Elasticsearch.BaseURL = "https://es-2.example:9200" }},
		{"username", "elasticsearch", func(i *Instance) { i.Elasticsearch.Username = "admin" }},
		{"base url", "evidence", func(i *Instance) { i.Evidence.BaseURL = "https://source-2.example" }},
		{"base url path", "evidence", func(i *Instance) { i.Evidence.BaseURL = "https://source.example/v2" }},
		{"header", "evidence", func(i *Instance) { i.Evidence.AuthHeader = "X-Other" }},
		{"prefix", "evidence", func(i *Instance) { i.Evidence.AuthPrefix = "" }},
		{"base url", "keycloak", func(i *Instance) { i.Keycloak.BaseURL = "https://sso-new.example/auth" }},
		{"base url context path", "keycloak", func(i *Instance) { i.Keycloak.BaseURL = "https://sso.example" }},
		{"realm", "keycloak", func(i *Instance) { i.Keycloak.Realm = "partners" }},
		{"client id", "keycloak", func(i *Instance) { i.Keycloak.ClientID = "other-agent" }},
	}
	for _, tc := range moves {
		t.Run(tc.connector+" "+tc.name, func(t *testing.T) {
			t.Parallel()
			instance := tokenInstances()[tc.connector]
			moved := instance
			tc.move(&moved)
			if endpointOf(t, instance) == endpointOf(t, moved) {
				t.Fatalf("endpoint unchanged: %q", endpointOf(t, instance))
			}
		})
	}
}

// Fields that only shape what the instance does with the server it already
// trusts leave the endpoint alone, and so does a trailing slash.
func TestSecretEndpoint_fieldsThatDoNotAddressTheToken_keepIt(t *testing.T) {
	t.Parallel()
	edits := map[string]func(*Instance){
		"vault":         func(i *Instance) { i.Vault.Mount = "kv"; i.Vault.AllowedPathPrefixes = []string{"other"} },
		"cloudflare":    func(i *Instance) { i.Cloudflare.ListID = "other"; i.Cloudflare.MaxBlocksPerDay = 3 },
		"elasticsearch": func(i *Instance) { i.Elasticsearch.Index = "other-*"; i.Elasticsearch.MaxWindowDays = 2 },
		"evidence":      func(i *Instance) { i.Evidence.Rows = "data"; i.Evidence.MaxEvents = 5 },
		"keycloak": func(i *Instance) {
			i.Keycloak.ClientPrefixes = []string{"billing-"}
			i.Keycloak.ExcludedClientIDs = nil
		},
	}
	for connector, edit := range edits {
		t.Run(connector, func(t *testing.T) {
			t.Parallel()
			instance := tokenInstances()[connector]
			edited := instance
			edit(&edited)
			if endpointOf(t, instance) != endpointOf(t, edited) {
				t.Fatal("endpoint changed by a field that does not address the token")
			}
		})
	}
	t.Run("trailing slash", func(t *testing.T) {
		t.Parallel()
		instance := tokenInstances()["elasticsearch"]
		slashed := instance
		slashed.Elasticsearch.BaseURL += "/"
		if endpointOf(t, instance) != endpointOf(t, slashed) {
			t.Fatal("a trailing slash changed the endpoint")
		}
	})
}

// Endpoints of different connectors never compare equal, so a change of
// connector is always a change of endpoint.
func TestSecretEndpoint_differentConnectors_neverEqual(t *testing.T) {
	t.Parallel()
	seen := map[string]string{}
	for name, instance := range tokenInstances() {
		endpoint := endpointOf(t, instance)
		if other, ok := seen[endpoint]; ok {
			t.Fatalf("%s and %s share endpoint %q", name, other, endpoint)
		}
		seen[endpoint] = name
	}
	if endpointOf(t, Instance{Connector: "vault"}) == endpointOf(t, Instance{Connector: "elasticsearch"}) {
		t.Fatal("two empty configurations of different connectors compare equal")
	}
}

// Every connector that holds a token defines its endpoint. A connector added
// later without one fails here, and the write path refuses to keep its token.
func TestSecretEndpoint_everyTokenConnector_definesOne(t *testing.T) {
	t.Parallel()
	for _, connector := range connectors.Catalog() {
		if !RequiresToken(connector.ID) {
			continue
		}
		if _, ok := SecretEndpoint(Instance{Connector: connector.ID}); !ok {
			t.Errorf("%s holds a token and defines no endpoint", connector.ID)
		}
	}
	if _, ok := SecretEndpoint(Instance{Connector: "sql"}); ok {
		t.Error("sql holds no token, so it has no secret endpoint")
	}
}

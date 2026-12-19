package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/fuseone/agents/internal/testdb"
)

/*
An administrator configures a Keycloak instance through the API and reads
every field back; repointing it without the secret is refused at the same
door. Config injected straight into the store would not see a field that
dies in a conversion (NT-021, delivery 1).
*/
func TestKeycloakInstance_throughTheAPI_roundTripsAndBindsTheSecret(t *testing.T) {
	pool := testdb.Pool(t)
	w := readBackWorldOn(t, pool)
	const path = "/admin/integrations/connectors/instances/kc-journey?scopeKind=installation"
	t.Cleanup(func() {
		_, _ = pool.Exec(t.Context(), `delete from settings where kind = 'connector_instance' and name = 'kc-journey'`)
	})
	body := func(base string, token *string) map[string]any {
		out := map[string]any{
			"connector": "keycloak", "scopeKind": "installation",
			"keycloak": map[string]any{
				"baseUrl": base, "realm": "customers", "clientId": "fuseone-agent",
				"clientPrefixes": []string{"portal-"}, "excludedClientIds": []string{"portal-core"},
			},
		}
		if token != nil {
			out["token"] = *token
		}
		return out
	}
	secret := "kc-secret"
	etag := put(t, w, path, "", body("https://sso.example/auth", &secret))

	got := w.call(t, etagCall{method: http.MethodGet, path: path})
	var read struct {
		HasToken bool            `json:"hasToken"`
		Keycloak json.RawMessage `json:"keycloak"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &read); err != nil {
		t.Fatalf("decode: %v", err)
	}
	const want = `{"baseUrl":"https://sso.example/auth","clientId":"fuseone-agent",` +
		`"clientPrefixes":["portal-"],"excludedClientIds":["portal-core"],"realm":"customers"}`
	if !read.HasToken || string(read.Keycloak) != want {
		t.Fatalf("read back = %s (hasToken %v)", read.Keycloak, read.HasToken)
	}

	moved := w.call(t, etagCall{
		method: http.MethodPut, path: path, ifMatch: []string{etag},
		body: body("https://sso-new.example/auth", nil),
	})
	if moved.Code != http.StatusBadRequest {
		t.Fatalf("a repoint without the secret = %d: %s", moved.Code, moved.Body)
	}
}

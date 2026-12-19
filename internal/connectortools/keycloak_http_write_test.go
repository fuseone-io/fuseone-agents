package connectortools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// The update is the smallest body the mechanism allows: enabled, and the
// service account flag echoed from the read. Anything else in the body is a
// field Keycloak would act on (NT-021, "The update mechanism").
func TestHTTPKeycloakClient_updateClient_putsOnlyTheTwoFields(t *testing.T) {
	t.Parallel()
	var method, path, auth, contentType string
	var body map[string]any
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.EscapedPath()
		auth, contentType = r.Header.Get("Authorization"), r.Header.Get("Content-Type")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := NewHTTPKeycloakClient(server.Client())
	err := client.UpdateClient(t.Context(), kcTestConfig(server.URL), SecretValue{value: "ACCESS-1"}, kcPortalID,
		KeycloakUpdate{Enabled: false, ServiceAccountsEnabled: true})
	if err != nil {
		t.Fatalf("UpdateClient: %v", err)
	}
	if method != http.MethodPut || path != "/auth/admin/realms/cust%20omers/clients/"+kcPortalID {
		t.Fatalf("%s %s", method, path)
	}
	if auth != "Bearer ACCESS-1" || !strings.HasPrefix(contentType, "application/json") {
		t.Fatalf("auth = %q content type = %q", auth, contentType)
	}
	want := map[string]any{"enabled": false, "serviceAccountsEnabled": true}
	if fmt.Sprint(body) != fmt.Sprint(want) {
		t.Fatalf("body = %v, want %v", body, want)
	}
}

func TestHTTPKeycloakClient_updateClient_statusIsTheErrorNeverTheBody(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		fmt.Fprint(w, "REMOTE-BODY-CANARY")
	}))
	defer server.Close()

	err := NewHTTPKeycloakClient(server.Client()).UpdateClient(t.Context(), kcTestConfig(server.URL),
		SecretValue{value: "ACCESS-1"}, kcPortalID, KeycloakUpdate{Enabled: true})
	var remote keycloakRemoteError
	if !asKeycloakRemote(err, &remote) || remote.status != http.StatusBadGateway {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "CANARY") {
		t.Fatalf("the remote body reached the error: %v", err)
	}
}

// The post-write check compares attribute keys, never their values: a value
// can be a secret, the set of keys cannot.
func TestHTTPKeycloakClient_client_keepsAttributeKeysSortedAndNoValues(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"id":"`+kcPortalID+`","clientId":"portal",
			"attributes":{"pkce.code.challenge.method":"S256","backchannel.logout.url":"VALUE-CANARY"}}`)
	}))
	defer server.Close()

	got, err := NewHTTPKeycloakClient(server.Client()).Client(t.Context(), kcTestConfig(server.URL),
		SecretValue{value: "ACCESS-1"}, kcPortalID)
	if err != nil {
		t.Fatalf("Client: %v", err)
	}
	if !slices.Equal(got.AttributeKeys, []string{"backchannel.logout.url", "pkce.code.challenge.method"}) {
		t.Fatalf("keys = %v", got.AttributeKeys)
	}
	if strings.Contains(fmt.Sprintf("%+v", got), "CANARY") {
		t.Fatalf("an attribute value survived the decode: %+v", got)
	}
}

package connectortools

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func kcTestConfig(base string) KeycloakConfig {
	return KeycloakConfig{BaseURL: base + "/auth/", Realm: "cust omers", ClientID: "fuseone-agent"}
}

// The secret travels in the form body of a client-credentials grant, to the
// configured realm under the configured context path, and nowhere else.
func TestHTTPKeycloakClient_token_clientCredentialsToTheRealm(t *testing.T) {
	t.Parallel()
	var path, rawQuery string
	var form url.Values
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, rawQuery = r.URL.EscapedPath(), r.URL.RawQuery
		_ = r.ParseForm()
		form = r.PostForm
		fmt.Fprint(w, `{"access_token":"ACCESS-1","expires_in":60,"token_type":"Bearer"}`)
	}))
	defer server.Close()

	client := NewHTTPKeycloakClient(server.Client())
	access, err := client.Token(t.Context(), kcTestConfig(server.URL), SecretValue{value: "CANARY-secret"})
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if access.value != "ACCESS-1" {
		t.Fatalf("access = %q", access.value)
	}
	if path != "/auth/realms/cust%20omers/protocol/openid-connect/token" {
		t.Fatalf("path = %q", path)
	}
	if strings.Contains(rawQuery, "CANARY") {
		t.Fatalf("the secret reached the query: %q", rawQuery)
	}
	if form.Get("grant_type") != "client_credentials" || form.Get("client_id") != "fuseone-agent" ||
		form.Get("client_secret") != "CANARY-secret" {
		t.Fatalf("form = %v", form)
	}
}

// The admin read keeps a fixed projection: the secret of a confidential
// client is in Keycloak's answer and must not survive the decode.
func TestHTTPKeycloakClient_client_projectsAndDropsTheSecret(t *testing.T) {
	t.Parallel()
	var path, auth string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.EscapedPath(), r.Header.Get("Authorization")
		fmt.Fprint(w, `{"id":"`+kcPortalID+`","clientId":"portal","name":"Portal","description":"d",
			"enabled":true,"secret":"CLIENT-SECRET-CANARY","serviceAccountsEnabled":true,
			"authorizationServicesEnabled":false,"publicClient":false,"bearerOnly":false,
			"attributes":{"client.secret.rotated":"","pkce.code.challenge.method":"S256"}}`)
	}))
	defer server.Close()

	client := NewHTTPKeycloakClient(server.Client())
	got, err := client.Client(t.Context(), kcTestConfig(server.URL), SecretValue{value: "ACCESS-1"}, kcPortalID)
	if err != nil {
		t.Fatalf("Client: %v", err)
	}
	if path != "/auth/admin/realms/cust%20omers/clients/"+kcPortalID || auth != "Bearer ACCESS-1" {
		t.Fatalf("path = %q auth = %q", path, auth)
	}
	if got.ClientID != "portal" || !got.Enabled || !got.ServiceAccountsEnabled || got.Rotating {
		t.Fatalf("got = %+v", got)
	}
	if strings.Contains(fmt.Sprintf("%+v", got), "CANARY") {
		t.Fatalf("the client secret survived the decode: %+v", got)
	}
}

func TestHTTPKeycloakClient_client_rotationAttributeMarksRotating(t *testing.T) {
	t.Parallel()
	for _, key := range keycloakRotationAttributes {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, `{"id":%q,"clientId":"portal","enabled":true,"attributes":{%q:"1765000000"}}`, kcPortalID, key)
		}))
		got, err := NewHTTPKeycloakClient(server.Client()).
			Client(t.Context(), kcTestConfig(server.URL), SecretValue{value: "a"}, kcPortalID)
		server.Close()
		if err != nil || !got.Rotating {
			t.Fatalf("%s: got %+v, err %v", key, got, err)
		}
	}
}

func TestHTTPKeycloakClient_client_missingIsItsOwnError(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"Could not find client"}`)
	}))
	defer server.Close()
	_, err := NewHTTPKeycloakClient(server.Client()).
		Client(t.Context(), kcTestConfig(server.URL), SecretValue{value: "a"}, kcPortalID)
	if !errors.Is(err, errKeycloakClientMissing) {
		t.Fatalf("err = %v", err)
	}
}

func TestHTTPKeycloakClient_aFailedStatus_leaksNothing(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":"invalid_client","error_description":"remote-text-REMOTE"}`)
	}))
	defer server.Close()
	_, err := NewHTTPKeycloakClient(server.Client()).
		Token(t.Context(), kcTestConfig(server.URL), SecretValue{value: "CANARY"})
	if err == nil || strings.Contains(err.Error(), "REMOTE") || strings.Contains(err.Error(), "CANARY") {
		t.Fatalf("err = %v", err)
	}
	var remote keycloakRemoteError
	if !errors.As(err, &remote) || remote.status != http.StatusUnauthorized {
		t.Fatalf("err = %v, want the status kept", err)
	}
}

func TestHTTPKeycloakClient_aRedirect_isRefused(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.example/", http.StatusFound)
	}))
	defer server.Close()
	if _, err := NewHTTPKeycloakClient(server.Client()).
		Token(t.Context(), kcTestConfig(server.URL), SecretValue{value: "s"}); err == nil {
		t.Fatal("a redirect was followed with the client secret")
	}
}

func TestHTTPKeycloakClient_anOversizedBody_isRefused(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"id":"x","clientId":"`)
		_, _ = io.Copy(w, io.LimitReader(neverEnding('a'), maxKeycloakResponseBytes+1))
		fmt.Fprint(w, `"}`)
	}))
	defer server.Close()
	if _, err := NewHTTPKeycloakClient(server.Client()).
		Client(t.Context(), kcTestConfig(server.URL), SecretValue{value: "a"}, kcPortalID); err == nil {
		t.Fatal("a body past the limit was decoded")
	}
}

func TestHTTPKeycloakClient_noSecret_neverDials(t *testing.T) {
	t.Parallel()
	dialled := false
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { dialled = true }))
	defer server.Close()
	if _, err := NewHTTPKeycloakClient(server.Client()).
		Token(t.Context(), kcTestConfig(server.URL), SecretValue{}); err == nil || dialled {
		t.Fatalf("err = %v, dialled = %v", err, dialled)
	}
}

type neverEnding byte

func (b neverEnding) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(b)
	}
	return len(p), nil
}

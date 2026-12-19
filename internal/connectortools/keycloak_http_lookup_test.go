package connectortools

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// The lookup asks for the exact clientId, never a search: on 17.0.1 and
// 26.8.3 only the plain query matches exactly and case-sensitively (NT-021,
// amendment 1). The name is query-escaped, so it cannot add parameters.
func TestHTTPKeycloakClient_lookup_asksForTheExactClientIDWithoutSearch(t *testing.T) {
	t.Parallel()
	var path string
	var query url.Values
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, query = r.URL.EscapedPath(), r.URL.Query()
		fmt.Fprintf(w, `[{"id":%q,"clientId":"teste-a&search=true","enabled":true,"secret":"CANARY"}]`, kcPortalID)
	}))
	defer server.Close()

	got, err := NewHTTPKeycloakClient(server.Client()).
		Lookup(t.Context(), kcTestConfig(server.URL), SecretValue{value: "a"}, "teste-a&search=true")
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if path != "/auth/admin/realms/cust%20omers/clients" {
		t.Fatalf("path = %q", path)
	}
	if query.Get("clientId") != "teste-a&search=true" || query.Has("search") || len(query) != 1 {
		t.Fatalf("query = %v", query)
	}
	if got.ID != kcPortalID || strings.Contains(fmt.Sprintf("%+v", got), "CANARY") {
		t.Fatalf("got = %+v", got)
	}
}

// Only a byte-equal clientId resolves. A server that matched loosely, or
// answered two clients, resolves nothing: the write fails closed.
func TestHTTPKeycloakClient_lookup_resolvesOnlyOneByteEqualClient(t *testing.T) {
	t.Parallel()
	one := func(clientID string) string {
		return fmt.Sprintf(`{"id":%q,"clientId":%q,"enabled":true}`, kcPortalID, clientID)
	}
	cases := map[string]struct {
		body string
		want error
	}{
		"none":            {`[]`, errKeycloakClientMissing},
		"other case only": {`[` + one("Teste-A") + `]`, errKeycloakClientMissing},
		"two exact":       {`[` + one("teste-a") + `,` + one("teste-a") + `]`, errKeycloakAmbiguousLookup},
	}
	for name, c := range cases {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, c.body)
		}))
		_, err := NewHTTPKeycloakClient(server.Client()).
			Lookup(t.Context(), kcTestConfig(server.URL), SecretValue{value: "a"}, "teste-a")
		server.Close()
		if !errors.Is(err, c.want) {
			t.Fatalf("%s: err = %v, want %v", name, err, c.want)
		}
	}
}

// The search pages with first and max and keeps Keycloak's own answer: the
// reach is decided by the caller, never by Keycloak's substring match.
func TestHTTPKeycloakClient_search_pagesAndDropsTheSecret(t *testing.T) {
	t.Parallel()
	var query url.Values
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query()
		fmt.Fprintf(w, `[{"id":%q,"clientId":"x-teste_a","enabled":false,"secret":"CANARY",
			"authorizationServicesEnabled":true}]`, kcPortalID)
	}))
	defer server.Close()

	got, err := NewHTTPKeycloakClient(server.Client()).
		Search(t.Context(), kcTestConfig(server.URL), SecretValue{value: "a"}, "teste_", 200)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if query.Get("clientId") != "teste_" || query.Get("search") != "true" ||
		query.Get("first") != "200" || query.Get("max") != "100" {
		t.Fatalf("query = %v", query)
	}
	if len(got) != 1 || got[0].ClientID != "x-teste_a" || !got[0].AuthorizationServicesEnabled ||
		strings.Contains(fmt.Sprintf("%+v", got), "CANARY") {
		t.Fatalf("got = %+v", got)
	}
}

func TestHTTPKeycloakClient_search_aPageWithAnUnusableClient_isAnError(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `[{"clientId":"no-id"}]`)
	}))
	defer server.Close()
	if _, err := NewHTTPKeycloakClient(server.Client()).
		Search(t.Context(), kcTestConfig(server.URL), SecretValue{value: "a"}, "no-", 0); err == nil {
		t.Fatal("a client without an id was accepted")
	}
}

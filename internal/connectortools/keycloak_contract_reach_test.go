package connectortools

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// kcListNames runs list_clients through the layer against a real server and
// answers the names listed, whether it was truncated, and the raw result.
func kcListNames(t *testing.T, layer *Layer, args string) ([]string, bool, string) {
	t.Helper()
	result, err := layer.Invoke(t.Context(), kcCall("list_clients", args))
	if err != nil || result.Failed {
		t.Fatalf("list_clients: %+v %v", result, err)
	}
	raw, err := layer.content.Get(t.Context(), result.ResultRef)
	if err != nil {
		t.Fatalf("content: %v", err)
	}
	out := kcDecode(t, layer, result)
	var names []string
	for _, entry := range out["clients"].([]any) {
		names = append(names, entry.(map[string]any)["clientId"].(string))
	}
	return names, out["truncated"] == true, string(raw)
}

// The lookup the writes rely on matches exactly and case-sensitively, and
// two names that differ only in case are two clients (NT-021, amendment 1).
func TestKeycloakContract_lookup_isExactAndCaseSensitive(t *testing.T) {
	t.Parallel()
	for _, base := range keycloakServers(t) {
		t.Run(base, func(t *testing.T) {
			t.Parallel()
			admin := newKCAdmin(t, base)
			cfg, secret := admin.connector("view-clients")
			lower := admin.createClient(map[string]any{"clientId": "app-one"})
			admin.createClient(map[string]any{"clientId": "App-One"})
			admin.createClient(map[string]any{"clientId": "app-one-two"})
			client := NewHTTPKeycloakClient(nil)
			access, err := client.Token(t.Context(), cfg, secret)
			if err != nil {
				t.Fatalf("Token: %v", err)
			}
			if got, err := client.Lookup(t.Context(), cfg, access, "app-one"); err != nil || got.ID != lower {
				t.Fatalf("app-one: %+v %v", got, err)
			}
			if _, err := client.Lookup(t.Context(), cfg, access, "APP-ONE"); !errors.Is(err, errKeycloakClientMissing) {
				t.Fatalf("APP-ONE: err = %v", err)
			}
		})
	}
}

// _ and % are wildcards in Keycloak's search; a prefix holding them lists
// only the names that start with it literally.
func TestKeycloakContract_wildcardsInAPrefix_listOnlyLiteralMatches(t *testing.T) {
	t.Parallel()
	for _, base := range keycloakServers(t) {
		t.Run(base, func(t *testing.T) {
			t.Parallel()
			admin := newKCAdmin(t, base)
			cfg, secret := admin.connector("view-clients")
			for _, name := range []string{"t_one", "tXone", "x-t_one", "p%two", "pXtwo", "T_ONE"} {
				admin.createClient(map[string]any{"clientId": name})
			}
			cfg.ClientPrefixes = []string{"t_", "p%"}
			names, _, _ := kcListNames(t, kcContractLayer(t, cfg, secret), `{}`)
			if want := []string{"p%two", "t_one"}; !slices.Equal(names, want) {
				t.Fatalf("listed %v, want %v", names, want)
			}
		})
	}
}

// More clients under a prefix than one page holds are read across pages;
// the answer holds the first 100 and says so, and clientIdPrefix narrows.
// A confidential client's secret, which 26.8.3 sends in the list, never
// reaches the result.
func TestKeycloakContract_pagedList_truncatesNarrowsAndDropsTheSecret(t *testing.T) {
	t.Parallel()
	for _, base := range keycloakServers(t) {
		t.Run(base, func(t *testing.T) {
			t.Parallel()
			admin := newKCAdmin(t, base)
			cfg, secret := admin.connector("view-clients")
			for i := range 120 {
				admin.createClient(map[string]any{"clientId": fmt.Sprintf("bulk-%03d", i), "publicClient": false,
					"secret": "contract-secret-CANARY"})
			}
			cfg.ClientPrefixes = []string{"bulk-"}
			layer := kcContractLayer(t, cfg, secret)
			names, truncated, raw := kcListNames(t, layer, `{}`)
			if len(names) != maxKeycloakListed || names[0] != "bulk-000" || !truncated {
				t.Fatalf("listed %d from %q, truncated %v", len(names), names[0], truncated)
			}
			if strings.Contains(raw, "CANARY") {
				t.Fatal("a client secret reached the list result")
			}
			names, truncated, _ = kcListNames(t, layer, `{"clientIdPrefix":"bulk-1"}`)
			if len(names) != 20 || names[0] != "bulk-100" || truncated {
				t.Fatalf("narrowed to %d from %q, truncated %v", len(names), names[0], truncated)
			}
		})
	}
}

// A client's internal id can be set on creation, as an import does, and the
// server keeps two that differ only in case as two clients: the listing
// shows both.
func TestKeycloakContract_idsDifferingOnlyInCase_bothListed(t *testing.T) {
	t.Parallel()
	for _, base := range keycloakServers(t) {
		t.Run(base, func(t *testing.T) {
			t.Parallel()
			admin := newKCAdmin(t, base)
			cfg, secret := admin.connector("view-clients")
			id := "case-" + admin.realm
			admin.createClient(map[string]any{"id": strings.ToUpper(id), "clientId": "casep-a"})
			admin.createClient(map[string]any{"id": id, "clientId": "casep-b"})
			cfg.ClientPrefixes = []string{"casep-"}
			names, truncated, _ := kcListNames(t, kcContractLayer(t, cfg, secret), `{}`)
			if want := []string{"casep-a", "casep-b"}; !slices.Equal(names, want) || truncated {
				t.Fatalf("listed %v (truncated %v), want %v", names, truncated, want)
			}
		})
	}
}

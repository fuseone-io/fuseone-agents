package connectortools

import (
	"fmt"
	"slices"
	"testing"

	"github.com/fuseone/agents/internal/domain"
)

func kcClient(id, clientID string) KeycloakClient {
	return KeycloakClient{ID: id, ClientID: clientID, Enabled: true}
}

func kcUUID(i int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", i) }

func kcListed(t *testing.T, remote *fakeKeycloak, instance Instance, args string) (map[string]any, []string) {
	t.Helper()
	layer := kcLayerWith(t, remote, instance)
	result, err := layer.Invoke(t.Context(), kcCall("list_clients", args))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if !result.Labels.Has(domain.LabelUntrusted) {
		t.Fatal("clientIds chosen in Keycloak came back without the untrusted label")
	}
	out := kcResult(t, layer, result)
	listed, _ := out["clients"].([]any)
	names := make([]string, 0, len(listed))
	for _, entry := range listed {
		names = append(names, entry.(map[string]any)["clientId"].(string))
	}
	return out, names
}

// Keycloak's search matches loosely; only the reach decides. A name in
// another case, one that contains the prefix, an excluded one and a
// built-in are all in the search's answer and none is listed.
func TestKeycloakListClients_keepsOnlyTheReach_sortedByClientID(t *testing.T) {
	t.Parallel()
	remote := &fakeKeycloak{clients: map[string]KeycloakClient{
		kcUUID(1): kcClient(kcUUID(1), "portal-v2"),
		kcUUID(2): kcClient(kcUUID(2), "billing-api"),
		kcUUID(3): kcClient(kcUUID(3), "Portal-admin"),
		kcUUID(4): kcClient(kcUUID(4), "x-portal"),
		kcUUID(5): kcClient(kcUUID(5), "billing-core"),
		kcUUID(6): kcClient(kcUUID(6), "portal"),
		kcUUID(7): kcClient(kcUUID(7), "billing"),
	}}
	out, names := kcListed(t, remote, validKeycloakInstance(), `{}`)
	if want := []string{"billing-api", "portal", "portal-v2"}; !slices.Equal(names, want) {
		t.Fatalf("listed %v, want %v", names, want)
	}
	if out["truncated"] != false || remote.tokens != 1 {
		t.Fatalf("truncated = %v, tokens = %d", out["truncated"], remote.tokens)
	}
}

// _ and % are wildcards in Keycloak's search and literal in a prefix.
func TestKeycloakListClients_wildcardsInAPrefix_matchOnlyLiterally(t *testing.T) {
	t.Parallel()
	instance := validKeycloakInstance()
	instance.Keycloak.ClientPrefixes = []string{"t_", "p%"}
	remote := &fakeKeycloak{
		clients: map[string]KeycloakClient{
			kcUUID(1): kcClient(kcUUID(1), "t_one"),
			kcUUID(2): kcClient(kcUUID(2), "p%two"),
		},
		noise: []KeycloakClient{kcClient(kcUUID(3), "t-one"), kcClient(kcUUID(4), "pXtwo")},
	}
	_, names := kcListed(t, remote, instance, `{}`)
	if want := []string{"p%two", "t_one"}; !slices.Equal(names, want) {
		t.Fatalf("listed %v, want %v", names, want)
	}
}

// Overlapping prefixes find the same client twice; it is listed once.
func TestKeycloakListClients_overlappingPrefixes_listAClientOnce(t *testing.T) {
	t.Parallel()
	instance := validKeycloakInstance()
	instance.Keycloak.ClientPrefixes = []string{"portal", "portal-"}
	remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcUUID(1): kcClient(kcUUID(1), "portal-v2")}}
	_, names := kcListed(t, remote, instance, `{}`)
	if !slices.Equal(names, []string{"portal-v2"}) {
		t.Fatalf("listed %v", names)
	}
}

func TestKeycloakListClients_eachClient_reportsItsState(t *testing.T) {
	t.Parallel()
	authz, rotating := kcClient(kcUUID(2), "portal-authz"), kcClient(kcUUID(3), "portal-rotating")
	authz.AuthorizationServicesEnabled, rotating.Rotating = true, true
	remote := &fakeKeycloak{clients: map[string]KeycloakClient{
		kcUUID(1): kcClient(kcUUID(1), "portal-ok"), kcUUID(2): authz, kcUUID(3): rotating,
	}}
	out, _ := kcListed(t, remote, validKeycloakInstance(), `{}`)
	states := map[string]any{}
	for _, entry := range out["clients"].([]any) {
		client := entry.(map[string]any)
		states[client["clientId"].(string)] = client["state"]
	}
	want := map[string]any{"portal-ok": "present", "portal-authz": "unsupported", "portal-rotating": "unsupported"}
	if fmt.Sprint(states) != fmt.Sprint(want) {
		t.Fatalf("states = %v, want %v", states, want)
	}
}

// clientIdPrefix is the only prefix searched, and it must sit inside the
// configured reach.
func TestKeycloakListClients_clientIDPrefix_narrowsToItAlone(t *testing.T) {
	t.Parallel()
	remote := &fakeKeycloak{clients: map[string]KeycloakClient{
		kcUUID(1): kcClient(kcUUID(1), "portal"),
		kcUUID(2): kcClient(kcUUID(2), "portal-v2"),
		kcUUID(3): kcClient(kcUUID(3), "billing-api"),
	}}
	// Keycloak's wildcard search may answer a client in reach that is not
	// under the narrower prefix: it is not listed.
	remote.noise = []KeycloakClient{kcClient(kcUUID(4), "portal_x")}
	_, names := kcListed(t, remote, validKeycloakInstance(), `{"clientIdPrefix":"portal-"}`)
	if !slices.Equal(names, []string{"portal-v2"}) || !slices.Equal(remote.searches, []string{"portal-"}) {
		t.Fatalf("listed %v, searches %v", names, remote.searches)
	}
}

func TestKeycloakListClients_clientIDPrefixOutsideTheReach_refused(t *testing.T) {
	t.Parallel()
	for _, prefix := range []string{"bill", "x", "Portal"} {
		remote := &fakeKeycloak{}
		layer := kcLayer(t, remote)
		result, err := layer.Invoke(t.Context(), kcCall("list_clients", fmt.Sprintf(`{"clientIdPrefix":%q}`, prefix)))
		if err != nil {
			t.Fatalf("Invoke: %v", err)
		}
		kcRefusedBy(t, layer, remote, result, keycloakOutOfReach)
	}
}

func TestKeycloakListClients_unknownArguments_refused(t *testing.T) {
	t.Parallel()
	remote := &fakeKeycloak{}
	result, _ := kcLayer(t, remote).Invoke(t.Context(), kcCall("list_clients", `{"realm":"master"}`))
	if result.ErrorCode != CodeConnectorBadArguments || remote.calls() != 0 {
		t.Fatalf("result = %+v, calls = %d", result, remote.calls())
	}
}

func TestKeycloakListClients_noPrefixes_listsNothingWithoutTheNetwork(t *testing.T) {
	t.Parallel()
	instance := validKeycloakInstance()
	instance.Keycloak.ClientPrefixes = nil
	remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: kcPortal()}}
	_, names := kcListed(t, remote, instance, `{}`)
	if len(names) != 0 || remote.calls() != 0 {
		t.Fatalf("listed %v with %d calls", names, remote.calls())
	}
}

func kcMany(n int) map[string]KeycloakClient {
	clients := make(map[string]KeycloakClient, n)
	for i := range n {
		clients[kcUUID(i)] = kcClient(kcUUID(i), fmt.Sprintf("portal-%03d", i))
	}
	return clients
}

// A few hundred clients are read across pages; the answer holds the first
// 100 by clientId and says it is truncated.
func TestKeycloakListClients_moreThanTheAnswerHolds_truncatedAfterReadingEveryPage(t *testing.T) {
	t.Parallel()
	instance := validKeycloakInstance()
	instance.Keycloak.ClientPrefixes = []string{"portal"}
	remote := &fakeKeycloak{clients: kcMany(250)}
	out, names := kcListed(t, remote, instance, `{}`)
	if len(names) != maxKeycloakListed || names[0] != "portal-000" || names[99] != "portal-099" {
		t.Fatalf("listed %d, first %q", len(names), names[0])
	}
	if out["truncated"] != true || len(remote.searches) != 3 {
		t.Fatalf("truncated = %v, searches = %d", out["truncated"], len(remote.searches))
	}
}

// The pages a prefix may read are bounded, and hitting the bound is said.
func TestKeycloakListClients_pageBound_stopsAndSaysTruncated(t *testing.T) {
	t.Parallel()
	instance := validKeycloakInstance()
	instance.Keycloak.ClientPrefixes = []string{"portal"}
	remote := &fakeKeycloak{clients: kcMany(keycloakPageSize*maxKeycloakPages + 1)}
	out, _ := kcListed(t, remote, instance, `{}`)
	if len(remote.searches) != maxKeycloakPages || out["truncated"] != true {
		t.Fatalf("searches = %d, truncated = %v", len(remote.searches), out["truncated"])
	}
}

// The page bound can stop a search whose pages hold mostly names out of
// reach: what was not read may hold more, so the answer says truncated even
// with one client listed.
func TestKeycloakListClients_pageBoundOnNoise_saysTruncated(t *testing.T) {
	t.Parallel()
	instance := validKeycloakInstance()
	instance.Keycloak.ClientPrefixes = []string{"portal"}
	noise := make([]KeycloakClient, keycloakPageSize*maxKeycloakPages)
	for i := range noise {
		noise[i] = kcClient(kcUUID(1000+i), fmt.Sprintf("x-portal-%03d", i))
	}
	remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcUUID(1): kcClient(kcUUID(1), "portal")}, noise: noise}
	out, names := kcListed(t, remote, instance, `{}`)
	if !slices.Equal(names, []string{"portal"}) || out["truncated"] != true {
		t.Fatalf("listed %v, truncated %v", names, out["truncated"])
	}
}

// Keycloak's internal ids are opaque and case-sensitive: an import can set
// one, and two that differ only in case are two clients. Both are listed.
func TestKeycloakListClients_idsDifferingOnlyInCase_areTwoClients(t *testing.T) {
	t.Parallel()
	remote := &fakeKeycloak{clients: map[string]KeycloakClient{
		"Tenant-A": kcClient("Tenant-A", "portal-a"),
		"tenant-a": kcClient("tenant-a", "portal-b"),
	}}
	out, names := kcListed(t, remote, validKeycloakInstance(), `{}`)
	if want := []string{"portal-a", "portal-b"}; !slices.Equal(names, want) || out["truncated"] != false {
		t.Fatalf("listed %v (truncated %v), want %v", names, out["truncated"], want)
	}
}

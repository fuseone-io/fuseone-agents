package connectortools

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
)

/*
The contract suite runs the HTTP client against real Keycloak servers: we do
not own Keycloak, and NT-021 rests on behaviour only a real server shows.

TEST_KEYCLOAK_URLS is a comma-separated list of server roots, context path
included (CI runs 17.0.1 under /auth and 26.8.3 at the root, so both shapes are
covered). Each server needs a master-realm administrator, admin/admin unless
TEST_KEYCLOAK_ADMIN and TEST_KEYCLOAK_ADMIN_PASSWORD say otherwise. Unset, the
suite skips; REQUIRE_KEYCLOAK=1 turns the skip into a failure, so CI cannot
pass by not running it.
*/
func keycloakServers(t *testing.T) []string {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv("TEST_KEYCLOAK_URLS"))
	if raw == "" {
		if os.Getenv("REQUIRE_KEYCLOAK") != "" {
			t.Fatal("REQUIRE_KEYCLOAK is set and TEST_KEYCLOAK_URLS is not")
		}
		t.Skip("TEST_KEYCLOAK_URLS unset: no Keycloak to run the contract against")
	}
	var out []string
	for _, base := range strings.Split(raw, ",") {
		if base = strings.TrimRight(strings.TrimSpace(base), "/"); base != "" {
			out = append(out, base)
		}
	}
	return out
}

// kcAdmin is test-only provisioning through the master administrator. The
// connector itself never holds these credentials.
type kcAdmin struct {
	t     *testing.T
	base  string
	realm string
	token string
}

func newKCAdmin(t *testing.T, base string) *kcAdmin {
	t.Helper()
	user, password := os.Getenv("TEST_KEYCLOAK_ADMIN"), os.Getenv("TEST_KEYCLOAK_ADMIN_PASSWORD")
	if user == "" {
		user, password = "admin", "admin"
	}
	form := url.Values{"grant_type": {"password"}, "client_id": {"admin-cli"},
		"username": {user}, "password": {password}}
	resp, err := http.PostForm(base+"/realms/master/protocol/openid-connect/token", form)
	if err != nil {
		t.Fatalf("admin token: %v", err)
	}
	defer resp.Body.Close()
	var decoded struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil || decoded.AccessToken == "" {
		t.Fatalf("admin token: status %d", resp.StatusCode)
	}
	suffix := make([]byte, 4)
	_, _ = rand.Read(suffix)
	admin := &kcAdmin{t: t, base: base, realm: "contract-" + hex.EncodeToString(suffix), token: decoded.AccessToken}
	admin.call(http.MethodPost, "/admin/realms", map[string]any{"realm": admin.realm, "enabled": true}, nil)
	t.Cleanup(func() { admin.send(http.MethodDelete, "/admin/realms/"+admin.realm) })
	return admin
}

// send is a request whose outcome the caller does not judge: cleanup.
func (a *kcAdmin) send(method, path string) {
	req, _ := http.NewRequest(method, a.base+path, nil)
	req.Header.Set("Authorization", "Bearer "+a.token)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
	}
}

func (a *kcAdmin) call(method, path string, body, out any) {
	a.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, a.base+path, reader)
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(resp.Body)
		a.t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, raw)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			a.t.Fatalf("%s %s: decode: %v", method, path, err)
		}
	}
}

func (a *kcAdmin) realmPath(rest string) string { return "/admin/realms/" + a.realm + rest }

// createClient creates a client and answers its internal id.
func (a *kcAdmin) createClient(rep map[string]any) string {
	a.t.Helper()
	a.call(http.MethodPost, a.realmPath("/clients"), rep, nil)
	return a.createdID(rep["clientId"].(string))
}

// connector creates the connector's own client with the realm-management
// roles named, set up the way the manual tells an operator to set it up, and
// answers its config and secret.
func (a *kcAdmin) connector(roles ...string) (KeycloakConfig, SecretValue) {
	a.t.Helper()
	cfg, secret := a.bareConnector(roles...)
	if scope, ok := a.adminAPIScope(); ok {
		id := a.createdID(cfg.ClientID)
		a.call(http.MethodPut, a.realmPath("/clients/"+id+"/default-client-scopes/"+scope), nil, nil)
	}
	return cfg, secret
}

// adminAPIScope answers the id of the realm's kc-admin-api client scope.
// Keycloak versions that have it refuse admin API tokens whose audience does
// not name the realm's admin API, and only that scope adds the audience;
// versions without it do not check.
func (a *kcAdmin) adminAPIScope() (string, bool) {
	a.t.Helper()
	var scopes []map[string]any
	a.call(http.MethodGet, a.realmPath("/client-scopes"), nil, &scopes)
	for _, scope := range scopes {
		if scope["name"] == "kc-admin-api" {
			return scope["id"].(string), true
		}
	}
	return "", false
}

func (a *kcAdmin) createdID(clientID string) string {
	a.t.Helper()
	var found []map[string]any
	a.call(http.MethodGet, a.realmPath("/clients?clientId="+url.QueryEscape(clientID)), nil, &found)
	if len(found) != 1 {
		a.t.Fatalf("client %s: found %d", clientID, len(found))
	}
	return found[0]["id"].(string)
}

// bareConnector is the connector's client with its roles and nothing else.
func (a *kcAdmin) bareConnector(roles ...string) (KeycloakConfig, SecretValue) {
	a.t.Helper()
	// Keycloak 17 creates a confidential client without a secret when the
	// representation names none, so the secret is chosen here.
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	secret := hex.EncodeToString(raw)
	id := a.createClient(map[string]any{
		"clientId": "fuseone-agent", "publicClient": false, "serviceAccountsEnabled": true,
		"standardFlowEnabled": false, "secret": secret,
	})
	var user map[string]any
	a.call(http.MethodGet, a.realmPath("/clients/"+id+"/service-account-user"), nil, &user)
	var management []map[string]any
	a.call(http.MethodGet, a.realmPath("/clients?clientId=realm-management"), nil, &management)
	mgmtID := management[0]["id"].(string)
	var grant []map[string]any
	for _, role := range roles {
		var rep map[string]any
		a.call(http.MethodGet, a.realmPath("/clients/"+mgmtID+"/roles/"+role), nil, &rep)
		grant = append(grant, rep)
	}
	if len(grant) > 0 {
		a.call(http.MethodPost, a.realmPath(fmt.Sprintf("/users/%s/role-mappings/clients/%s", user["id"], mgmtID)), grant, nil)
	}
	return KeycloakConfig{BaseURL: a.base, Realm: a.realm, ClientID: "fuseone-agent"},
		SecretValue{value: secret}
}

func TestKeycloakContract_readsAManagedClientWithTheConnectorsOwnCredentials(t *testing.T) {
	t.Parallel()
	for _, base := range keycloakServers(t) {
		t.Run(base, func(t *testing.T) {
			t.Parallel()
			admin := newKCAdmin(t, base)
			cfg, secret := admin.connector("view-clients")
			portal := admin.createClient(map[string]any{
				"clientId": "portal", "name": "Portal", "publicClient": false, "serviceAccountsEnabled": true,
			})
			client := NewHTTPKeycloakClient(nil)
			access, err := client.Token(t.Context(), cfg, secret)
			if err != nil {
				t.Fatalf("Token: %v", err)
			}
			got, err := client.Client(t.Context(), cfg, access, portal)
			if err != nil {
				t.Fatalf("Client: %v", err)
			}
			if got.ID != portal || got.ClientID != "portal" || got.Name != "Portal" ||
				!got.Enabled || !got.ServiceAccountsEnabled || got.AuthorizationServicesEnabled || got.Rotating {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

// The support checks read what Keycloak actually returns: authorization and
// rotation must be visible in the admin read, or the guards built on them in
// delivery 2 would see nothing (NT-021, "Versions and contract tests").
func TestKeycloakContract_authorizationAndRotation_visibleInTheRead(t *testing.T) {
	t.Parallel()
	for _, base := range keycloakServers(t) {
		t.Run(base, func(t *testing.T) {
			t.Parallel()
			admin := newKCAdmin(t, base)
			cfg, secret := admin.connector("view-clients")
			authz := admin.createClient(map[string]any{
				"clientId": "with-authz", "publicClient": false, "serviceAccountsEnabled": true,
				"authorizationServicesEnabled": true,
			})
			rotating := admin.createClient(map[string]any{
				"clientId": "rotating", "publicClient": false,
				"attributes": map[string]any{"client.secret.rotated": "old-secret", "client.secret.rotated.creation.time": "1765000000"},
			})
			client := NewHTTPKeycloakClient(nil)
			access, err := client.Token(t.Context(), cfg, secret)
			if err != nil {
				t.Fatalf("Token: %v", err)
			}
			if got, err := client.Client(t.Context(), cfg, access, authz); err != nil || !got.AuthorizationServicesEnabled {
				t.Fatalf("authz client: %+v %v", got, err)
			}
			if got, err := client.Client(t.Context(), cfg, access, rotating); err != nil || !got.Rotating {
				t.Fatalf("rotating client: %+v %v", got, err)
			}
		})
	}
}

func TestKeycloakContract_wrongSecret_isAnAuthRefusal(t *testing.T) {
	t.Parallel()
	for _, base := range keycloakServers(t) {
		t.Run(base, func(t *testing.T) {
			t.Parallel()
			admin := newKCAdmin(t, base)
			cfg, _ := admin.connector("view-clients")
			_, err := NewHTTPKeycloakClient(nil).Token(t.Context(), cfg, SecretValue{value: "wrong"})
			var remote keycloakRemoteError
			if !asKeycloakRemote(err, &remote) || (remote.status != 400 && remote.status != 401) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestKeycloakContract_missingClient_isMissing(t *testing.T) {
	t.Parallel()
	for _, base := range keycloakServers(t) {
		t.Run(base, func(t *testing.T) {
			t.Parallel()
			admin := newKCAdmin(t, base)
			cfg, secret := admin.connector("view-clients")
			client := NewHTTPKeycloakClient(nil)
			access, err := client.Token(t.Context(), cfg, secret)
			if err != nil {
				t.Fatalf("Token: %v", err)
			}
			if _, err := client.Client(t.Context(), cfg, access, kcPortalID); !errors.Is(err, errKeycloakClientMissing) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

// Without view-clients the read is refused by Keycloak, not quietly empty.
func TestKeycloakContract_noViewRole_isRefused(t *testing.T) {
	t.Parallel()
	for _, base := range keycloakServers(t) {
		t.Run(base, func(t *testing.T) {
			t.Parallel()
			admin := newKCAdmin(t, base)
			cfg, secret := admin.connector()
			portal := admin.createClient(map[string]any{"clientId": "portal"})
			client := NewHTTPKeycloakClient(nil)
			access, err := client.Token(t.Context(), cfg, secret)
			if err != nil {
				t.Fatalf("Token: %v", err)
			}
			_, err = client.Client(t.Context(), cfg, access, portal)
			var remote keycloakRemoteError
			if !asKeycloakRemote(err, &remote) || remote.status != http.StatusForbidden {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

// Where the realm has the kc-admin-api scope, the connector's client needs it:
// the manual's setup step, proven against the server rather than asserted.
func TestKeycloakContract_withoutTheAdminAPIScope_isUnauthorizedWhereTheRealmHasIt(t *testing.T) {
	t.Parallel()
	for _, base := range keycloakServers(t) {
		t.Run(base, func(t *testing.T) {
			t.Parallel()
			admin := newKCAdmin(t, base)
			if _, ok := admin.adminAPIScope(); !ok {
				t.Skip("this version has no kc-admin-api scope and checks no audience")
			}
			cfg, secret := admin.bareConnector("view-clients")
			portal := admin.createClient(map[string]any{"clientId": "portal"})
			client := NewHTTPKeycloakClient(nil)
			access, err := client.Token(t.Context(), cfg, secret)
			if err != nil {
				t.Fatalf("Token: %v", err)
			}
			_, err = client.Client(t.Context(), cfg, access, portal)
			var remote keycloakRemoteError
			if !asKeycloakRemote(err, &remote) || remote.status != http.StatusUnauthorized {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func asKeycloakRemote(err error, target *keycloakRemoteError) bool {
	return errors.As(err, target)
}

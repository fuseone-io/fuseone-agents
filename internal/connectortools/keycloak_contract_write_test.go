package connectortools

import (
	"maps"
	"net/http"
	"reflect"
	"testing"

	"github.com/fuseone/agents/internal/engine"
)

// kcSnapshot is everything a toggle must leave alone, read through the
// master administrator: the representation without enabled, the secret, the
// service account user and its role mappings, mappers and client scopes.
type kcSnapshot struct {
	rep            map[string]any
	secret         map[string]any
	serviceUser    map[string]any
	serviceRoles   map[string]any
	mappers        []map[string]any
	defaultScopes  []map[string]any
	optionalScopes []map[string]any
}

func (a *kcAdmin) snapshot(id string, confidential, serviceAccount bool) (kcSnapshot, bool) {
	a.t.Helper()
	var s kcSnapshot
	path := a.realmPath("/clients/" + id)
	a.call(http.MethodGet, path, nil, &s.rep)
	enabled, _ := s.rep["enabled"].(bool)
	delete(s.rep, "enabled")
	if confidential {
		a.call(http.MethodGet, path+"/client-secret", nil, &s.secret)
	}
	if serviceAccount {
		a.call(http.MethodGet, path+"/service-account-user", nil, &s.serviceUser)
		a.call(http.MethodGet, a.realmPath("/users/"+s.serviceUser["id"].(string)+"/role-mappings"), nil, &s.serviceRoles)
	}
	a.call(http.MethodGet, path+"/protocol-mappers/models", nil, &s.mappers)
	a.call(http.MethodGet, path+"/default-client-scopes", nil, &s.defaultScopes)
	a.call(http.MethodGet, path+"/optional-client-scopes", nil, &s.optionalScopes)
	return s, enabled
}

// grantServiceRole gives the client's service account one realm role, so a
// lost mapping would show.
func (a *kcAdmin) grantServiceRole(id string) {
	a.t.Helper()
	a.call(http.MethodPost, a.realmPath("/roles"), map[string]any{"name": "contract-role"}, nil)
	var role, user map[string]any
	a.call(http.MethodGet, a.realmPath("/roles/contract-role"), nil, &role)
	a.call(http.MethodGet, a.realmPath("/clients/"+id+"/service-account-user"), nil, &user)
	a.call(http.MethodPost, a.realmPath("/users/"+user["id"].(string)+"/role-mappings/realm"), []map[string]any{role}, nil)
}

func kcContractLayer(t *testing.T, cfg KeycloakConfig, secret SecretValue) *Layer {
	t.Helper()
	instance := Instance{Connector: "keycloak", Name: "sso", Enabled: true, Token: secret.value, Keycloak: cfg}
	layer := New(nil, nil, engine.NewMemoryContent(), nil).WithKeycloak(NewKeycloakClients(NewHTTPKeycloakClient(nil)))
	if err := layer.SetInstances([]Instance{instance}); err != nil {
		t.Fatalf("SetInstances: %v", err)
	}
	return layer
}

var kcMapper = map[string]any{
	"name": "contract-audience", "protocol": "openid-connect", "protocolMapper": "oidc-audience-mapper",
	"config": map[string]any{"included.custom.audience": "contract", "access.token.claim": "true"},
}

// A disable and then an enable through the connector leave every client kind
// exactly as it was, but for enabled (NT-021, "Versions and contract tests").
func TestKeycloakContract_disableThenEnable_changesOnlyEnabled(t *testing.T) {
	t.Parallel()
	kinds := map[string]struct {
		rep                          map[string]any
		confidential, serviceAccount bool
	}{
		"confidential with a service account": {map[string]any{"publicClient": false, "serviceAccountsEnabled": true,
			"secret": "contract-client-secret", "protocolMappers": []any{kcMapper}}, true, true},
		"public":      {map[string]any{"publicClient": true, "protocolMappers": []any{kcMapper}}, false, false},
		"bearer-only": {map[string]any{"publicClient": false, "bearerOnly": true}, false, false},
	}
	for _, base := range keycloakServers(t) {
		for name, kind := range kinds {
			t.Run(base+"/"+name, func(t *testing.T) {
				t.Parallel()
				admin := newKCAdmin(t, base)
				cfg, secret := admin.connector("view-clients", "manage-clients")
				rep := maps.Clone(kind.rep)
				rep["clientId"] = "portal"
				id := admin.createClient(rep)
				if kind.serviceAccount {
					admin.grantServiceRole(id)
				}
				cfg.ManagedClients = []KeycloakManagedClient{{ID: id, ClientID: "portal"}}
				layer := kcContractLayer(t, cfg, secret)
				before, _ := admin.snapshot(id, kind.confidential, kind.serviceAccount)

				for _, step := range []struct {
					op      string
					enabled bool
				}{{"disable_client", false}, {"enable_client", true}} {
					result, err := kcInvoke(t.Context(), layer, kcWrite(step.op, kcDisablePortal))
					if err != nil || result.Failed {
						t.Fatalf("%s: %+v %v", step.op, result, err)
					}
					after, enabled := admin.snapshot(id, kind.confidential, kind.serviceAccount)
					if enabled != step.enabled {
						t.Fatalf("after %s enabled = %v", step.op, enabled)
					}
					if !reflect.DeepEqual(before, after) {
						t.Fatalf("after %s something besides enabled moved:\nbefore %+v\nafter  %+v", step.op, before, after)
					}
				}
			})
		}
	}
}

// The clients the update would damage are refused before any write: the
// resource server and the rotation attributes are still there afterwards.
func TestKeycloakContract_authorizationAndRotation_refusedBeforeAnyWrite(t *testing.T) {
	t.Parallel()
	for _, base := range keycloakServers(t) {
		t.Run(base, func(t *testing.T) {
			t.Parallel()
			admin := newKCAdmin(t, base)
			cfg, secret := admin.connector("view-clients", "manage-clients")
			authz := admin.createClient(map[string]any{"clientId": "with-authz", "publicClient": false,
				"serviceAccountsEnabled": true, "authorizationServicesEnabled": true})
			rotating := admin.createClient(map[string]any{"clientId": "rotating", "publicClient": false,
				"attributes": map[string]any{"client.secret.rotated": "old-secret", "client.secret.rotated.creation.time": "1765000000"}})
			cfg.ManagedClients = []KeycloakManagedClient{{ID: authz, ClientID: "with-authz"}, {ID: rotating, ClientID: "rotating"}}
			layer := kcContractLayer(t, cfg, secret)
			for id, clientID := range map[string]string{authz: "with-authz", rotating: "rotating"} {
				before, _ := admin.snapshot(id, true, id == authz)
				result, err := kcInvoke(t.Context(), layer, kcWrite("disable_client", `{"clientId":"`+clientID+`","reason":"r"}`))
				if err != nil || result.ErrorCode != CodeConnectorGuardRefused {
					t.Fatalf("%s: %+v %v", clientID, result, err)
				}
				after, enabled := admin.snapshot(id, true, id == authz)
				if !enabled || !reflect.DeepEqual(before, after) {
					t.Fatalf("%s moved although refused", clientID)
				}
			}
			admin.call(http.MethodGet, admin.realmPath("/clients/"+authz+"/authz/resource-server"), nil, nil)
		})
	}
}

// Without manage-clients the write is Keycloak's refusal, definitive: the
// connector does not retry and reports the credential.
func TestKeycloakContract_noManageRole_writeRefusedByKeycloak(t *testing.T) {
	t.Parallel()
	for _, base := range keycloakServers(t) {
		t.Run(base, func(t *testing.T) {
			t.Parallel()
			admin := newKCAdmin(t, base)
			cfg, secret := admin.connector("view-clients")
			id := admin.createClient(map[string]any{"clientId": "portal", "publicClient": true})
			cfg.ManagedClients = []KeycloakManagedClient{{ID: id, ClientID: "portal"}}
			result, err := kcInvoke(t.Context(), kcContractLayer(t, cfg, secret), kcWrite("disable_client", kcDisablePortal))
			if err != nil || result.ErrorCode != CodeConnectorUpstreamAuth {
				t.Fatalf("result = %+v, err = %v", result, err)
			}
			if _, enabled := admin.snapshot(id, false, false); !enabled {
				t.Fatal("the client was disabled without manage-clients")
			}
		})
	}
}

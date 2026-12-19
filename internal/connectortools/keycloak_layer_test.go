package connectortools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

func kcLayer(t *testing.T, remote *fakeKeycloak) *Layer {
	t.Helper()
	return kcLayerWith(t, remote, validKeycloakInstance())
}

func kcLayerWith(t *testing.T, remote *fakeKeycloak, instance Instance) *Layer {
	t.Helper()
	layer := New(nil, nil, engine.NewMemoryContent(), nil).WithKeycloak(NewKeycloakClients(remote))
	if err := layer.SetInstances([]Instance{instance}); err != nil {
		t.Fatalf("SetInstances: %v", err)
	}
	return layer
}

func kcPortal() KeycloakClient {
	return KeycloakClient{ID: kcPortalID, ClientID: "portal", Name: "Portal", Enabled: true, ServiceAccountsEnabled: true}
}

func kcCall(op, args string) engine.Call {
	return engine.Call{Tool: domain.ToolID("keycloak.sso." + op), RunID: "run-1", Seq: 3, Args: []byte(args)}
}

func kcDecode(t *testing.T, layer *Layer, result engine.ToolResult) map[string]any {
	t.Helper()
	raw, err := layer.content.Get(t.Context(), result.ResultRef)
	if err != nil {
		t.Fatalf("content: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return out
}

func kcResult(t *testing.T, layer *Layer, result engine.ToolResult) map[string]any {
	t.Helper()
	if result.Failed {
		t.Fatalf("result failed: %s", result.ErrorCode)
	}
	return kcDecode(t, layer, result)
}

// kcRefusedBy asserts a guard refusal that names its rule and touched
// nothing on the network.
func kcRefusedBy(t *testing.T, layer *Layer, remote *fakeKeycloak, result engine.ToolResult, rule string) {
	t.Helper()
	if !result.Failed || result.ErrorCode != CodeConnectorGuardRefused {
		t.Fatalf("result = %+v, want a guard refusal", result)
	}
	if got := kcDecode(t, layer, result)["refused"]; got != rule {
		t.Fatalf("refused = %v, want %s", got, rule)
	}
	if remote.calls() != 0 {
		t.Fatalf("%d network calls before the refusal", remote.calls())
	}
}

// The worker resolves the name it was given, with the sealed secret, and
// reads nothing else.
func TestKeycloakGetClient_inReach_resolvesByExactClientIDWithTheSealedSecret(t *testing.T) {
	t.Parallel()
	remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: kcPortal()}}
	layer := kcLayer(t, remote)
	result, err := layer.Invoke(t.Context(), kcCall("get_client", `{"clientId":"portal"}`))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	out := kcResult(t, layer, result)
	if len(remote.lookups) != 1 || remote.lookups[0] != "portal" || len(remote.searches) != 0 {
		t.Fatalf("lookups = %v, searches = %v", remote.lookups, remote.searches)
	}
	if len(remote.secrets) != 1 || remote.secrets[0] != "CANARY-secret" {
		t.Fatalf("token asked with %v", remote.secrets)
	}
	client, _ := out["client"].(map[string]any)
	if client["state"] != "present" || client["enabled"] != true || client["id"] != kcPortalID ||
		client["name"] != "Portal" {
		t.Fatalf("client = %v", client)
	}
	if !result.Labels.Has(domain.LabelUntrusted) {
		t.Fatal("a client read from Keycloak came back without the untrusted label")
	}
}

func TestKeycloakGetClient_notInTheRealm_isNotFound(t *testing.T) {
	t.Parallel()
	remote := &fakeKeycloak{clients: map[string]KeycloakClient{}}
	result, _ := kcLayer(t, remote).Invoke(t.Context(), kcCall("get_client", `{"clientId":"portal"}`))
	if result.ErrorCode != CodeConnectorUpstreamNotFound {
		t.Fatalf("result = %+v", result)
	}
}

// Each rule refuses before the network and says which rule it was. Every
// case is a value a weaker rule would let through.
func TestKeycloakGetClient_outOfReach_refusedNamingTheRule(t *testing.T) {
	t.Parallel()
	instance := validKeycloakInstance()
	instance.Keycloak.ClientPrefixes = append(instance.Keycloak.ClientPrefixes, "a", "fuse")
	cases := map[string]string{
		"zeta-portal":   keycloakOutOfReach,
		"Portal":        keycloakOutOfReach,
		"billing":       keycloakOutOfReach,
		kcPortalID:      keycloakOutOfReach,
		"billing-core":  keycloakExcluded,
		"account":       keycloakBuiltIn,
		"admin-cli":     keycloakBuiltIn,
		"fuseone-agent": keycloakBuiltIn,
	}
	for clientID, rule := range cases {
		t.Run(clientID, func(t *testing.T) {
			t.Parallel()
			remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: kcPortal()}}
			layer := kcLayerWith(t, remote, instance)
			result, err := layer.Invoke(t.Context(), kcCall("get_client", fmt.Sprintf(`{"clientId":%q}`, clientID)))
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			kcRefusedBy(t, layer, remote, result, rule)
		})
	}
}

// Under a reach the argument itself reaches Keycloak's URL, so every name
// the agent sends is held to the clientId rule before the token is asked.
func TestKeycloakInvoke_badNames_refusedBeforeTheToken(t *testing.T) {
	t.Parallel()
	long := `"portal` + strings.Repeat("x", maxKeycloakNameChars) + `"`
	names := map[string]string{
		"control character": `"portal\u0000x"`,
		"newline":           `"portal\nx"`,
		"space around":      `" portal"`,
		"trailing space":    `"portal "`,
		"past the limit":    long,
		"empty":             `""`,
	}
	ops := map[string]string{
		"get_client":     `{"clientId":%s}`,
		"disable_client": `{"clientId":%s,"reason":"r"}`,
		"enable_client":  `{"clientId":%s,"reason":"r"}`,
		"list_clients":   `{"clientIdPrefix":%s}`,
	}
	for op, shape := range ops {
		for name, value := range names {
			t.Run(op+"/"+name, func(t *testing.T) {
				t.Parallel()
				remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: kcPortal()}}
				call := kcCall(op, fmt.Sprintf(shape, value))
				call.DecidedBy = "usr_ana"
				result, err := kcLayer(t, remote).Invoke(t.Context(), call)
				if err != nil {
					t.Fatalf("Invoke: %v", err)
				}
				if result.ErrorCode != CodeConnectorBadArguments || remote.calls() != 0 {
					t.Fatalf("result = %+v, calls = %d", result, remote.calls())
				}
			})
		}
	}
}

func TestKeycloakGetClient_malformedArguments_refusedBeforeTheNetwork(t *testing.T) {
	t.Parallel()
	for name, args := range map[string]string{
		"no client id":  `{}`,
		"unknown field": `{"clientId":"portal","realm":"master"}`,
		"trailing data": `{"clientId":"portal"}{}`,
	} {
		remote := &fakeKeycloak{}
		result, _ := kcLayer(t, remote).Invoke(t.Context(), kcCall("get_client", args))
		if result.ErrorCode != CodeConnectorBadArguments || remote.calls() != 0 {
			t.Fatalf("%s: result = %+v, calls = %d", name, result, remote.calls())
		}
	}
}

func TestKeycloakInvoke_remoteFailures_mapToAClassNeverTheBody(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		token, client error
		code          string
	}{
		"token refused":    {keycloakRemoteError{status: 401}, nil, CodeConnectorUpstreamAuth},
		"bad request":      {keycloakRemoteError{status: 400}, nil, CodeConnectorUpstreamAuth},
		"read forbidden":   {nil, keycloakRemoteError{status: 403}, CodeConnectorUpstreamAuth},
		"realm not found":  {keycloakRemoteError{status: 404}, nil, CodeConnectorUpstreamNotFound},
		"server error":     {nil, keycloakRemoteError{status: 503}, CodeConnectorUpstreamFailed},
		"network":          {nil, errors.New("connector: Keycloak request failed"), CodeConnectorUpstreamFailed},
		"ambiguous lookup": {nil, errKeycloakAmbiguousLookup, CodeConnectorUpstreamFailed},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			remote := &fakeKeycloak{tokenErr: c.token, clientErr: c.client}
			result, err := kcLayer(t, remote).Invoke(t.Context(), kcCall("get_client", `{"clientId":"portal"}`))
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if result.ErrorCode != c.code {
				t.Fatalf("code = %s, want %s", result.ErrorCode, c.code)
			}
		})
	}
}

func TestKeycloakInvoke_cancelled_isAnErrorNotARecordedFailure(t *testing.T) {
	t.Parallel()
	remote := &fakeKeycloak{tokenErr: context.Canceled}
	if _, err := kcLayer(t, remote).Invoke(t.Context(), kcCall("get_client", `{"clientId":"portal"}`)); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestKeycloakInvoke_noRuntime_unavailable(t *testing.T) {
	t.Parallel()
	layer := New(nil, nil, engine.NewMemoryContent(), nil)
	if err := layer.SetInstances([]Instance{validKeycloakInstance()}); err != nil {
		t.Fatalf("SetInstances: %v", err)
	}
	result, _ := layer.Invoke(t.Context(), kcCall("get_client", `{"clientId":"portal"}`))
	if result.ErrorCode != CodeConnectorUnavailable {
		t.Fatalf("result = %+v", result)
	}
}

// The model is told which names are in reach, so it can say what is out of
// it; the realm and address stay out of what it reads.
func TestKeycloakSchema_describesThePrefixes(t *testing.T) {
	t.Parallel()
	layer := kcLayer(t, &fakeKeycloak{})
	_, description, schema, ok := layer.Schema("keycloak.sso.get_client")
	if !ok || schema == nil {
		t.Fatal("get_client has no schema")
	}
	if !strings.Contains(description, `"portal"`) || !strings.Contains(description, `"billing-"`) {
		t.Fatalf("description = %q", description)
	}
	if strings.Contains(description, "sso.example") || strings.Contains(description, "customers") {
		t.Fatalf("description leaks the endpoint: %q", description)
	}
}

func TestKeycloakSchema_noPrefixes_saysNothingIsInReach(t *testing.T) {
	t.Parallel()
	instance := validKeycloakInstance()
	instance.Keycloak.ClientPrefixes = nil
	_, description, _, _ := kcLayerWith(t, &fakeKeycloak{}, instance).Schema("keycloak.sso.disable_client")
	if !strings.Contains(description, "no clients") {
		t.Fatalf("description = %q", description)
	}
}

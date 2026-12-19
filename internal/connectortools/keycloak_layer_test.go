package connectortools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

// fakeKeycloak answers by internal id and counts every network call, so a
// guard that must act before the network can be proven to. An update applies
// the way Keycloak 17 does: a false serviceAccountsEnabled removes the
// service account, so a body that did not echo the read is caught here too.
type fakeKeycloak struct {
	clients   map[string]KeycloakClient
	tokenErr  error
	clientErr error
	tokens    int
	reads     []string
	secrets   []string
	updates   []KeycloakUpdate
	// updateErr is what the update answers; landed says whether it applied
	// anyway, which is what makes an outcome ambiguous.
	updateErr error
	landed    bool
	// drift runs on the stored client after an update applies: a field the
	// mechanism must not touch, moved by the server.
	drift func(*KeycloakClient)
	// rereadErr answers every read made after an update.
	rereadErr error
}

func (f *fakeKeycloak) UpdateClient(
	_ context.Context, _ KeycloakConfig, access SecretValue, id string, update KeycloakUpdate,
) error {
	f.updates = append(f.updates, update)
	if access.value != "ACCESS" {
		return errors.New("no access token")
	}
	if f.updateErr != nil && !f.landed {
		return f.updateErr
	}
	client, ok := f.clients[id]
	if !ok {
		return keycloakRemoteError{status: 404}
	}
	client.Enabled = update.Enabled
	client.ServiceAccountsEnabled = update.ServiceAccountsEnabled
	if f.drift != nil {
		f.drift(&client)
	}
	f.clients[id] = client
	return f.updateErr
}

func (f *fakeKeycloak) Token(_ context.Context, _ KeycloakConfig, secret SecretValue) (SecretValue, error) {
	f.tokens++
	f.secrets = append(f.secrets, secret.value)
	if f.tokenErr != nil {
		return SecretValue{}, f.tokenErr
	}
	return SecretValue{value: "ACCESS"}, nil
}

func (f *fakeKeycloak) Client(_ context.Context, _ KeycloakConfig, access SecretValue, id string) (KeycloakClient, error) {
	f.reads = append(f.reads, id)
	if access.value != "ACCESS" {
		return KeycloakClient{}, errors.New("no access token")
	}
	if f.clientErr != nil {
		return KeycloakClient{}, f.clientErr
	}
	if f.rereadErr != nil && len(f.updates) > 0 {
		return KeycloakClient{}, f.rereadErr
	}
	client, ok := f.clients[id]
	if !ok {
		return KeycloakClient{}, errKeycloakClientMissing
	}
	return client, nil
}

func (f *fakeKeycloak) calls() int { return f.tokens + len(f.reads) + len(f.updates) }

func kcLayer(t *testing.T, remote *fakeKeycloak) *Layer {
	t.Helper()
	layer := New(nil, nil, engine.NewMemoryContent(), nil).WithKeycloak(NewKeycloakClients(remote))
	if err := layer.SetInstances([]Instance{validKeycloakInstance()}); err != nil {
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

func kcResult(t *testing.T, layer *Layer, result engine.ToolResult) map[string]any {
	t.Helper()
	if result.Failed {
		t.Fatalf("result failed: %s", result.ErrorCode)
	}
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

func TestKeycloakGetClient_managedClient_readsByInternalIDWithTheSealedSecret(t *testing.T) {
	t.Parallel()
	remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: kcPortal()}}
	layer := kcLayer(t, remote)
	result, err := layer.Invoke(t.Context(), kcCall("get_client", `{"clientId":"portal"}`))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	out := kcResult(t, layer, result)
	if len(remote.reads) != 1 || remote.reads[0] != kcPortalID {
		t.Fatalf("reads = %v, want the pinned internal id", remote.reads)
	}
	if len(remote.secrets) != 1 || remote.secrets[0] != "CANARY-secret" {
		t.Fatalf("token asked with %v", remote.secrets)
	}
	client, _ := out["client"].(map[string]any)
	if client["state"] != "present" || client["enabled"] != true || client["id"] != kcPortalID ||
		client["name"] != "Portal" {
		t.Fatalf("client = %v", client)
	}
	// Name and description are remote text: the taint check must keep
	// seeing them.
	if !result.Labels.Has(domain.LabelUntrusted) {
		t.Fatal("remote text came back without the untrusted label")
	}
}

// Every refusal below happens before any network call: the connector is not
// a way to browse the realm, and a built-in client is never even read.
func TestKeycloakGetClient_unmanagedOrBadArguments_refusedBeforeTheNetwork(t *testing.T) {
	t.Parallel()
	cases := map[string]struct{ args, code string }{
		"not managed":          {`{"clientId":"admin-portal"}`, CodeConnectorGuardRefused},
		"a built-in":           {`{"clientId":"admin-cli"}`, CodeConnectorGuardRefused},
		"the connector itself": {`{"clientId":"fuseone-agent"}`, CodeConnectorGuardRefused},
		"near match":           {`{"clientId":"Portal"}`, CodeConnectorGuardRefused},
		"internal id instead":  {`{"clientId":"` + kcPortalID + `"}`, CodeConnectorGuardRefused},
		"no client id":         {`{}`, CodeConnectorBadArguments},
		"unknown field":        {`{"clientId":"portal","realm":"master"}`, CodeConnectorBadArguments},
		"trailing data":        {`{"clientId":"portal"}{}`, CodeConnectorBadArguments},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: kcPortal()}}
			result, err := kcLayer(t, remote).Invoke(t.Context(), kcCall("get_client", c.args))
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if !result.Failed || result.ErrorCode != c.code {
				t.Fatalf("result = %+v, want %s", result, c.code)
			}
			if remote.calls() != 0 {
				t.Fatalf("%d network calls before the refusal", remote.calls())
			}
		})
	}
}

// A built-in that reached a stored list some other way — a list older than
// the rule — is still refused at call time.
func TestKeycloakGetClient_builtInInAStoredList_refusedAtCallTime(t *testing.T) {
	t.Parallel()
	remote := &fakeKeycloak{}
	instance := validKeycloakInstance()
	instance.Keycloak.ManagedClients[0].ClientID = "realm-management"
	layer := New(nil, nil, engine.NewMemoryContent(), nil).WithKeycloak(NewKeycloakClients(remote))
	if err := layer.SetInstances([]Instance{instance}); err != nil {
		t.Fatalf("SetInstances: %v", err)
	}
	result, _ := layer.Invoke(t.Context(), kcCall("get_client", `{"clientId":"realm-management"}`))
	if result.ErrorCode != CodeConnectorGuardRefused || remote.calls() != 0 {
		t.Fatalf("result = %+v, calls = %d", result, remote.calls())
	}
}

func TestKeycloakListClients_eachManagedEntry_reportsItsState(t *testing.T) {
	t.Parallel()
	renamed := KeycloakClient{ID: kcBillingID, ClientID: "billing-v2", Enabled: true}
	cases := map[string]struct {
		billing *KeycloakClient
		state   string
	}{
		"present":                 {&KeycloakClient{ID: kcBillingID, ClientID: "billing-api", Enabled: false}, "present"},
		"missing":                 {nil, "missing"},
		"renamed":                 {&renamed, "renamed"},
		"authorization services":  {&KeycloakClient{ID: kcBillingID, ClientID: "billing-api", AuthorizationServicesEnabled: true}, "unsupported"},
		"secret rotation running": {&KeycloakClient{ID: kcBillingID, ClientID: "billing-api", Rotating: true}, "unsupported"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			clients := map[string]KeycloakClient{kcPortalID: kcPortal()}
			if c.billing != nil {
				clients[kcBillingID] = *c.billing
			}
			remote := &fakeKeycloak{clients: clients}
			layer := kcLayer(t, remote)
			result, err := layer.Invoke(t.Context(), kcCall("list_clients", `{}`))
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			listed, _ := kcResult(t, layer, result)["clients"].([]any)
			if len(listed) != 2 || remote.tokens != 1 {
				t.Fatalf("listed = %v, tokens = %d", listed, remote.tokens)
			}
			first, second := listed[0].(map[string]any), listed[1].(map[string]any)
			if first["clientId"] != "portal" || first["state"] != "present" {
				t.Fatalf("first = %v", first)
			}
			if second["clientId"] != "billing-api" || second["id"] != kcBillingID || second["state"] != c.state {
				t.Fatalf("second = %v, want state %s", second, c.state)
			}
		})
	}
}

func TestKeycloakListClients_arguments_refused(t *testing.T) {
	t.Parallel()
	remote := &fakeKeycloak{}
	result, _ := kcLayer(t, remote).Invoke(t.Context(), kcCall("list_clients", `{"realm":"master"}`))
	if result.ErrorCode != CodeConnectorBadArguments || remote.calls() != 0 {
		t.Fatalf("result = %+v, calls = %d", result, remote.calls())
	}
}

func TestKeycloakInvoke_remoteFailures_mapToAClassNeverTheBody(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		token, client error
		code          string
	}{
		"token refused":   {keycloakRemoteError{status: 401}, nil, CodeConnectorUpstreamAuth},
		"bad request":     {keycloakRemoteError{status: 400}, nil, CodeConnectorUpstreamAuth},
		"read forbidden":  {nil, keycloakRemoteError{status: 403}, CodeConnectorUpstreamAuth},
		"realm not found": {keycloakRemoteError{status: 404}, nil, CodeConnectorUpstreamNotFound},
		"server error":    {nil, keycloakRemoteError{status: 503}, CodeConnectorUpstreamFailed},
		"network":         {nil, errors.New("connector: Keycloak request failed"), CodeConnectorUpstreamFailed},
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

// The model is told which clients exist, so it names one instead of
// guessing; the realm and address stay out of what it reads.
func TestKeycloakSchema_describesTheManagedClients(t *testing.T) {
	t.Parallel()
	layer := kcLayer(t, &fakeKeycloak{})
	_, description, schema, ok := layer.Schema("keycloak.sso.get_client")
	if !ok || schema == nil {
		t.Fatal("get_client has no schema")
	}
	if !strings.Contains(description, "portal") || !strings.Contains(description, "billing-api") {
		t.Fatalf("description = %q", description)
	}
	if strings.Contains(description, "sso.example") || strings.Contains(description, "customers") {
		t.Fatalf("description leaks the endpoint: %q", description)
	}
}

// A built-in in an older stored list is neither read nor listed.
func TestKeycloakListClients_builtInInAStoredList_neverRead(t *testing.T) {
	t.Parallel()
	remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: kcPortal()}}
	instance := validKeycloakInstance()
	instance.Keycloak.ManagedClients[1].ClientID = "security-admin-console"
	layer := New(nil, nil, engine.NewMemoryContent(), nil).WithKeycloak(NewKeycloakClients(remote))
	if err := layer.SetInstances([]Instance{instance}); err != nil {
		t.Fatalf("SetInstances: %v", err)
	}
	result, _ := layer.Invoke(t.Context(), kcCall("list_clients", `{}`))
	listed, _ := kcResult(t, layer, result)["clients"].([]any)
	if len(listed) != 1 || len(remote.reads) != 1 || remote.reads[0] != kcPortalID {
		t.Fatalf("listed = %v, reads = %v", listed, remote.reads)
	}
}

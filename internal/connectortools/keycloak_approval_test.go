package connectortools

import (
	"errors"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

func kcScoped() Instance {
	instance := validKeycloakInstance()
	instance.Scope = domain.Scope{Company: "acme"}
	return instance
}

func kcApproved(t *testing.T, layer *Layer, op string) engine.Call {
	t.Helper()
	call := kcWrite(op, kcDisablePortal)
	call.Scope = domain.Scope{Company: "acme"}
	call.ContractDigest = layer.ApprovalBinding(call)
	return call
}

// The approval names the exact client: endpoint, operation, internal id and
// clientId each move the digest, and a card approved under one cannot run
// under another.
func TestKeycloakReserve_anyChangeToTheApprovedContract_refused(t *testing.T) {
	t.Parallel()
	changes := map[string]func(*Instance){
		"base url":         func(i *Instance) { i.Keycloak.BaseURL = "https://sso-other.example/auth" },
		"realm":            func(i *Instance) { i.Keycloak.Realm = "partners" },
		"connector client": func(i *Instance) { i.Keycloak.ClientID = "other-agent" },
		"internal id":      func(i *Instance) { i.Keycloak.ManagedClients[0].ID = "11111111-2222-4333-8444-555555555555" },
		"entry removed":    func(i *Instance) { i.Keycloak.ManagedClients = i.Keycloak.ManagedClients[1:] },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			layer := kcLayerWith(t, &fakeKeycloak{}, kcScoped())
			call := kcApproved(t, layer, "disable_client")
			if !strings.HasPrefix(call.ContractDigest, keycloakContractVersion+":sha256:") {
				t.Fatalf("binding = %q", call.ContractDigest)
			}
			if err := layer.Reserve(t.Context(), call); err != nil {
				t.Fatalf("Reserve before the change: %v", err)
			}
			changed := kcScoped()
			change(&changed)
			if err := layer.SetInstances([]Instance{changed}); err != nil {
				t.Fatalf("SetInstances: %v", err)
			}
			if err := layer.Reserve(t.Context(), call); !errors.Is(err, ErrKeycloakContractChanged) {
				t.Fatalf("err = %v, want the contract refusal", err)
			}
		})
	}
}

// A client that became managed after the card was proposed is not the
// client the person saw refused.
func TestKeycloakReserve_unmanagedAtApprovalManagedNow_refused(t *testing.T) {
	t.Parallel()
	before := kcScoped()
	before.Keycloak.ManagedClients = before.Keycloak.ManagedClients[1:]
	layer := kcLayerWith(t, &fakeKeycloak{}, before)
	call := kcApproved(t, layer, "disable_client")
	if call.ContractDigest != "" {
		t.Fatalf("an unmanaged client has a binding: %q", call.ContractDigest)
	}
	if err := layer.SetInstances([]Instance{kcScoped()}); err != nil {
		t.Fatalf("SetInstances: %v", err)
	}
	if err := layer.Reserve(t.Context(), call); !errors.Is(err, ErrKeycloakContractChanged) {
		t.Fatalf("err = %v", err)
	}
}

func TestKeycloakApprovalBinding_namesTheOperationAndNotTheModelsWords(t *testing.T) {
	t.Parallel()
	layer := kcLayerWith(t, &fakeKeycloak{}, kcScoped())
	disable, enable := kcApproved(t, layer, "disable_client"), kcApproved(t, layer, "enable_client")
	if disable.ContractDigest == "" || disable.ContractDigest == enable.ContractDigest {
		t.Fatalf("disable %q, enable %q", disable.ContractDigest, enable.ContractDigest)
	}
	// The reason is the model's text, bound by the arguments' own digest;
	// the contract is what the server chose.
	other := kcWrite("disable_client", `{"clientId":"portal","reason":"another reason"}`)
	if layer.ApprovalBinding(other) != disable.ContractDigest {
		t.Fatal("the reason moved the contract")
	}
	// A trailing slash is not another endpoint.
	slashed := kcScoped()
	slashed.Keycloak.BaseURL += "/"
	if err := layer.SetInstances([]Instance{slashed}); err != nil {
		t.Fatalf("SetInstances: %v", err)
	}
	if err := layer.Reserve(t.Context(), disable); err != nil {
		t.Fatalf("Reserve after a trailing slash: %v", err)
	}
}

func TestKeycloakApprovalBinding_reads_none(t *testing.T) {
	t.Parallel()
	layer := kcLayerWith(t, &fakeKeycloak{}, kcScoped())
	if got := layer.ApprovalBinding(kcCall("get_client", `{"clientId":"portal"}`)); got != "" {
		t.Fatalf("get_client binding = %q", got)
	}
}

// The worker reloads instances between Reserve and Invoke. A call approved and
// reserved under one contract must not run under the next: the write checks
// the binding again before its first network call.
func TestKeycloakInvoke_contractChangedAfterReserve_refusedBeforeTheNetwork(t *testing.T) {
	t.Parallel()
	changes := map[string]func(*Instance){
		"base url":         func(i *Instance) { i.Keycloak.BaseURL = "https://sso-other.example/auth" },
		"realm":            func(i *Instance) { i.Keycloak.Realm = "partners" },
		"connector client": func(i *Instance) { i.Keycloak.ClientID = "other-agent" },
		"internal id":      func(i *Instance) { i.Keycloak.ManagedClients[0].ID = "11111111-2222-4333-8444-555555555555" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: kcPortal()}}
			layer := kcLayerWith(t, remote, kcScoped())
			call := kcApproved(t, layer, "disable_client")
			if err := layer.Reserve(t.Context(), call); err != nil {
				t.Fatalf("Reserve: %v", err)
			}
			changed := kcScoped()
			change(&changed)
			if err := layer.SetInstances([]Instance{changed}); err != nil {
				t.Fatalf("SetInstances: %v", err)
			}
			result, err := layer.Invoke(t.Context(), call)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if result.ErrorCode != CodeConnectorContractChanged {
				t.Fatalf("result = %+v, want the contract refusal", result)
			}
			if remote.calls() != 0 {
				t.Fatalf("%d network calls under a contract nobody approved", remote.calls())
			}
		})
	}
}

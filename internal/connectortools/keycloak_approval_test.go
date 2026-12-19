package connectortools

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

// The approval names the exact clientId: the endpoint and the connector
// client move the digest, and a name taken out of reach unbinds it, so a
// card approved under one contract cannot run under another.
func TestKeycloakReserve_anyChangeToTheApprovedContract_refused(t *testing.T) {
	t.Parallel()
	changes := map[string]func(*Instance){
		"base url":         func(i *Instance) { i.Keycloak.BaseURL = "https://sso-other.example/auth" },
		"realm":            func(i *Instance) { i.Keycloak.Realm = "partners" },
		"connector client": func(i *Instance) { i.Keycloak.ClientID = "other-agent" },
		"prefix removed":   func(i *Instance) { i.Keycloak.ClientPrefixes = []string{"billing-"} },
		"name excluded":    func(i *Instance) { i.Keycloak.ExcludedClientIDs = []string{"portal"} },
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

// A name that came into reach after the card was proposed is not a name
// the person approved under this instance.
func TestKeycloakReserve_outOfReachAtApprovalInReachNow_refused(t *testing.T) {
	t.Parallel()
	before := kcScoped()
	before.Keycloak.ClientPrefixes = []string{"billing-"}
	layer := kcLayerWith(t, &fakeKeycloak{}, before)
	call := kcApproved(t, layer, "disable_client")
	if call.ContractDigest != "" {
		t.Fatalf("a name out of reach has a binding: %q", call.ContractDigest)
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
	// Two names in reach are two contracts: a card names one client.
	other := kcWrite("disable_client", `{"clientId":"portal-v2","reason":"credential leak"}`)
	if layer.ApprovalBinding(other) == "" || layer.ApprovalBinding(other) == disable.ContractDigest {
		t.Fatalf("portal-v2 binds %q, portal %q", layer.ApprovalBinding(other), disable.ContractDigest)
	}
	// The reason is the model's text, bound by the arguments' own digest;
	// the contract is what the server chose.
	reworded := kcWrite("disable_client", `{"clientId":"portal","reason":"another reason"}`)
	if layer.ApprovalBinding(reworded) != disable.ContractDigest {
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
	// A name taken out of reach is refused by the reach guard, which runs
	// first; either way nothing reaches the network.
	changes := map[string]struct {
		change func(*Instance)
		code   string
	}{
		"base url": {func(i *Instance) { i.Keycloak.BaseURL = "https://sso-other.example/auth" },
			CodeConnectorContractChanged},
		"realm":            {func(i *Instance) { i.Keycloak.Realm = "partners" }, CodeConnectorContractChanged},
		"connector client": {func(i *Instance) { i.Keycloak.ClientID = "other-agent" }, CodeConnectorContractChanged},
		"name excluded": {func(i *Instance) { i.Keycloak.ExcludedClientIDs = []string{"portal"} },
			CodeConnectorGuardRefused},
	}
	for name, c := range changes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: kcPortal()}}
			layer := kcLayerWith(t, remote, kcScoped())
			call := kcApproved(t, layer, "disable_client")
			if err := layer.Reserve(t.Context(), call); err != nil {
				t.Fatalf("Reserve: %v", err)
			}
			changed := kcScoped()
			c.change(&changed)
			if err := layer.SetInstances([]Instance{changed}); err != nil {
				t.Fatalf("SetInstances: %v", err)
			}
			result, err := layer.Invoke(t.Context(), call)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if result.ErrorCode != c.code {
				t.Fatalf("result = %+v, want the contract refusal", result)
			}
			if remote.calls() != 0 {
				t.Fatalf("%d network calls under a contract nobody approved", remote.calls())
			}
		})
	}
}

// A card pending from 0.163.0 carries a v1 digest, which bound an internal
// id the operator typed. That contract no longer exists: the v2 binding of
// the same endpoint and name differs, and Reserve refuses the old card.
func TestKeycloakReserve_aPendingV1Digest_refused(t *testing.T) {
	t.Parallel()
	layer := kcLayerWith(t, &fakeKeycloak{}, kcScoped())
	cfg := kcScoped().Keycloak
	v1, err := json.Marshal(struct {
		Version   string `json:"version"`
		Operation string `json:"operation"`
		BaseURL   string `json:"base_url"`
		Realm     string `json:"realm"`
		Connector string `json:"connector_client_id"`
		ID        string `json:"id"`
		ClientID  string `json:"client_id"`
	}{"keycloak-contract/v1", "keycloak.disable_client", keycloakBaseURL(cfg), cfg.Realm, cfg.ClientID, kcPortalID, "portal"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	sum := sha256.Sum256(v1)
	call := kcWrite("disable_client", kcDisablePortal)
	call.Scope = domain.Scope{Company: "acme"}
	call.ContractDigest = "keycloak-contract/v1:sha256:" + hex.EncodeToString(sum[:])
	if err := layer.Reserve(t.Context(), call); !errors.Is(err, ErrKeycloakContractChanged) {
		t.Fatalf("err = %v, want the v1 card refused", err)
	}
	if !strings.HasPrefix(layer.ApprovalBinding(call), "keycloak-contract/v2:sha256:") {
		t.Fatalf("binding = %q", layer.ApprovalBinding(call))
	}
}

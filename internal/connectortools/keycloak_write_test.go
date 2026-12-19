package connectortools

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

// kcWrite is a write released by a person: a click or a standing mandate
// both leave a DecidedBy.
func kcWrite(op, args string) engine.Call {
	call := kcCall(op, args)
	call.DecidedBy = "usr_ana"
	return call
}

// kcInvoke runs a write the way the engine does: with the binding recorded
// when the call was proposed.
func kcInvoke(ctx context.Context, layer *Layer, call engine.Call) (engine.ToolResult, error) {
	call.ContractDigest = layer.ApprovalBinding(call)
	return layer.Invoke(ctx, call)
}

const kcDisablePortal = `{"clientId":"portal","reason":"credential leak reported in the incident channel"}`

func TestKeycloakDisableClient_enabledClient_sendsOnlyEnabledAndTheServiceAccountFlagAsRead(t *testing.T) {
	t.Parallel()
	for _, serviceAccount := range []bool{true, false} {
		portal := kcPortal()
		portal.ServiceAccountsEnabled = serviceAccount
		remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: portal}}
		layer := kcLayer(t, remote)
		result, err := kcInvoke(t.Context(), layer, kcWrite("disable_client", kcDisablePortal))
		if err != nil {
			t.Fatalf("Invoke: %v", err)
		}
		out := kcResult(t, layer, result)
		want := KeycloakUpdate{Enabled: false, ServiceAccountsEnabled: serviceAccount}
		if len(remote.updates) != 1 || remote.updates[0] != want {
			t.Fatalf("updates = %+v, want %+v", remote.updates, want)
		}
		if remote.clients[kcPortalID].ServiceAccountsEnabled != serviceAccount {
			t.Fatal("the service account flag moved")
		}
		// One exact lookup by name, then the preflight and the post-write
		// check by the id it resolved.
		if !slices.Equal(remote.lookups, []string{"portal"}) || len(remote.searches) != 0 {
			t.Fatalf("lookups = %v, searches = %v", remote.lookups, remote.searches)
		}
		if !slices.Equal(remote.reads, []string{kcPortalID, kcPortalID}) || remote.tokens != 1 {
			t.Fatalf("reads = %v, tokens = %d", remote.reads, remote.tokens)
		}
		if out["changed"] != true || out["enabled"] != false || out["clientId"] != "portal" ||
			out["id"] != kcPortalID || out["name"] != "Portal" {
			t.Fatalf("result = %v", out)
		}
		if !result.Labels.Has(domain.LabelUntrusted) {
			t.Fatal("the client's name came back without the untrusted label")
		}
	}
}

func TestKeycloakEnableClient_disabledClient_enablesIt(t *testing.T) {
	t.Parallel()
	portal := kcPortal()
	portal.Enabled = false
	remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: portal}}
	layer := kcLayer(t, remote)
	result, err := kcInvoke(t.Context(), layer, kcWrite("enable_client", `{"clientId":"portal","reason":"incident closed"}`))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if out := kcResult(t, layer, result); out["changed"] != true || out["enabled"] != true {
		t.Fatalf("result = %v", out)
	}
	if !remote.clients[kcPortalID].Enabled {
		t.Fatal("the client is still disabled")
	}
}

// Every refusal below happens before any network call. Each case is the
// value the bug would accept: a name under no prefix, an excluded name that
// matches one, a built-in or the connector itself under a wide prefix, a
// call nobody decided.
func TestKeycloakWrite_guards_refusedBeforeTheNetwork(t *testing.T) {
	t.Parallel()
	wide := validKeycloakInstance()
	wide.Keycloak.ClientPrefixes = append(wide.Keycloak.ClientPrefixes, "realm", "fuse")
	undecided := kcCall("disable_client", kcDisablePortal)
	cases := map[string]struct {
		instance   Instance
		call       engine.Call
		code, rule string
	}{
		"out of reach": {validKeycloakInstance(),
			kcWrite("disable_client", `{"clientId":"admin-portal","reason":"r"}`), CodeConnectorGuardRefused, keycloakOutOfReach},
		"excluded under a prefix": {validKeycloakInstance(),
			kcWrite("disable_client", `{"clientId":"billing-core","reason":"r"}`), CodeConnectorGuardRefused, keycloakExcluded},
		"a built-in under a prefix": {wide,
			kcWrite("disable_client", `{"clientId":"realm-management","reason":"r"}`), CodeConnectorGuardRefused, keycloakBuiltIn},
		"the connector's own client": {wide,
			kcWrite("disable_client", `{"clientId":"fuseone-agent","reason":"r"}`), CodeConnectorGuardRefused, keycloakBuiltIn},
		"nobody decided":   {validKeycloakInstance(), undecided, CodeConnectorNeedsDecision, ""},
		"enable undecided": {validKeycloakInstance(), kcCall("enable_client", kcDisablePortal), CodeConnectorNeedsDecision, ""},
		"no reason": {validKeycloakInstance(),
			kcWrite("disable_client", `{"clientId":"portal"}`), CodeConnectorBadArguments, ""},
		"blank reason": {validKeycloakInstance(),
			kcWrite("disable_client", `{"clientId":"portal","reason":"  "}`), CodeConnectorBadArguments, ""},
		"unknown field": {validKeycloakInstance(),
			kcWrite("disable_client", `{"clientId":"portal","reason":"r","realm":"master"}`), CodeConnectorBadArguments, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: kcPortal()}}
			layer := kcLayerWith(t, remote, c.instance)
			result, err := kcInvoke(t.Context(), layer, c.call)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if c.rule != "" {
				kcRefusedBy(t, layer, remote, result, c.rule)
				return
			}
			if !result.Failed || result.ErrorCode != c.code || remote.calls() != 0 {
				t.Fatalf("result = %+v, want %s, calls = %d", result, c.code, remote.calls())
			}
		})
	}
}

// No client under the name: nothing to act on, and nothing is written.
func TestKeycloakWrite_noClientUnderTheName_notFoundWithoutWriting(t *testing.T) {
	t.Parallel()
	remote := &fakeKeycloak{clients: map[string]KeycloakClient{}}
	result, _ := kcInvoke(t.Context(), kcLayer(t, remote), kcWrite("disable_client", kcDisablePortal))
	if result.ErrorCode != CodeConnectorUpstreamNotFound || len(remote.updates) != 0 || len(remote.reads) != 0 {
		t.Fatalf("result = %+v, updates = %d, reads = %d", result, len(remote.updates), len(remote.reads))
	}
}

// The lookup fixes the id for the rest of the call. Renamed or gone between
// the lookup and the preflight read, the write stops: it never resolves a
// second time.
func TestKeycloakWrite_renamedOrGoneAfterTheLookup_snapshotChangedWithoutWriting(t *testing.T) {
	t.Parallel()
	cases := map[string]func(map[string]KeycloakClient){
		"renamed out of reach": func(clients map[string]KeycloakClient) {
			client := clients[kcPortalID]
			client.ClientID = "retired-portal"
			clients[kcPortalID] = client
		},
		"deleted": func(clients map[string]KeycloakClient) { delete(clients, kcPortalID) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: kcPortal()}, afterLookup: change}
			result, _ := kcInvoke(t.Context(), kcLayer(t, remote), kcWrite("disable_client", kcDisablePortal))
			if result.ErrorCode != CodeConnectorSnapshotChanged || len(remote.updates) != 0 || len(remote.lookups) != 1 {
				t.Fatalf("result = %+v, updates = %d, lookups = %d", result, len(remote.updates), len(remote.lookups))
			}
		})
	}
}

// The fourth accepted race (NT-021): renamed after the preflight read, the
// update still lands on the id; the read-back names clientId and the run is
// told it needs a person. The report does not undo the action.
func TestKeycloakWrite_renamedAfterThePreflight_writesThenNeedsAttentionNamingClientID(t *testing.T) {
	t.Parallel()
	remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: kcPortal()},
		drift: func(c *KeycloakClient) { c.ClientID = "retired-portal" }}
	layer := kcLayer(t, remote)
	result, err := kcInvoke(t.Context(), layer, kcWrite("disable_client", kcDisablePortal))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if len(remote.updates) != 1 || result.ErrorCode != CodeConnectorNeedsAttention {
		t.Fatalf("result = %+v, updates = %d", result, len(remote.updates))
	}
	moved, _ := kcDecode(t, layer, result)["moved"].([]any)
	if len(moved) != 1 || moved[0] != "clientId" {
		t.Fatalf("moved = %v, want clientId alone", moved)
	}
}

// Keycloak's update would delete a resource server or drop a rotated secret:
// such clients are refused after the read and before any write, saying so.
func TestKeycloakWrite_unsupportedClient_refusedWithoutWriting(t *testing.T) {
	t.Parallel()
	cases := map[string]func(*KeycloakClient){
		"authorization services": func(c *KeycloakClient) { c.AuthorizationServicesEnabled = true },
		"secret rotation":        func(c *KeycloakClient) { c.Rotating = true },
	}
	for name, mark := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			portal := kcPortal()
			mark(&portal)
			remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: portal}}
			layer := kcLayer(t, remote)
			result, _ := kcInvoke(t.Context(), layer, kcWrite("disable_client", kcDisablePortal))
			if result.ErrorCode != CodeConnectorGuardRefused || len(remote.updates) != 0 {
				t.Fatalf("result = %+v, updates = %d", result, len(remote.updates))
			}
			if got := kcDecode(t, layer, result)["refused"]; got != keycloakUnsupported {
				t.Fatalf("refused = %v", got)
			}
		})
	}
}

// A retry never fails because the first attempt succeeded.
func TestKeycloakWrite_alreadyInTheRequestedState_succeedsUnchangedWithoutWriting(t *testing.T) {
	t.Parallel()
	disabled := kcPortal()
	disabled.Enabled = false
	cases := map[string]struct {
		op     string
		client KeycloakClient
	}{
		"disable a disabled client": {"disable_client", disabled},
		"enable an enabled client":  {"enable_client", kcPortal()},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: c.client}}
			layer := kcLayer(t, remote)
			result, err := kcInvoke(t.Context(), layer, kcWrite(c.op, kcDisablePortal))
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if out := kcResult(t, layer, result); out["changed"] != false || out["enabled"] != c.client.Enabled {
				t.Fatalf("result = %v", out)
			}
			if len(remote.updates) != 0 {
				t.Fatalf("updates = %+v, want none", remote.updates)
			}
		})
	}
}

// After the write, anything but enabled that moved is reported, by name.
func TestKeycloakWrite_protectedFieldMoved_needsAttentionNamingIt(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		drift func(*KeycloakClient)
		moved string
	}{
		"service account": {func(c *KeycloakClient) { c.ServiceAccountsEnabled = false }, "serviceAccountsEnabled"},
		"authorization":   {func(c *KeycloakClient) { c.AuthorizationServicesEnabled = true }, "authorizationServicesEnabled"},
		"attribute gone":  {func(c *KeycloakClient) { c.AttributeKeys = nil }, "attributes"},
		"attribute added": {func(c *KeycloakClient) { c.AttributeKeys = append(c.AttributeKeys, "x") }, "attributes"},
		"not applied":     {func(c *KeycloakClient) { c.Enabled = true }, "enabled"},
		// Internal ids are case-sensitive: another case is another client.
		"id in another case": {func(c *KeycloakClient) { c.ID = strings.ToUpper(c.ID) }, "clientId"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			portal := kcPortal()
			portal.AttributeKeys = []string{"pkce.code.challenge.method"}
			remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: portal}, drift: c.drift}
			layer := kcLayer(t, remote)
			result, err := kcInvoke(t.Context(), layer, kcWrite("disable_client", kcDisablePortal))
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if !result.Failed || result.ErrorCode != CodeConnectorNeedsAttention {
				t.Fatalf("result = %+v", result)
			}
			raw, err := layer.content.Get(t.Context(), result.ResultRef)
			if err != nil {
				t.Fatalf("content: %v", err)
			}
			if !strings.Contains(string(raw), `"`+c.moved+`"`) {
				t.Fatalf("result %s does not name %s", raw, c.moved)
			}
		})
	}
}

// An outcome is ambiguous when the request may have reached Keycloak and no
// definitive answer came back: the client is read again and the state found
// is the answer. A 4xx is definitive: no retry, no second read.
func TestKeycloakWrite_ambiguousOutcome_readsAgainAndReportsWhatItFinds(t *testing.T) {
	t.Parallel()
	network := errors.New("connector: Keycloak request failed")
	cases := map[string]struct {
		err     error
		landed  bool
		code    string
		rereads bool
	}{
		"5xx, landed":            {keycloakRemoteError{status: 502}, true, "", true},
		"5xx, not landed":        {keycloakRemoteError{status: 503}, false, CodeConnectorUpstreamFailed, true},
		"network, landed":        {network, true, "", true},
		"client timeout, landed": {context.DeadlineExceeded, true, "", true},
		"bad request":            {keycloakRemoteError{status: 400}, false, CodeConnectorUpstreamAuth, false},
		"forbidden":              {keycloakRemoteError{status: 403}, false, CodeConnectorUpstreamAuth, false},
		"not found":              {keycloakRemoteError{status: 404}, false, CodeConnectorUpstreamNotFound, false},
		"conflict":               {keycloakRemoteError{status: 409}, false, CodeConnectorUpstreamFailed, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: kcPortal()},
				updateErr: c.err, landed: c.landed}
			layer := kcLayer(t, remote)
			result, err := kcInvoke(t.Context(), layer, kcWrite("disable_client", kcDisablePortal))
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if len(remote.updates) != 1 {
				t.Fatalf("updates = %d, want exactly one: the write is never retried", len(remote.updates))
			}
			if reads := len(remote.reads); (reads == 2) != c.rereads {
				t.Fatalf("reads = %d, reread wanted = %v", reads, c.rereads)
			}
			if c.code != "" {
				if result.ErrorCode != c.code {
					t.Fatalf("code = %q, want %q", result.ErrorCode, c.code)
				}
				return
			}
			if out := kcResult(t, layer, result); out["changed"] != true || out["enabled"] != false {
				t.Fatalf("result = %v", out)
			}
		})
	}
}

func TestKeycloakWrite_ambiguousAndTheRereadFails_outcomeUnknown(t *testing.T) {
	t.Parallel()
	remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: kcPortal()},
		updateErr: keycloakRemoteError{status: 504}, landed: true, rereadErr: keycloakRemoteError{status: 503}}
	result, err := kcInvoke(t.Context(), kcLayer(t, remote), kcWrite("disable_client", kcDisablePortal))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if result.ErrorCode != CodeConnectorOutcomeUnknown {
		t.Fatalf("result = %+v", result)
	}
}

// The run's own cancellation is the engine's to handle, not an outcome.
func TestKeycloakWrite_runCancelledDuringTheWrite_isAnError(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	remote := &fakeKeycloak{clients: map[string]KeycloakClient{kcPortalID: kcPortal()}}
	remote.drift = func(*KeycloakClient) { cancel() }
	remote.updateErr, remote.landed = context.Canceled, true
	if _, err := kcInvoke(ctx, kcLayer(t, remote), kcWrite("disable_client", kcDisablePortal)); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	// Nothing more is sent for a run that is gone.
	if len(remote.reads) != 1 {
		t.Fatalf("reads = %d, want the preflight alone", len(remote.reads))
	}
}

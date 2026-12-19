package connectortools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/fuseone/agents/internal/connectors"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

// maxKeycloakReason bounds the model's reason: it is evidence for the person
// who approves, not a channel for a document.
const maxKeycloakReason = 500

type keycloakWriteArgs struct {
	ClientID string `json:"clientId"`
	Reason   string `json:"reason"`
}

func decodeKeycloakWriteArgs(raw []byte) (keycloakWriteArgs, bool) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var args keycloakWriteArgs
	if err := decoder.Decode(&args); err != nil || args.ClientID == "" ||
		strings.TrimSpace(args.Reason) == "" || utf8.RuneCountInString(args.Reason) > maxKeycloakReason {
		return keycloakWriteArgs{}, false
	}
	return args, errors.Is(decoder.Decode(&struct{}{}), io.EOF)
}

/*
keycloakWrite disables or re-enables one managed client (NT-021, "How one
write runs"). The guards come first and touch no network; a write nobody
decided is refused whatever the policy says, because an allow policy must not
let the connector switch an application off unattended.
*/
func (l *Layer) keycloakWrite(
	ctx context.Context, instance Instance, op connectors.Operation, call engine.Call,
) (engine.ToolResult, error) {
	cfg := instance.Keycloak
	entry, code := keycloakWriteEntry(instance, op, call)
	if code != "" {
		return failed(code), nil
	}
	access, err := l.keycloak.remote.Token(ctx, cfg, SecretValue{value: instance.Token})
	if err != nil {
		return keycloakFailure(err)
	}
	before, code, err := l.keycloakPreflight(ctx, cfg, access, entry)
	if err != nil || code != "" {
		return keycloakRefusal(code, err)
	}
	w := keycloakWritten{op: op.ID, entry: entry, target: op.ID == "keycloak.enable_client"}
	if before.Enabled == w.target {
		return l.keycloakDone(ctx, call, w, before)
	}
	update := KeycloakUpdate{Enabled: w.target, ServiceAccountsEnabled: before.ServiceAccountsEnabled}
	err = l.keycloak.remote.UpdateClient(ctx, cfg, access, entry.ID, update)
	if ctx.Err() != nil {
		return engine.ToolResult{}, ctx.Err()
	}
	if err != nil && !keycloakAmbiguous(err) {
		return keycloakFailure(err)
	}
	w.changed, w.ambiguous = true, err != nil
	return l.keycloakVerify(ctx, cfg, access, call, w, before)
}

/*
keycloakWriteEntry is every local guard of a write, in order, before any
network call: the arguments, the managed list, the refused clients, a
person's decision, and the contract that person approved.

The contract is checked here as well as in Reserve because the worker reloads
its instances between the two: a call approved for one endpoint or client
must not run under the configuration that replaced it.
*/
func keycloakWriteEntry(
	instance Instance, op connectors.Operation, call engine.Call,
) (KeycloakManagedClient, string) {
	cfg := instance.Keycloak
	args, ok := decodeKeycloakWriteArgs(call.Args)
	if !ok {
		return KeycloakManagedClient{}, CodeConnectorBadArguments
	}
	entry, managed := cfg.managed(args.ClientID)
	if !managed || keycloakRefused(cfg, entry.ClientID) {
		return KeycloakManagedClient{}, CodeConnectorGuardRefused
	}
	if call.DecidedBy == "" {
		return KeycloakManagedClient{}, CodeConnectorNeedsDecision
	}
	if keycloakApprovalBinding(instance, op, call) != call.ContractDigest {
		return KeycloakManagedClient{}, CodeConnectorContractChanged
	}
	return entry, ""
}

// keycloakWritten is what one write knows about itself as it runs.
type keycloakWritten struct {
	op        string
	entry     KeycloakManagedClient
	target    bool
	changed   bool
	ambiguous bool
}

// keycloakPreflight reads the pinned client and answers the code that stops
// the write: gone or renamed is a changed snapshot, never a lookup by name;
// a client the update would damage is refused.
func (l *Layer) keycloakPreflight(
	ctx context.Context, cfg KeycloakConfig, access SecretValue, entry KeycloakManagedClient,
) (KeycloakClient, string, error) {
	client, err := l.keycloak.remote.Client(ctx, cfg, access, entry.ID)
	if errors.Is(err, errKeycloakClientMissing) {
		return KeycloakClient{}, CodeConnectorSnapshotChanged, nil
	}
	if err != nil {
		return KeycloakClient{}, "", err
	}
	switch keycloakState(entry, client) {
	case keycloakRenamed:
		return KeycloakClient{}, CodeConnectorSnapshotChanged, nil
	case keycloakUnsupported:
		return KeycloakClient{}, CodeConnectorGuardRefused, nil
	}
	return client, "", nil
}

func keycloakRefusal(code string, err error) (engine.ToolResult, error) {
	if err != nil {
		return keycloakFailure(err)
	}
	return failed(code), nil
}

// keycloakAmbiguous says whether the write may have reached Keycloak with no
// definitive answer: a transport failure, a timeout or a 5xx. A 4xx is
// Keycloak's own refusal and settles the outcome.
func keycloakAmbiguous(err error) bool {
	var remote keycloakRemoteError
	return !errors.As(err, &remote) || remote.status >= 500
}

/*
keycloakVerify reads the client again after the write and reports what it
finds. Anything the mechanism must not touch that moved is named, and the
run is told it needs a person. An ambiguous write that did not land is a
failure; one that did is a success, said so.
*/
func (l *Layer) keycloakVerify(
	ctx context.Context, cfg KeycloakConfig, access SecretValue,
	call engine.Call, w keycloakWritten, before KeycloakClient,
) (engine.ToolResult, error) {
	after, err := l.keycloak.remote.Client(ctx, cfg, access, w.entry.ID)
	if ctx.Err() != nil {
		return engine.ToolResult{}, ctx.Err()
	}
	if err != nil {
		return failed(CodeConnectorOutcomeUnknown), nil
	}
	moved := keycloakMoved(before, after)
	if after.Enabled != w.target && w.ambiguous && len(moved) == 0 {
		return failed(CodeConnectorUpstreamFailed), nil
	}
	if after.Enabled != w.target {
		moved = append(moved, "enabled")
	}
	if len(moved) > 0 {
		return l.keycloakAttention(ctx, call, w, moved)
	}
	return l.keycloakDone(ctx, call, w, after)
}

// keycloakMoved names the fields an update must leave alone that differ.
func keycloakMoved(before, after KeycloakClient) []string {
	var moved []string
	if !strings.EqualFold(before.ID, after.ID) || before.ClientID != after.ClientID {
		moved = append(moved, "clientId")
	}
	if before.ServiceAccountsEnabled != after.ServiceAccountsEnabled {
		moved = append(moved, "serviceAccountsEnabled")
	}
	if before.AuthorizationServicesEnabled != after.AuthorizationServicesEnabled {
		moved = append(moved, "authorizationServicesEnabled")
	}
	if !slices.Equal(before.AttributeKeys, after.AttributeKeys) {
		moved = append(moved, "attributes")
	}
	return moved
}

// keycloakDone is the fixed projection of a write. Name is remote text.
func (l *Layer) keycloakDone(
	ctx context.Context, call engine.Call, w keycloakWritten, client KeycloakClient,
) (engine.ToolResult, error) {
	body := map[string]any{
		"operation": w.op, "clientId": w.entry.ClientID, "id": w.entry.ID,
		"name": client.Name, "enabled": client.Enabled, "changed": w.changed,
	}
	if w.ambiguous {
		body["reconciled"] = true
	}
	return l.storeJSON(ctx, call, domain.NewLabels(domain.LabelUntrusted), body)
}

// keycloakAttention records what moved, by field name only, and fails the
// call: the client is in a state nobody decided.
func (l *Layer) keycloakAttention(
	ctx context.Context, call engine.Call, w keycloakWritten, moved []string,
) (engine.ToolResult, error) {
	result, err := l.storeJSON(ctx, call, domain.Labels{}, map[string]any{
		"operation": w.op, "clientId": w.entry.ClientID, "id": w.entry.ID,
		"status": CodeConnectorNeedsAttention, "moved": moved,
	})
	if err != nil {
		return engine.ToolResult{}, err
	}
	result.Failed, result.ErrorCode = true, CodeConnectorNeedsAttention
	return result, nil
}

func keycloakWriteSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"clientId": map[string]any{
				"type":        "string",
				"description": "The clientId of one managed client, exactly as listed. Any other client is refused.",
			},
			"reason": map[string]any{
				"type":        "string",
				"maxLength":   maxKeycloakReason,
				"description": "Why, in one or two sentences, for the person who decides.",
			},
		},
		"required":             []string{"clientId", "reason"},
		"additionalProperties": false,
	}
}

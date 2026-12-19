package connectortools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/fuseone/agents/internal/connectors"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

// KeycloakRemote is the remote surface the connector needs. Declared here,
// by the consumer.
type KeycloakRemote interface {
	Token(ctx context.Context, cfg KeycloakConfig, secret SecretValue) (SecretValue, error)
	Client(ctx context.Context, cfg KeycloakConfig, access SecretValue, id string) (KeycloakClient, error)
	UpdateClient(ctx context.Context, cfg KeycloakConfig, access SecretValue, id string, update KeycloakUpdate) error
}

// KeycloakClients guards one realm's managed clients (NT-021). Every refusal
// lives in code, because the agent that asks is the component whose judgement
// this connector exists to bound.
type KeycloakClients struct {
	remote KeycloakRemote
}

func NewKeycloakClients(remote KeycloakRemote) *KeycloakClients {
	return &KeycloakClients{remote: remote}
}

// WithKeycloak enables the Keycloak native path.
func (l *Layer) WithKeycloak(clients *KeycloakClients) *Layer {
	l.keycloak = clients
	return l
}

// Client states a read reports, per managed entry.
const (
	keycloakPresent     = "present"
	keycloakMissing     = "missing"
	keycloakRenamed     = "renamed"
	keycloakUnsupported = "unsupported"
)

type keycloakClientArgs struct {
	ClientID string `json:"clientId"`
}

func (l *Layer) invokeKeycloakNative(
	ctx context.Context, instance Instance, op connectors.Operation, call engine.Call,
) (engine.ToolResult, error) {
	if l.keycloak == nil || l.keycloak.remote == nil {
		return failed(CodeConnectorUnavailable), nil
	}
	switch op.ID {
	case "keycloak.list_clients":
		if !decodeEmptyArgs(call.Args) {
			return failed(CodeConnectorBadArguments), nil
		}
		return l.keycloakList(ctx, instance, call)
	case "keycloak.get_client":
		entry, code := keycloakEntry(instance.Keycloak, call.Args)
		if code != "" {
			return failed(code), nil
		}
		return l.keycloakGet(ctx, instance, call, entry)
	case "keycloak.disable_client", "keycloak.enable_client":
		return l.keycloakWrite(ctx, instance, op, call)
	default:
		return failed(CodeConnectorUnavailable), nil
	}
}

/*
keycloakEntry turns the model's arguments into a managed entry, or the code
that refuses them. Nothing here touches the network: an unmanaged client, a
built-in one or the connector's own is refused before Keycloak hears of it.
*/
func keycloakEntry(cfg KeycloakConfig, raw []byte) (KeycloakManagedClient, string) {
	args, ok := decodeKeycloakClientArgs(raw)
	if !ok {
		return KeycloakManagedClient{}, CodeConnectorBadArguments
	}
	entry, managed := cfg.managed(args.ClientID)
	if !managed || keycloakRefused(cfg, entry.ClientID) {
		return KeycloakManagedClient{}, CodeConnectorGuardRefused
	}
	return entry, ""
}

func decodeKeycloakClientArgs(raw []byte) (keycloakClientArgs, bool) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var args keycloakClientArgs
	if err := decoder.Decode(&args); err != nil || args.ClientID == "" {
		return keycloakClientArgs{}, false
	}
	return args, errors.Is(decoder.Decode(&struct{}{}), io.EOF)
}

func (l *Layer) keycloakList(ctx context.Context, instance Instance, call engine.Call) (engine.ToolResult, error) {
	access, err := l.keycloak.remote.Token(ctx, instance.Keycloak, SecretValue{value: instance.Token})
	if err != nil {
		return keycloakFailure(err)
	}
	listed := make([]map[string]any, 0, len(instance.Keycloak.ManagedClients))
	for _, entry := range instance.Keycloak.ManagedClients {
		if keycloakRefused(instance.Keycloak, entry.ClientID) {
			continue
		}
		view, err := l.keycloakView(ctx, instance.Keycloak, access, entry)
		if err != nil {
			return keycloakFailure(err)
		}
		listed = append(listed, view)
	}
	return l.storeJSON(ctx, call, domain.NewLabels(domain.LabelUntrusted), map[string]any{
		"operation": "keycloak.list_clients", "clients": listed,
	})
}

func (l *Layer) keycloakGet(
	ctx context.Context, instance Instance, call engine.Call, entry KeycloakManagedClient,
) (engine.ToolResult, error) {
	access, err := l.keycloak.remote.Token(ctx, instance.Keycloak, SecretValue{value: instance.Token})
	if err != nil {
		return keycloakFailure(err)
	}
	view, err := l.keycloakView(ctx, instance.Keycloak, access, entry)
	if err != nil {
		return keycloakFailure(err)
	}
	return l.storeJSON(ctx, call, domain.NewLabels(domain.LabelUntrusted), map[string]any{
		"operation": "keycloak.get_client", "client": view,
	})
}

// keycloakView reads one pinned entry and reports it with its state. A
// missing client is a state, not a failure: the list is still worth reading.
func (l *Layer) keycloakView(
	ctx context.Context, cfg KeycloakConfig, access SecretValue, entry KeycloakManagedClient,
) (map[string]any, error) {
	view := map[string]any{"clientId": entry.ClientID, "id": entry.ID}
	client, err := l.keycloak.remote.Client(ctx, cfg, access, entry.ID)
	if errors.Is(err, errKeycloakClientMissing) {
		view["state"] = keycloakMissing
		return view, nil
	}
	if err != nil {
		return nil, err
	}
	view["state"] = keycloakState(entry, client)
	view["enabled"] = client.Enabled
	view["name"] = client.Name
	view["description"] = client.Description
	if client.ClientID != entry.ClientID {
		view["currentClientId"] = client.ClientID
	}
	return view, nil
}

func keycloakState(entry KeycloakManagedClient, client KeycloakClient) string {
	switch {
	case !strings.EqualFold(client.ID, entry.ID) || client.ClientID != entry.ClientID:
		return keycloakRenamed
	case client.AuthorizationServicesEnabled || client.Rotating:
		return keycloakUnsupported
	default:
		return keycloakPresent
	}
}

// keycloakFailure turns a remote error into the result a run records: the
// class and never the body.
func keycloakFailure(err error) (engine.ToolResult, error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return engine.ToolResult{}, err
	}
	var remote keycloakRemoteError
	if errors.As(err, &remote) {
		switch remote.status {
		// A token endpoint answers a wrong secret with 400 or 401 depending on
		// the version; both send the operator to the credential.
		case 400, 401, 403:
			return failed(CodeConnectorUpstreamAuth), nil
		case 404:
			return failed(CodeConnectorUpstreamNotFound), nil
		}
	}
	return failed(CodeConnectorUpstreamFailed), nil
}

// keycloakDescription names the managed clients so the model picks one
// rather than guessing; the address and realm are not the model's business.
func keycloakDescription(instance Instance, op connectors.Operation) string {
	names := make([]string, 0, len(instance.Keycloak.ManagedClients))
	for _, entry := range instance.Keycloak.ManagedClients {
		if !keycloakRefused(instance.Keycloak, entry.ClientID) {
			names = append(names, entry.ClientID)
		}
	}
	if len(names) == 0 {
		return op.Summary + " This instance manages no clients yet."
	}
	return fmt.Sprintf("%s Managed clients: %s.", op.Summary, strings.Join(names, ", "))
}

func keycloakListSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
}

func keycloakClientSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"clientId": map[string]any{
				"type":        "string",
				"description": "The clientId of one managed client, exactly as listed. Any other client is refused.",
			},
		},
		"required":             []string{"clientId"},
		"additionalProperties": false,
	}
}

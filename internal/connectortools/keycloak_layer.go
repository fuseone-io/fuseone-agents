package connectortools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/fuseone/agents/internal/connectors"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

// KeycloakRemote is the remote surface the connector needs. Declared here,
// by the consumer.
type KeycloakRemote interface {
	Token(ctx context.Context, cfg KeycloakConfig, secret SecretValue) (SecretValue, error)
	Lookup(ctx context.Context, cfg KeycloakConfig, access SecretValue, clientID string) (KeycloakClient, error)
	Search(ctx context.Context, cfg KeycloakConfig, access SecretValue, prefix string, first int) ([]KeycloakClient, error)
	Client(ctx context.Context, cfg KeycloakConfig, access SecretValue, id string) (KeycloakClient, error)
	UpdateClient(ctx context.Context, cfg KeycloakConfig, access SecretValue, id string, update KeycloakUpdate) error
}

// KeycloakClients guards one realm's clients in reach (NT-021). Every
// refusal lives in code, because the agent that asks is the component whose
// judgement this connector exists to bound.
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

// Client states a read reports.
const (
	keycloakPresent     = "present"
	keycloakRenamed     = "renamed"
	keycloakUnsupported = "unsupported"
)

type keycloakClientArgs struct {
	ClientID string `json:"clientId"`
}

// keycloakStop is why a call ends before the network: a code, and for a
// guard the rule from NT-021's fixed vocabulary.
type keycloakStop struct {
	code, rule string
}

func (l *Layer) invokeKeycloakNative(
	ctx context.Context, instance Instance, op connectors.Operation, call engine.Call,
) (engine.ToolResult, error) {
	if l.keycloak == nil || l.keycloak.remote == nil {
		return failed(CodeConnectorUnavailable), nil
	}
	switch op.ID {
	case "keycloak.list_clients":
		return l.keycloakList(ctx, instance, op, call)
	case "keycloak.get_client":
		args, ok := decodeKeycloakClientArgs(call.Args)
		if !ok {
			return failed(CodeConnectorBadArguments), nil
		}
		if rule := keycloakReach(instance.Keycloak, args.ClientID); rule != "" {
			return l.keycloakRefused(ctx, call, op, rule)
		}
		return l.keycloakGet(ctx, instance, call, args.ClientID)
	case "keycloak.disable_client", "keycloak.enable_client":
		return l.keycloakWrite(ctx, instance, op, call)
	default:
		return failed(CodeConnectorUnavailable), nil
	}
}

// decodeKeycloakClientArgs holds the name the agent sends to the clientId
// rule: under a reach the argument itself reaches Keycloak's URL.
func decodeKeycloakClientArgs(raw []byte) (keycloakClientArgs, bool) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var args keycloakClientArgs
	if err := decoder.Decode(&args); err != nil || !keycloakName(args.ClientID) {
		return keycloakClientArgs{}, false
	}
	return args, errors.Is(decoder.Decode(&struct{}{}), io.EOF)
}

// keycloakRefused records a guard refusal that names its rule and nothing
// else: no remote text, no argument, so it carries no label.
func (l *Layer) keycloakRefused(
	ctx context.Context, call engine.Call, op connectors.Operation, rule string,
) (engine.ToolResult, error) {
	result, err := l.storeJSON(ctx, call, domain.Labels{}, map[string]any{
		"operation": op.ID, "status": CodeConnectorGuardRefused, "refused": rule,
	})
	if err != nil {
		return engine.ToolResult{}, err
	}
	result.Failed, result.ErrorCode = true, CodeConnectorGuardRefused
	return result, nil
}

func (l *Layer) keycloakGet(
	ctx context.Context, instance Instance, call engine.Call, clientID string,
) (engine.ToolResult, error) {
	access, err := l.keycloak.remote.Token(ctx, instance.Keycloak, SecretValue{value: instance.Token})
	if err != nil {
		return keycloakFailure(err)
	}
	client, err := l.keycloak.remote.Lookup(ctx, instance.Keycloak, access, clientID)
	if err != nil {
		return keycloakFailure(err)
	}
	return l.storeJSON(ctx, call, domain.NewLabels(domain.LabelUntrusted), map[string]any{
		"operation": "keycloak.get_client", "client": keycloakView(client),
	})
}

// keycloakView is the fixed projection of one client in reach. Every field
// came from Keycloak, the clientId included: the result is untrusted.
func keycloakView(client KeycloakClient) map[string]any {
	state := keycloakPresent
	if client.AuthorizationServicesEnabled || client.Rotating {
		state = keycloakUnsupported
	}
	return map[string]any{
		"clientId": client.ClientID, "id": client.ID, "state": state, "enabled": client.Enabled,
		"name": client.Name, "description": client.Description,
	}
}

// keycloakState judges the preflight read against the name the call
// resolved: another clientId under the id is a rename since the lookup.
func keycloakState(clientID string, client KeycloakClient) string {
	switch {
	case client.ClientID != clientID:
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
	if errors.Is(err, errKeycloakClientMissing) {
		return failed(CodeConnectorUpstreamNotFound), nil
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

// keycloakDescription names the prefixes so the model knows which names are
// in reach and can say when one is not; the address and realm are not the
// model's business.
func keycloakDescription(instance Instance, op connectors.Operation) string {
	prefixes := instance.Keycloak.ClientPrefixes
	if len(prefixes) == 0 {
		return op.Summary + " This instance reaches no clients yet."
	}
	quoted := make([]string, len(prefixes))
	for i, prefix := range prefixes {
		quoted[i] = strconv.Quote(prefix)
	}
	return fmt.Sprintf("%s In reach: clients whose clientId starts with %s, except built-in and excluded ones.",
		op.Summary, strings.Join(quoted, ", "))
}

func keycloakListSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"clientIdPrefix": map[string]any{
				"type": "string",
				"description": "Optional. Lists only clients whose clientId starts with this, " +
					"which must itself start with one of the instance's prefixes.",
			},
		},
		"additionalProperties": false,
	}
}

func keycloakClientSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"clientId": map[string]any{
				"type":        "string",
				"description": "The exact clientId of a client in reach, as list_clients shows it.",
			},
		},
		"required":             []string{"clientId"},
		"additionalProperties": false,
	}
}

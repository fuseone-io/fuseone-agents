package connectortools

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/fuseone/agents/internal/connectors"
	"github.com/fuseone/agents/internal/engine"
)

const keycloakContractVersion = "keycloak-contract/v2"

// ErrKeycloakContractChanged means the client, realm or endpoint a person
// approved is not the one the call would now reach.
var ErrKeycloakContractChanged = errors.New("connector: the Keycloak contract changed after approval")

// keycloakWrites are the operations whose approval names one exact clientId.
var keycloakWrites = map[string]bool{
	"keycloak.disable_client": true,
	"keycloak.enable_client":  true,
}

/*
keycloakApprovalBinding pins what the server chose behind one write: the
endpoint, the connector's own client, the clientId the call names and the
operation (NT-021, amendment 1). v2 binds the name, not an internal id: the
policy's identity is the clientId, and the worker resolves the id at call
time. The reason is the model's text and is bound by the arguments' digest,
not here.

A name out of reach binds nothing. Reserve then refuses any call whose
binding differs from the one recorded, so a name that came into reach after
the card was proposed is not run under that card.
*/
func keycloakApprovalBinding(instance Instance, op connectors.Operation, call engine.Call) string {
	if !keycloakWrites[op.ID] {
		return ""
	}
	args, ok := decodeKeycloakWriteArgs(call.Args)
	cfg := instance.Keycloak
	if !ok || keycloakReach(cfg, args.ClientID) != "" {
		return ""
	}
	contract := struct {
		Version   string `json:"version"`
		Operation string `json:"operation"`
		BaseURL   string `json:"base_url"`
		Realm     string `json:"realm"`
		Connector string `json:"connector_client_id"`
		ClientID  string `json:"client_id"`
	}{
		Version: keycloakContractVersion, Operation: op.ID,
		BaseURL: keycloakBaseURL(cfg), Realm: cfg.Realm, Connector: cfg.ClientID, ClientID: args.ClientID,
	}
	body, err := json.Marshal(contract)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(body)
	return keycloakContractVersion + ":sha256:" + hex.EncodeToString(sum[:])
}

// keycloakReserve refuses a write whose contract moved since it was bound.
func keycloakReserve(instance Instance, op connectors.Operation, call engine.Call) error {
	if keycloakWrites[op.ID] && keycloakApprovalBinding(instance, op, call) != call.ContractDigest {
		return ErrKeycloakContractChanged
	}
	return nil
}

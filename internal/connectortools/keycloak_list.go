package connectortools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/fuseone/agents/internal/connectors"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

// maxKeycloakPages bounds the search pages one prefix may read, and
// maxKeycloakListed the clients one answer holds (NT-021, amendment 1). A
// realm of a few hundred clients is read whole under one prefix; past
// either bound the answer says it is truncated and the agent narrows.
const (
	maxKeycloakPages  = 5
	maxKeycloakListed = 100
)

type keycloakListArgs struct {
	ClientIDPrefix *string `json:"clientIdPrefix"`
}

func decodeKeycloakListArgs(raw []byte) (keycloakListArgs, bool) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return keycloakListArgs{}, true
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var args keycloakListArgs
	if err := decoder.Decode(&args); err != nil {
		return keycloakListArgs{}, false
	}
	if args.ClientIDPrefix != nil && !keycloakName(*args.ClientIDPrefix) {
		return keycloakListArgs{}, false
	}
	return args, errors.Is(decoder.Decode(&struct{}{}), io.EOF)
}

/*
keycloakSearchPrefixes answers the prefixes a list searches, or the rule that
refuses it. clientIdPrefix, when present, is the only one searched, and it
must sit inside a configured prefix: the filter narrows the reach, never
widens it.
*/
func keycloakSearchPrefixes(cfg KeycloakConfig, args keycloakListArgs) ([]string, string) {
	if args.ClientIDPrefix == nil {
		return cfg.ClientPrefixes, ""
	}
	narrow := *args.ClientIDPrefix
	for _, prefix := range cfg.ClientPrefixes {
		if strings.HasPrefix(narrow, prefix) {
			return []string{narrow}, ""
		}
	}
	return nil, keycloakOutOfReach
}

func (l *Layer) keycloakList(
	ctx context.Context, instance Instance, op connectors.Operation, call engine.Call,
) (engine.ToolResult, error) {
	args, ok := decodeKeycloakListArgs(call.Args)
	if !ok {
		return failed(CodeConnectorBadArguments), nil
	}
	prefixes, rule := keycloakSearchPrefixes(instance.Keycloak, args)
	if rule != "" {
		return l.keycloakRefused(ctx, call, op, rule)
	}
	found := keycloakFound{byID: map[string]KeycloakClient{}}
	if len(prefixes) > 0 {
		access, err := l.keycloak.remote.Token(ctx, instance.Keycloak, SecretValue{value: instance.Token})
		if err != nil {
			return keycloakFailure(err)
		}
		for _, prefix := range prefixes {
			if err := l.keycloakSearchPrefix(ctx, instance.Keycloak, access, prefix, &found); err != nil {
				return keycloakFailure(err)
			}
		}
	}
	return l.storeJSON(ctx, call, domain.NewLabels(domain.LabelUntrusted), found.answer())
}

// keycloakFound gathers the clients in reach across prefixes and pages,
// once each by internal id. Ids are opaque and compared byte for byte: an
// import can set one, and two that differ only in case are two clients.
type keycloakFound struct {
	byID      map[string]KeycloakClient
	truncated bool
}

/*
keycloakSearchPrefix reads one prefix's pages. Keycloak's search matches a
case-insensitive substring with _ and % as wildcards, so it decides nothing:
each client is kept only when its clientId starts with the prefix byte for
byte and the reach rule lets it in.
*/
func (l *Layer) keycloakSearchPrefix(
	ctx context.Context, cfg KeycloakConfig, access SecretValue, prefix string, found *keycloakFound,
) error {
	for page := range maxKeycloakPages {
		clients, err := l.keycloak.remote.Search(ctx, cfg, access, prefix, page*keycloakPageSize)
		if err != nil {
			return err
		}
		for _, client := range clients {
			if strings.HasPrefix(client.ClientID, prefix) && keycloakReach(cfg, client.ClientID) == "" {
				found.byID[client.ID] = client
			}
		}
		if len(clients) < keycloakPageSize {
			return nil
		}
	}
	found.truncated = true
	return nil
}

func (f keycloakFound) answer() map[string]any {
	clients := make([]KeycloakClient, 0, len(f.byID))
	for _, client := range f.byID {
		clients = append(clients, client)
	}
	slices.SortFunc(clients, func(a, b KeycloakClient) int { return strings.Compare(a.ClientID, b.ClientID) })
	truncated := f.truncated || len(clients) > maxKeycloakListed
	listed := make([]map[string]any, 0, min(len(clients), maxKeycloakListed))
	for _, client := range clients[:min(len(clients), maxKeycloakListed)] {
		listed = append(listed, keycloakView(client))
	}
	return map[string]any{"operation": "keycloak.list_clients", "clients": listed, "truncated": truncated}
}

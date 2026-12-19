package connectortools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// keycloakPageSize is one search page. Keycloak honours first and max on
// 17.0.1 and 26.8.3 alike; the caller bounds how many pages it reads.
const keycloakPageSize = 100

// errKeycloakAmbiguousLookup is an exact lookup that answered more than one
// client under the name. Keycloak keeps clientId unique in a realm, so this
// is a server the connector does not understand, and nothing is resolved.
var errKeycloakAmbiguousLookup = errors.New("connector: the Keycloak lookup answered more than one client")

/*
Lookup resolves one clientId to its client by the exact query, without
search (NT-021, amendment 1). Only a byte-equal clientId counts: the plain
query matches exactly on the versions in use, and anything looser from a
server is not trusted to name the client a person approved.
*/
func (c *HTTPKeycloakClient) Lookup(
	ctx context.Context, cfg KeycloakConfig, access SecretValue, clientID string,
) (KeycloakClient, error) {
	clients, err := c.listClients(ctx, cfg, access, url.Values{"clientId": {clientID}})
	if err != nil {
		return KeycloakClient{}, err
	}
	var found []KeycloakClient
	for _, client := range clients {
		if client.ClientID == clientID {
			found = append(found, client)
		}
	}
	switch len(found) {
	case 0:
		return KeycloakClient{}, errKeycloakClientMissing
	case 1:
		return found[0], nil
	default:
		return KeycloakClient{}, errKeycloakAmbiguousLookup
	}
}

// Search reads one page of Keycloak's clientId search from first. Keycloak
// matches a case-insensitive substring with _ and % as wildcards, so the
// page only narrows the request: the caller decides what is in reach.
func (c *HTTPKeycloakClient) Search(
	ctx context.Context, cfg KeycloakConfig, access SecretValue, prefix string, first int,
) ([]KeycloakClient, error) {
	return c.listClients(ctx, cfg, access, url.Values{
		"clientId": {prefix}, "search": {"true"},
		"first": {strconv.Itoa(first)}, "max": {strconv.Itoa(keycloakPageSize)},
	})
}

func (c *HTTPKeycloakClient) listClients(
	ctx context.Context, cfg KeycloakConfig, access SecretValue, query url.Values,
) ([]KeycloakClient, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		keycloakRealmURL(cfg, true)+"/clients?"+query.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("connector: Keycloak request: %w", err)
	}
	body, err := c.authorized(req, access)
	if err != nil {
		return nil, err
	}
	var decoded []keycloakClientRep
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, fmt.Errorf("connector: Keycloak returned an unusable client list")
	}
	clients := make([]KeycloakClient, 0, len(decoded))
	for _, rep := range decoded {
		client, err := projectKeycloakClient(rep)
		if err != nil {
			return nil, err
		}
		clients = append(clients, client)
	}
	return clients, nil
}

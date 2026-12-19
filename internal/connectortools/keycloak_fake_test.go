package connectortools

import (
	"context"
	"errors"
	"slices"
	"strings"
)

/*
fakeKeycloak answers by internal id and counts every network call, so a guard
that must act before the network can be proven to. An update applies the way
Keycloak 17 does: a false serviceAccountsEnabled removes the service account,
so a body that did not echo the read is caught here too.

Its search behaves like Keycloak's: a case-insensitive substring match, and
noise joins every search's answer the way _ and % widen a real one. A reach
that trusted the search would list what the fake adds.
*/
type fakeKeycloak struct {
	clients   map[string]KeycloakClient
	noise     []KeycloakClient
	tokenErr  error
	clientErr error
	tokens    int
	reads     []string
	lookups   []string
	searches  []string
	secrets   []string
	updates   []KeycloakUpdate
	// updateErr is what the update answers; landed says whether it applied
	// anyway, which is what makes an outcome ambiguous.
	updateErr error
	landed    bool
	// drift runs on the stored client after an update applies: a field the
	// mechanism must not touch, moved by the server.
	drift func(*KeycloakClient)
	// afterLookup runs once the lookup has answered: a rename between the
	// lookup and the preflight read.
	afterLookup func(map[string]KeycloakClient)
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

func (f *fakeKeycloak) Lookup(
	_ context.Context, _ KeycloakConfig, access SecretValue, clientID string,
) (KeycloakClient, error) {
	f.lookups = append(f.lookups, clientID)
	if access.value != "ACCESS" {
		return KeycloakClient{}, errors.New("no access token")
	}
	if f.clientErr != nil {
		return KeycloakClient{}, f.clientErr
	}
	defer func() {
		if f.afterLookup != nil {
			f.afterLookup(f.clients)
		}
	}()
	for _, client := range f.clients {
		if client.ClientID == clientID {
			return client, nil
		}
	}
	return KeycloakClient{}, errKeycloakClientMissing
}

func (f *fakeKeycloak) Search(
	_ context.Context, _ KeycloakConfig, access SecretValue, prefix string, first int,
) ([]KeycloakClient, error) {
	f.searches = append(f.searches, prefix)
	if access.value != "ACCESS" {
		return nil, errors.New("no access token")
	}
	if f.clientErr != nil {
		return nil, f.clientErr
	}
	matched := slices.Clone(f.noise)
	for _, client := range f.clients {
		if strings.Contains(strings.ToLower(client.ClientID), strings.ToLower(prefix)) {
			matched = append(matched, client)
		}
	}
	slices.SortFunc(matched, func(a, b KeycloakClient) int { return strings.Compare(a.ClientID, b.ClientID) })
	if first >= len(matched) {
		return nil, nil
	}
	return matched[first:min(first+keycloakPageSize, len(matched))], nil
}

func (f *fakeKeycloak) calls() int {
	return f.tokens + len(f.reads) + len(f.updates) + len(f.lookups) + len(f.searches)
}

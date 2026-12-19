package connectortools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

/*
KeycloakUpdate is the whole body of a write, and both fields always travel.

Keycloak's update acts on fields the request omits: Keycloak 17 removes the
service account when serviceAccountsEnabled is absent. So the flag is never
omitted; the caller echoes the value it just read (NT-021).
*/
type KeycloakUpdate struct {
	Enabled                bool `json:"enabled"`
	ServiceAccountsEnabled bool `json:"serviceAccountsEnabled"`
}

// UpdateClient sends one update to one client by Keycloak's internal id. The
// error is the status, or the transport's failure; never the remote body.
func (c *HTTPKeycloakClient) UpdateClient(
	ctx context.Context, cfg KeycloakConfig, access SecretValue, id string, update KeycloakUpdate,
) error {
	body, err := json.Marshal(update)
	if err != nil {
		return fmt.Errorf("connector: encode the Keycloak update: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut,
		keycloakRealmURL(cfg, true)+"/clients/"+url.PathEscape(id), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("connector: Keycloak request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	_, err = c.authorized(req, access)
	return err
}

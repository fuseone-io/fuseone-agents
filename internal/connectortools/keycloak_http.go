package connectortools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const maxKeycloakResponseBytes = 1 << 20

// errKeycloakClientMissing is a 404 on a client read: the pinned internal id
// no longer exists. Its own error because a list reports it as a state.
var errKeycloakClientMissing = errors.New("connector: the Keycloak client does not exist")

// keycloakRotationAttributes mark a client under secret rotation. Keycloak
// 26 drops them on every admin update, and with them the previous secret an
// application may still be using (NT-021).
var keycloakRotationAttributes = []string{
	"client.secret.expiration.time",
	"client.secret.rotated",
	"client.secret.rotated.creation.time",
	"client.secret.rotated.expiration.time",
}

// keycloakRemoteError carries the status and nothing else: the remote body
// may hold anything, and an error string reaches logs and run records.
type keycloakRemoteError struct{ status int }

func (e keycloakRemoteError) Error() string {
	return fmt.Sprintf("connector: Keycloak returned status %d", e.status)
}

// KeycloakClient is the fixed projection of one client. The secret, redirect
// URIs and everything else in Keycloak's answer are dropped at decode.
type KeycloakClient struct {
	ID                           string
	ClientID                     string
	Name                         string
	Description                  string
	Enabled                      bool
	ServiceAccountsEnabled       bool
	AuthorizationServicesEnabled bool
	// Rotating is set when any rotation attribute holds a value.
	Rotating bool
	// AttributeKeys are the attribute names, sorted, without their values: a
	// value can be a secret, and a write is checked on the keys alone.
	AttributeKeys []string
}

type HTTPKeycloakClient struct {
	client *http.Client
}

func NewHTTPKeycloakClient(client *http.Client) *HTTPKeycloakClient {
	if client == nil {
		client = guardedHTTPClient()
	}
	clone := *client
	clone.CheckRedirect = func(*http.Request, []*http.Request) error {
		return errors.New("connector: Keycloak redirects are refused")
	}
	if clone.Timeout == 0 || clone.Timeout > 30*time.Second {
		clone.Timeout = 30 * time.Second
	}
	return &HTTPKeycloakClient{client: &clone}
}

func keycloakRealmURL(cfg KeycloakConfig, admin bool) string {
	prefix := "/realms/"
	if admin {
		prefix = "/admin/realms/"
	}
	return keycloakBaseURL(cfg) + prefix + url.PathEscape(cfg.Realm)
}

// Token asks for one access token with the connector's own client
// credentials. Nothing is cached: one token per call, never stored.
func (c *HTTPKeycloakClient) Token(
	ctx context.Context, cfg KeycloakConfig, secret SecretValue,
) (SecretValue, error) {
	if secret.empty() {
		return SecretValue{}, fmt.Errorf("connector: the Keycloak instance has no client secret")
	}
	form := url.Values{
		"grant_type": {"client_credentials"}, "client_id": {cfg.ClientID}, "client_secret": {secret.value},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		keycloakRealmURL(cfg, false)+"/protocol/openid-connect/token", strings.NewReader(form.Encode()))
	if err != nil {
		return SecretValue{}, fmt.Errorf("connector: Keycloak request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	body, err := c.do(req)
	if err != nil {
		return SecretValue{}, err
	}
	var decoded struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil || decoded.AccessToken == "" {
		return SecretValue{}, fmt.Errorf("connector: Keycloak returned no access token")
	}
	return SecretValue{value: decoded.AccessToken}, nil
}

// Client reads one client by Keycloak's internal id.
func (c *HTTPKeycloakClient) Client(
	ctx context.Context, cfg KeycloakConfig, access SecretValue, id string,
) (KeycloakClient, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		keycloakRealmURL(cfg, true)+"/clients/"+url.PathEscape(id), nil)
	if err != nil {
		return KeycloakClient{}, fmt.Errorf("connector: Keycloak request: %w", err)
	}
	body, err := c.authorized(req, access)
	var remote keycloakRemoteError
	if errors.As(err, &remote) && remote.status == http.StatusNotFound {
		return KeycloakClient{}, errKeycloakClientMissing
	}
	if err != nil {
		return KeycloakClient{}, err
	}
	return decodeKeycloakClient(body)
}

// keycloakClientRep is the part of Keycloak's client representation the
// connector reads. Every other field, the secret included, is never decoded.
type keycloakClientRep struct {
	ID                           string                     `json:"id"`
	ClientID                     string                     `json:"clientId"`
	Name                         string                     `json:"name"`
	Description                  string                     `json:"description"`
	Enabled                      bool                       `json:"enabled"`
	ServiceAccountsEnabled       bool                       `json:"serviceAccountsEnabled"`
	AuthorizationServicesEnabled bool                       `json:"authorizationServicesEnabled"`
	Attributes                   map[string]json.RawMessage `json:"attributes"`
}

func decodeKeycloakClient(body []byte) (KeycloakClient, error) {
	var decoded keycloakClientRep
	if err := json.Unmarshal(body, &decoded); err != nil {
		return KeycloakClient{}, fmt.Errorf("connector: Keycloak returned an unusable client")
	}
	return projectKeycloakClient(decoded)
}

func projectKeycloakClient(decoded keycloakClientRep) (KeycloakClient, error) {
	if decoded.ID == "" {
		return KeycloakClient{}, fmt.Errorf("connector: Keycloak returned an unusable client")
	}
	return KeycloakClient{
		ID: decoded.ID, ClientID: decoded.ClientID, Name: decoded.Name, Description: decoded.Description,
		Enabled: decoded.Enabled, ServiceAccountsEnabled: decoded.ServiceAccountsEnabled,
		AuthorizationServicesEnabled: decoded.AuthorizationServicesEnabled,
		Rotating:                     keycloakRotating(decoded.Attributes),
		AttributeKeys:                slices.Sorted(maps.Keys(decoded.Attributes)),
	}, nil
}

func keycloakRotating(attributes map[string]json.RawMessage) bool {
	for _, key := range keycloakRotationAttributes {
		var value string
		raw, ok := attributes[key]
		if !ok {
			continue
		}
		if json.Unmarshal(raw, &value) != nil || strings.TrimSpace(value) != "" {
			return true
		}
	}
	return false
}

func (c *HTTPKeycloakClient) authorized(req *http.Request, access SecretValue) ([]byte, error) {
	if access.empty() {
		return nil, fmt.Errorf("connector: no Keycloak access token")
	}
	req.Header.Set("Authorization", "Bearer "+access.value)
	return c.do(req)
}

// do sends and returns the limited body. Errors never carry a credential or
// the remote body: a status is a status.
func (c *HTTPKeycloakClient) do(req *http.Request) ([]byte, error) {
	req.Header.Set("Accept", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, fmt.Errorf("connector: Keycloak request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		return nil, keycloakRemoteError{status: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxKeycloakResponseBytes+1))
	if err != nil || len(body) > maxKeycloakResponseBytes {
		return nil, fmt.Errorf("connector: Keycloak response unreadable or too large")
	}
	return body, nil
}

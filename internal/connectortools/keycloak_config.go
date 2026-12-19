package connectortools

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/fuseone/agents/internal/netguard"
)

// maxKeycloakManagedClients bounds the managed list: each read asks Keycloak
// once per entry, and a list past this is not a list a person reviewed.
const maxKeycloakManagedClients = 100

const maxKeycloakNameChars = 255

// maxKeycloakPrefixes and maxKeycloakExclusions bound the reach (NT-021,
// amendment 1): every list call searches once per prefix, and a list of
// exclusions past this is not one a person reviewed.
const (
	maxKeycloakPrefixes   = 10
	maxKeycloakExclusions = 100
)

// The rules a reach refuses by, NT-021's fixed vocabulary. The result names
// the rule and never remote text; "unsupported" is answered after the read.
const (
	keycloakOutOfReach = "out_of_reach"
	keycloakExcluded   = "excluded"
	keycloakBuiltIn    = "built_in"
)

/*
keycloakRefusedClients are the clients Keycloak creates in every realm. The
console, the admin CLI and the realm's own management client are how people
reach Keycloak at all; an agent that could switch them off could lock every
administrator out. Refused here and again at call time, whatever the operator
listed.
*/
var keycloakRefusedClients = []string{
	"account", "account-console", "admin-cli", "broker", "realm-management", "security-admin-console",
}

// KeycloakConfig configures one realm's managed clients (NT-021). Everything
// specific to an installation — address, realm, which clients — is here, never
// a constant: the connector ships generic.
type KeycloakConfig struct {
	// BaseURL is the server root as the operator reaches it, context path
	// included: Keycloak 17+ on Quarkus serves at the root, the legacy
	// distribution and some proxies under /auth. Nothing else is appended but
	// /realms/... and /admin/realms/....
	BaseURL string
	// Realm is the only realm this instance reads, and the realm the
	// connector's own client lives in.
	Realm string
	// ClientID is the connector's own confidential client; its secret is the
	// instance's sealed token.
	ClientID string
	// ManagedClients are the clients this instance may touch. Empty means none.
	ManagedClients []KeycloakManagedClient
	// ClientPrefixes put in reach every client whose clientId starts with one
	// of them, byte for byte: Keycloak's clientId is case-sensitive. Empty
	// means no client is in reach.
	ClientPrefixes []string
	// ExcludedClientIDs are exact clientIds kept out of reach whatever the
	// prefixes say, for as long as a client carries that name. They exclude
	// names, not objects: a rename re-evaluates the reach.
	ExcludedClientIDs []string
}

// KeycloakManagedClient pins one client by Keycloak's internal id, which a
// rename does not change, and names the clientId the agent and card use.
type KeycloakManagedClient struct {
	ID       string
	ClientID string
}

var keycloakUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func validateKeycloakConfig(instance Instance) error {
	cfg := instance.Keycloak
	if err := validateKeycloakBaseURL(instance.Name, cfg.BaseURL); err != nil {
		return err
	}
	if err := validateKeycloakRealm(instance.Name, cfg.Realm); err != nil {
		return err
	}
	if !keycloakName(cfg.ClientID) {
		return fmt.Errorf("connector: keycloak %s needs the connector's client id", instance.Name)
	}
	if err := validateKeycloakManaged(instance.Name, cfg); err != nil {
		return err
	}
	if err := validateKeycloakNames(instance.Name, "prefixes", cfg.ClientPrefixes, maxKeycloakPrefixes); err != nil {
		return err
	}
	return validateKeycloakNames(instance.Name, "excluded clients", cfg.ExcludedClientIDs, maxKeycloakExclusions)
}

// validateKeycloakNames holds a list of names to the clientId rule, unique
// and bounded. Nothing narrower: a prefix that also starts a built-in is
// accepted, because the built-ins are refused per call.
func validateKeycloakNames(name, what string, names []string, limit int) error {
	if len(names) > limit {
		return fmt.Errorf("connector: keycloak %s takes at most %d %s", name, limit, what)
	}
	seen := make(map[string]bool, len(names))
	for _, value := range names {
		if !keycloakName(value) {
			return fmt.Errorf("connector: keycloak %s %s need a name without surrounding space or control characters", name, what)
		}
		if seen[value] {
			return fmt.Errorf("connector: keycloak %s lists %q twice in its %s", name, value, what)
		}
		seen[value] = true
	}
	return nil
}

func validateKeycloakBaseURL(name, raw string) error {
	if err := netguard.ValidateHTTPURL(raw); err != nil {
		if errors.Is(err, netguard.ErrBlockedAddress) {
			return fmt.Errorf("connector: keycloak %s address cannot target cloud metadata or link-local networks", name)
		}
		return fmt.Errorf("connector: keycloak %s needs an http or https base url", name)
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return fmt.Errorf("connector: keycloak %s base url cannot carry credentials, a query or a fragment", name)
	}
	return nil
}

/*
validateKeycloakRealm refuses master and anything a path could misread.

master is where Keycloak's own administration lives, including the clients
that administer every other realm; NT-021 keeps it out entirely. The realm is
path-escaped where it is used, but "." and ".." survive escaping and a proxy
may resolve them, so they are refused here.
*/
func validateKeycloakRealm(name, realm string) error {
	switch {
	case !keycloakName(realm), strings.Contains(realm, "/"), realm == ".", realm == "..":
		return fmt.Errorf("connector: keycloak %s needs a realm name", name)
	case strings.EqualFold(realm, "master"):
		return fmt.Errorf("connector: keycloak %s cannot manage the master realm", name)
	}
	return nil
}

func validateKeycloakManaged(name string, cfg KeycloakConfig) error {
	if len(cfg.ManagedClients) > maxKeycloakManagedClients {
		return fmt.Errorf("connector: keycloak %s manages at most %d clients", name, maxKeycloakManagedClients)
	}
	ids, clientIDs := map[string]bool{}, map[string]bool{}
	for _, managed := range cfg.ManagedClients {
		id := strings.ToLower(managed.ID)
		switch {
		case !keycloakUUID.MatchString(managed.ID):
			return fmt.Errorf("connector: keycloak %s managed client needs Keycloak's internal id", name)
		case !keycloakName(managed.ClientID):
			return fmt.Errorf("connector: keycloak %s managed client needs a client id", name)
		case ids[id] || clientIDs[managed.ClientID]:
			return fmt.Errorf("connector: keycloak %s lists client %q twice", name, managed.ClientID)
		case keycloakRefused(cfg, managed.ClientID):
			return fmt.Errorf("connector: keycloak %s cannot manage client %q", name, managed.ClientID)
		}
		ids[id], clientIDs[managed.ClientID] = true, true
	}
	return nil
}

// keycloakRefused is the call-time and save-time refusal: a built-in client,
// or the connector's own client, which the connector must never act on.
func keycloakRefused(cfg KeycloakConfig, clientID string) bool {
	if clientID == cfg.ClientID {
		return true
	}
	for _, refused := range keycloakRefusedClients {
		if clientID == refused {
			return true
		}
	}
	return false
}

/*
keycloakReach answers the rule that keeps a clientId out of reach, or "" when
it is in reach (NT-021, amendment 1). Always refused comes first, so a
built-in that also matches a prefix and an exclusion reports what can never
change; the prefix is compared byte for byte, as Keycloak compares clientIds.
*/
func keycloakReach(cfg KeycloakConfig, clientID string) string {
	switch {
	case keycloakRefused(cfg, clientID):
		return keycloakBuiltIn
	case slices.Contains(cfg.ExcludedClientIDs, clientID):
		return keycloakExcluded
	}
	for _, prefix := range cfg.ClientPrefixes {
		if strings.HasPrefix(clientID, prefix) {
			return ""
		}
	}
	return keycloakOutOfReach
}

// keycloakName is a non-empty name with no surrounding space and no control
// character. Client ids may be URLs (SAML), so nothing narrower is assumed.
func keycloakName(s string) bool {
	if s == "" || s != strings.TrimSpace(s) || len(s) > maxKeycloakNameChars {
		return false
	}
	return !strings.ContainsFunc(s, unicode.IsControl)
}

// keycloakBaseURL is the configured root, context path kept, slash trimmed.
func keycloakBaseURL(cfg KeycloakConfig) string {
	return strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
}

// managed finds the entry the agent named. The clientId is how the model
// names a client; the internal id is what every request then targets.
func (c KeycloakConfig) managed(clientID string) (KeycloakManagedClient, bool) {
	for _, entry := range c.ManagedClients {
		if entry.ClientID == clientID {
			return entry, true
		}
	}
	return KeycloakManagedClient{}, false
}

func storedKeycloak(cfg *KeycloakConfig) KeycloakConfig {
	if cfg == nil {
		return KeycloakConfig{}
	}
	return *cfg
}

func keycloakToStore(cfg KeycloakConfig) *KeycloakConfig {
	if cfg.BaseURL == "" && cfg.Realm == "" && cfg.ClientID == "" && len(cfg.ManagedClients) == 0 &&
		len(cfg.ClientPrefixes) == 0 && len(cfg.ExcludedClientIDs) == 0 {
		return nil
	}
	return &cfg
}

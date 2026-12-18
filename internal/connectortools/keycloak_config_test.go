package connectortools

import (
	"fmt"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/settings"
)

const (
	kcPortalID  = "6f1c2a8e-3b4d-4e5f-8a9b-0c1d2e3f4a5b"
	kcBillingID = "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"
)

func validKeycloakInstance() Instance {
	return Instance{
		Connector: "keycloak", Name: "sso", Enabled: true, Token: "CANARY-secret",
		Keycloak: KeycloakConfig{
			BaseURL: "https://sso.example/auth", Realm: "customers", ClientID: "fuseone-agent",
			ManagedClients: []KeycloakManagedClient{
				{ID: kcPortalID, ClientID: "portal"},
				{ID: kcBillingID, ClientID: "billing-api"},
			},
		},
	}
}

func TestValidateKeycloakConfig_eitherBaseURLShape_accepted(t *testing.T) {
	t.Parallel()
	for _, base := range []string{"https://sso.example/auth", "https://sso.example", "http://keycloak.iam.svc:8080/"} {
		instance := validKeycloakInstance()
		instance.Keycloak.BaseURL = base
		if err := ValidateInstance(instance); err != nil {
			t.Fatalf("%s: %v", base, err)
		}
	}
}

func TestValidateKeycloakConfig_badConfiguration_refused(t *testing.T) {
	t.Parallel()
	tooMany := make([]KeycloakManagedClient, maxKeycloakManagedClients+1)
	for i := range tooMany {
		tooMany[i] = KeycloakManagedClient{
			ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", i), ClientID: fmt.Sprintf("app-%d", i),
		}
	}
	cases := map[string]func(*KeycloakConfig){
		"no base url":              func(c *KeycloakConfig) { c.BaseURL = "" },
		"base url with userinfo":   func(c *KeycloakConfig) { c.BaseURL = "https://u:p@sso.example" },
		"base url with query":      func(c *KeycloakConfig) { c.BaseURL = "https://sso.example?x=1" },
		"base url with fragment":   func(c *KeycloakConfig) { c.BaseURL = "https://sso.example#x" },
		"base url not http":        func(c *KeycloakConfig) { c.BaseURL = "ftp://sso.example" },
		"base url cloud metadata":  func(c *KeycloakConfig) { c.BaseURL = "http://169.254.169.254" },
		"no realm":                 func(c *KeycloakConfig) { c.Realm = " " },
		"master realm":             func(c *KeycloakConfig) { c.Realm = "master" },
		"master realm, any case":   func(c *KeycloakConfig) { c.Realm = "Master" },
		"realm with a slash":       func(c *KeycloakConfig) { c.Realm = "customers/../master" },
		"realm with spaces around": func(c *KeycloakConfig) { c.Realm = " customers" },
		"no client id":             func(c *KeycloakConfig) { c.ClientID = "" },
		"managed id not a uuid":    func(c *KeycloakConfig) { c.ManagedClients[0].ID = "portal" },
		"managed client id empty":  func(c *KeycloakConfig) { c.ManagedClients[0].ClientID = "" },
		"managed id twice": func(c *KeycloakConfig) {
			c.ManagedClients[1].ID = c.ManagedClients[0].ID
		},
		"managed id twice, other case": func(c *KeycloakConfig) {
			c.ManagedClients[1].ID = strings.ToUpper(c.ManagedClients[0].ID)
		},
		"managed client id twice": func(c *KeycloakConfig) {
			c.ManagedClients[1].ClientID = c.ManagedClients[0].ClientID
		},
		"managed is the connector itself": func(c *KeycloakConfig) {
			c.ManagedClients[0].ClientID = c.ClientID
		},
		"too many managed": func(c *KeycloakConfig) { c.ManagedClients = tooMany },
	}
	for _, builtin := range keycloakRefusedClients {
		cases["managed built-in "+builtin] = func(c *KeycloakConfig) { c.ManagedClients[0].ClientID = builtin }
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			instance := validKeycloakInstance()
			instance.Keycloak.ManagedClients = append([]KeycloakManagedClient(nil), instance.Keycloak.ManagedClients...)
			mutate(&instance.Keycloak)
			if err := ValidateInstance(instance); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}

func TestValidateKeycloakConfig_emptyManagedList_accepted(t *testing.T) {
	t.Parallel()
	instance := validKeycloakInstance()
	instance.Keycloak.ManagedClients = nil
	if err := ValidateInstance(instance); err != nil {
		t.Fatalf("an instance that manages nothing yet: %v", err)
	}
}

func TestValidateKeycloakConfig_noToken_refused(t *testing.T) {
	t.Parallel()
	instance := validKeycloakInstance()
	instance.Token = ""
	if err := ValidateInstance(instance); err == nil {
		t.Fatal("a keycloak instance without its client secret was accepted")
	}
}

func TestKeycloakBaseURL_keepsTheContextPath_trimsTheSlash(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"https://sso.example/auth/": "https://sso.example/auth",
		"https://sso.example":       "https://sso.example",
		" https://sso.example/ ":    "https://sso.example",
	}
	for in, want := range cases {
		if got := keycloakBaseURL(KeycloakConfig{BaseURL: in}); got != want {
			t.Fatalf("%q: got %q, want %q", in, got, want)
		}
	}
}

// The journey from the stored row: a config that dies in a conversion is a
// connector that validates in tests and is empty in production.
func TestKeycloakConfig_settingRoundTrip_keepsEveryField(t *testing.T) {
	t.Parallel()
	instance := validKeycloakInstance()
	value, err := SettingValue(instance)
	if err != nil {
		t.Fatalf("SettingValue: %v", err)
	}
	if strings.Contains(string(value), "CANARY") {
		t.Fatalf("the secret reached the stored value: %s", value)
	}
	back, err := SettingInstance(settings.Setting{
		Name: "sso", Value: value, Enabled: true, ScopeKind: settings.ScopeInstallation, HasSecret: true,
	})
	if err != nil {
		t.Fatalf("SettingInstance: %v", err)
	}
	got, want := back.Keycloak, instance.Keycloak
	if got.BaseURL != want.BaseURL || got.Realm != want.Realm || got.ClientID != want.ClientID ||
		len(got.ManagedClients) != 2 || got.ManagedClients[1] != want.ManagedClients[1] {
		t.Fatalf("round trip = %+v, want %+v", got, want)
	}
}

func TestKeycloakConfig_otherConnectors_storeNoKeycloakObject(t *testing.T) {
	t.Parallel()
	value, err := SettingValue(validElasticsearchInstance())
	if err != nil {
		t.Fatalf("SettingValue: %v", err)
	}
	if strings.Contains(string(value), "keycloak") {
		t.Fatalf("an elasticsearch instance stored a keycloak object: %s", value)
	}
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/githubapp/githubapptest"
	"github.com/fuseone/agents/internal/httpapi"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/policy"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/testdb"
	"github.com/fuseone/agents/internal/vault"
)

/*
What a declarative client does to a resource it manages (#268): PUT it, GET it,
PUT what GET answered, and expect that to have changed nothing.

Through the router serve mounts and the stores serve builds, because a field
dies in the conversions: a handler test against a fake holds the right value in
the fake, and passes while the real row has lost it. A difference a client
cannot explain reads to it as permanent drift, so each case names every field
GET answers differently from what PUT was given.
*/
type readBack struct {
	name string
	// path is the resource, under the API's base.
	path string
	// sealed is the settings kind holding the row's secrets. Empty for a case
	// that stores none.
	sealed settings.Kind
	// key is the row's name in that kind.
	key  string
	body map[string]any
	// writeOnly is every accepted field GET cannot return, and the field that
	// reports one is stored.
	writeOnly map[string]string
	// normalised is every accepted field stored as something other than what
	// was sent, and what GET answers instead. Nil means GET leaves it out.
	normalised map[string]any
	// secrets must appear in no response and survive the second PUT.
	secrets []string
}

// readBackMeta says who last wrote and when, not what the resource is. A write that
// changes nothing leaves it where it was; walk checks that separately, because a
// first write has to be compared without it.
var readBackMeta = []string{"updatedAt", "updatedBy"}

type readBackWorld struct {
	route http.Handler
	store *settings.Store
}

func newReadBackWorld(t *testing.T) *readBackWorld {
	t.Helper()
	return readBackWorldOn(t, testdb.Pool(t))
}

func readBackWorldOn(t *testing.T, pool *pgxpool.Pool) *readBackWorld {
	t.Helper()
	v, err := vault.New(make([]byte, 32), "test")
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	store := settings.NewStore(pool, v)
	api := httpapi.NewServer(ledger.NewMemory(), "test").
		WithAdministration(admin.NewCurator(pool), nil, admin.NewIntegrations(pool, store)).
		WithChannels(admin.NewChannels(pool, store, readBackDrivers{}), nil).
		WithConnectorInstances(admin.NewConnectorInstances(pool, store)).
		WithPolicies(policy.NewStore(pool)).
		WithPeople(readBackPeople{})
	return &readBackWorld{route: apiHandlerFor(api), store: store}
}

// readBackPeople is the directory these journeys link accounts to: Ana, enabled, as a
// link names somebody the directory has, which production always wires.
type readBackPeople struct{}

func (readBackPeople) People(context.Context) ([]domain.Person, error) {
	return []domain.Person{{ID: "usr_ana", Display: "Ana", Kind: domain.PrincipalUser}}, nil
}

func (readBackPeople) SetGrants(context.Context, string, []domain.Grant, string) error {
	return errors.New("read-back journeys change no grants")
}

func (readBackPeople) RemoveLocal(context.Context, auth.Removal) error {
	return errors.New("read-back journeys remove nobody")
}

type readBackDrivers struct{}

func (readBackDrivers) Kinds() []string { return []string{"slack"} }

// send acts as somebody who holds every authority these writes can ask for:
// this walks what the resource does, and who may do it is held in httpapi.
func (w *readBackWorld) send(t *testing.T, method, path string, body any) (int, []byte) {
	t.Helper()
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			t.Fatalf("encode: %v", err)
		}
	}
	// Not cancelled with the test: cleanups run after t.Context() ends, and a
	// removal that fails on a cancelled context leaves a rule in force for
	// every other journey sharing this database.
	ctx := context.WithoutCancel(t.Context())
	req := httptest.NewRequestWithContext(ctx, method, "/api/v1"+path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(auth.WithPrincipal(req.Context(), domain.Principal{
		ID: "usr_ana", Kind: domain.PrincipalUser,
		Grants: []domain.Grant{{Scope: domain.Scope{Company: domain.Installation}, Role: domain.RoleAdmin}},
	}))
	rec := httptest.NewRecorder()
	w.route.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

func (w *readBackWorld) put(t *testing.T, path string, body any) {
	t.Helper()
	if code, answer := w.send(t, http.MethodPut, path, body); code >= 300 {
		t.Fatalf("PUT %s = %d: %s", path, code, answer)
	}
}

func (w *readBackWorld) get(t *testing.T, path string) (map[string]any, []byte) {
	t.Helper()
	code, raw := w.send(t, http.MethodGet, path, nil)
	if code != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", path, code, raw)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return out, raw
}

// sealedHalf opens the row's secrets. Empty for a case that stores none.
func (w *readBackWorld) sealedHalf(t *testing.T, c readBack) string {
	t.Helper()
	if c.sealed == "" {
		return ""
	}
	// By name: every kind sealed here has names unique across scopes (0108),
	// so an area's row is found where it lives.
	row, err := w.store.RevealNamed(t.Context(), c.sealed, c.key)
	if err != nil {
		t.Fatalf("reveal %s: %v", c.key, err)
	}
	return row.Secret
}

// removeAtTheEnd keeps the resource off the journeys sharing this database, even
// when the walk fails halfway. A policy left behind would decide their calls.
func (w *readBackWorld) removeAtTheEnd(t *testing.T, path string) {
	t.Helper()
	t.Cleanup(func() {
		if code, answer := w.send(t, http.MethodDelete, path, nil); code >= 300 {
			t.Errorf("clean up %s = %d: %s", path, code, answer)
		}
	})
}

func (w *readBackWorld) walk(t *testing.T, c readBack) {
	t.Helper()
	w.removeAtTheEnd(t, c.path)

	w.put(t, c.path, c.body)
	first, raw := w.get(t, c.path)
	assertReadsBackWhatWasAccepted(t, c, first)
	assertNoSecretIn(t, c, raw)
	assertNothingIsNull(t, first)

	sealed := w.sealedHalf(t, c)
	for _, secret := range c.secrets {
		if !strings.Contains(sealed, secret) {
			t.Fatalf("%q was never stored, so nothing here proves it survives", secret)
		}
	}

	w.put(t, c.path, first)
	second, raw := w.get(t, c.path)
	assertNoSecretIn(t, c, raw)
	if a, b := withoutMeta(first), withoutMeta(second); !reflect.DeepEqual(a, b) {
		t.Errorf("putting back what GET answered changed it\n before: %v\n  after: %v", a, b)
	}
	for _, field := range readBackMeta {
		if first[field] != second[field] {
			t.Errorf("putting back what GET answered moved %s: %v, then %v", field, first[field], second[field])
		}
	}
	if after := w.sealedHalf(t, c); after != sealed {
		t.Error("putting back what GET answered changed the stored secrets")
	}

	if code, answer := w.send(t, http.MethodDelete, c.path, nil); code >= 300 {
		t.Fatalf("DELETE %s = %d: %s", c.path, code, answer)
	}
	if code, answer := w.send(t, http.MethodGet, c.path, nil); code != http.StatusNotFound {
		t.Errorf("GET after DELETE = %d: %s; want 404", code, answer)
	}
}

func assertReadsBackWhatWasAccepted(t *testing.T, c readBack, got map[string]any) {
	t.Helper()
	for field, want := range roundTrip(t, c.body) {
		if presence, secret := c.writeOnly[field]; secret {
			if _, leaked := got[field]; leaked {
				t.Errorf("%s is write-only and GET returned it", field)
			}
			if got[presence] != true {
				t.Errorf("%s was stored and %s = %v, want true", field, presence, got[presence])
			}
			continue
		}
		if stored, differs := c.normalised[field]; differs {
			want = roundTrip(t, map[string]any{field: stored})[field]
		}
		if have := got[field]; !reflect.DeepEqual(have, want) {
			t.Errorf("%s: GET = %#v, want %#v", field, have, want)
		}
	}
}

func assertNoSecretIn(t *testing.T, c readBack, raw []byte) {
	t.Helper()
	for _, secret := range c.secrets {
		if strings.Contains(string(raw), secret) {
			t.Errorf("a response carries %q: %s", secret, raw)
		}
	}
}

// assertEveryAcceptedFieldIsWalked reads the contract rather than trusting the
// table: a field added to a PUT later has to be walked here, or written down as
// one GET cannot return, before this passes. That is the moment somebody decides
// whether a client can read it back.
func assertEveryAcceptedFieldIsWalked(t *testing.T, path string, cases []readBack) {
	t.Helper()
	spec, err := openapi.GetSwagger()
	if err != nil {
		t.Fatalf("read the contract: %v", err)
	}
	item := spec.Paths.Find(path)
	if item == nil || item.Put == nil {
		t.Fatalf("the contract has no PUT %s", path)
	}
	body := item.Put.RequestBody.Value.Content.Get("application/json").Schema.Value
	if len(body.Properties) == 0 {
		t.Fatalf("PUT %s declares no fields, so nothing here checks anything", path)
	}
	walked := map[string]bool{}
	for _, c := range cases {
		for field := range c.body {
			walked[field] = true
		}
	}
	for field := range body.Properties {
		if !walked[field] {
			t.Errorf("PUT %s accepts %s and no case walks it", path, field)
		}
	}
}

// A field is present or absent. The schema has no null for a client to compare
// with, and decoding cannot tell the two apart in the assertions above.
func assertNothingIsNull(t *testing.T, got map[string]any) {
	t.Helper()
	for field, value := range got {
		if value == nil {
			t.Errorf("%s is null", field)
		}
	}
}

func withoutMeta(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for field, value := range in {
		out[field] = value
	}
	for _, field := range readBackMeta {
		delete(out, field)
	}
	return out
}

// roundTrip gives a literal the types decoding gives a response.
func roundTrip(t *testing.T, in map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return out
}

func TestReadBack_policy_putWhatGetAnsweredChangesNothing(t *testing.T) {
	world := newReadBackWorld(t)
	const base = "/policies/"
	cases := []readBack{{
		name: "every field, reaching named scopes and agents, switched off",
		path: base + "READBACK-FULL",
		body: map[string]any{
			"name": "No bulk export", "owner": "Security", "reason": "Ask the data owner first.",
			"resource": "crm.*", "effects": []string{"write", "destructive"},
			"reach":  "scopes",
			"scopes": []map[string]any{{"company": "acme", "area": "finance"}, {"company": "acme", "area": ""}},
			"agents": []string{"triage", "developer"},
			"conditions": []map[string]any{
				{"field": "tool.id", "op": "eq", "value": "crm.export"},
				{"field": "args.limit", "op": "gt", "value": "100"},
			},
			"effect": "escalate", "mode": "enforce", "enabled": false,
		},
	}, {
		name: "an empty resource covers every tool, and says so",
		path: base + "READBACK-ANY",
		body: map[string]any{
			"name": "Watch everything", "resource": "", "effect": "deny", "mode": "monitor",
			"effects": []string{}, "scopes": []map[string]any{}, "agents": []string{}, "conditions": []map[string]any{},
		},
		normalised: map[string]any{"resource": "*"},
	}}
	assertEveryAcceptedFieldIsWalked(t, base+"{code}", cases)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { world.walk(t, c) })
	}
}

// Every decision records the set's hash. Putting a rule back unchanged has to
// name the same rules, or a client reconciling on a schedule would make every
// decision after it look like it ran under a different policy.
func TestReadBack_policy_puttingTheAnswerBack_keepsTheHashAndWhatThePutAnswered(t *testing.T) {
	world := newReadBackWorld(t)
	const path = "/policies/READBACK-HASH"
	world.removeAtTheEnd(t, path)

	written := func(body any) (map[string]any, string) {
		t.Helper()
		code, raw := world.send(t, http.MethodPut, path, body)
		if code != http.StatusOK {
			t.Fatalf("PUT = %d: %s", code, raw)
		}
		var out struct {
			Policy     map[string]any `json:"policy"`
			PolicyHash string         `json:"policyHash"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
		return out.Policy, out.PolicyHash
	}

	answered, hash := written(map[string]any{"name": "Rule", "effect": "deny", "mode": "enforce"})
	read, _ := world.get(t, path)
	if !reflect.DeepEqual(answered, read) {
		t.Errorf("PUT and GET answer different things\n  put: %v\n  get: %v", answered, read)
	}
	if _, again := written(read); again != hash {
		t.Errorf("hash = %s after an unchanged PUT, want %s", again, hash)
	}
}

func TestReadBack_channel_putWhatGetAnsweredChangesNothing(t *testing.T) {
	world := newReadBackWorld(t)
	const base = "/admin/channels/"
	cases := []readBack{{
		name: "inbound over HTTP, switched off",
		path: base + "readback-http", sealed: channel.KindChannel, key: "readback-http",
		body: map[string]any{
			"kind": "slack", "workspace": "Readback", "deliveryMode": "http",
			"token": "readback-bot-secret", "signingSecret": "readback-signing-secret",
			"enabled": false,
		},
		writeOnly: map[string]string{"token": "hasCredential", "signingSecret": "hasSigning"},
		secrets:   []string{"readback-bot-secret", "readback-signing-secret"},
	}, {
		name: "inbound over Socket Mode",
		path: base + "readback-socket", sealed: channel.KindChannel, key: "readback-socket",
		body: map[string]any{
			"kind": "slack", "deliveryMode": "socket",
			"token": "readback-bot-secret", "appToken": "readback-app-secret",
		},
		writeOnly: map[string]string{"token": "hasCredential", "appToken": "hasAppToken"},
		secrets:   []string{"readback-bot-secret", "readback-app-secret"},
	}, {
		name: "posting only, the fewest fields it can take",
		path: base + "readback-bare",
		body: map[string]any{"kind": "slack"},
	}, {
		// NT-019 phase 4: an area's connection, named by where it is stored.
		name: "a connection stored in an area",
		path: base + "readback-area-slack", sealed: channel.KindChannel, key: "readback-area-slack",
		body: map[string]any{
			"scopeKind": "area", "company": "acme", "area": "cx",
			"kind": "slack", "deliveryMode": "http",
			"token": "readback-area-bot-secret", "signingSecret": "readback-area-signing-secret",
		},
		writeOnly: map[string]string{"token": "hasCredential", "signingSecret": "hasSigning"},
		secrets:   []string{"readback-area-bot-secret", "readback-area-signing-secret"},
	}}
	assertEveryAcceptedFieldIsWalked(t, base+"{name}", cases)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { world.walk(t, c) })
	}
}

// A conversation and an identity have PUTs of their own and travel in the
// answer. Sent back, the connection's PUT has to ignore them, neither losing
// them nor treating them as an edit.
func TestReadBack_channel_whatIsAttachedSurvivesPuttingTheAnswerBack(t *testing.T) {
	world := newReadBackWorld(t)
	const path = "/admin/channels/readback-attached"
	world.removeAtTheEnd(t, path)
	// Its own removal: taking the connection away leaves the binding in place.
	world.removeAtTheEnd(t, path+"/identities/U-READBACK")

	world.put(t, path, map[string]any{"kind": "slack", "token": "readback-bot-secret"})
	world.put(t, path+"/conversations/C-READBACK", map[string]any{
		"company": "default", "area": "platform", "label": "Readback",
	})
	world.put(t, path+"/identities/U-READBACK", map[string]any{"principal": "usr_ana"})

	first, _ := world.get(t, path)
	if rooms, _ := first["conversations"].([]any); len(rooms) != 1 {
		t.Fatalf("conversations = %v, want the one attached", first["conversations"])
	}
	if bound, _ := first["identities"].([]any); len(bound) != 1 {
		t.Fatalf("identities = %v, want the one attached", first["identities"])
	}

	world.put(t, path, first)
	second, _ := world.get(t, path)
	if a, b := withoutMeta(first), withoutMeta(second); !reflect.DeepEqual(a, b) {
		t.Errorf("putting back what GET answered changed it\n before: %v\n  after: %v", a, b)
	}
}

func TestReadBack_modelProvider_putWhatGetAnsweredChangesNothing(t *testing.T) {
	world := newReadBackWorld(t)
	const base = "/admin/integrations/providers/"
	cases := []readBack{{
		name: "an endpoint only this installation knows, switched off",
		path: base + "readback-gateway", sealed: settings.KindModelProvider, key: "readback-gateway",
		body: map[string]any{
			"kind": "openai_compatible", "baseUrl": "https://models.example.test/v1",
			"models":               []string{"model-a", "model-b"},
			"autoToolChoiceModels": []string{"model-b"},
			"apiKey":               "readback-provider-secret",
			"enabled":              false,
		},
		writeOnly: map[string]string{"apiKey": "hasKey"},
		secrets:   []string{"readback-provider-secret"},
	}, {
		// Switched on too: a switched-off row's key is never opened, so a read
		// that leaked what it opened would pass on that case alone.
		name: "an endpoint in use, whose key is open in this process",
		path: base + "readback-in-use", sealed: settings.KindModelProvider, key: "readback-in-use",
		body: map[string]any{
			"kind": "openai_compatible", "baseUrl": "https://models.example.test/v1",
			"apiKey": "readback-in-use-secret", "enabled": true,
		},
		writeOnly: map[string]string{"apiKey": "hasKey"},
		secrets:   []string{"readback-in-use-secret"},
	}, {
		name: "a pasted list is stored clean",
		path: base + "readback-pasted",
		body: map[string]any{
			"kind": "openai_compatible", "baseUrl": "https://models.example.test/v1",
			"models":               []string{" model-a ", "", "model-a", "model-b"},
			"autoToolChoiceModels": []string{"model-b", "model-b"},
		},
		normalised: map[string]any{
			"models": []string{"model-a", "model-b"}, "autoToolChoiceModels": []string{"model-b"},
		},
	}, {
		name: "a vendor whose client knows its own address",
		path: base + "readback-vendor",
		body: map[string]any{"kind": "anthropic"},
	}, {
		// NT-019 phase 3: an area's provider, named by where it is stored.
		name: "an endpoint stored in an area",
		path: base + "readback-area-llm", sealed: settings.KindModelProvider, key: "readback-area-llm",
		body: map[string]any{
			"scopeKind": "area", "company": "acme", "area": "cx",
			"kind": "openai_compatible", "baseUrl": "https://models.example.test/v1",
			"apiKey": "readback-area-llm-secret", "enabled": true,
		},
		writeOnly: map[string]string{"apiKey": "hasKey"},
		secrets:   []string{"readback-area-llm-secret"},
	}}
	assertEveryAcceptedFieldIsWalked(t, base+"{name}", cases)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { world.walk(t, c) })
	}
}

func TestReadBack_mcpServer_putWhatGetAnsweredChangesNothing(t *testing.T) {
	world := newReadBackWorld(t)
	// An area's server is written only inside its scope's egress policy.
	world.put(t, "/admin/integrations/mcp-egress-policies", map[string]any{
		"company": "acme", "area": "cx", "origins": []string{"https://mcp.example.test"},
	})
	t.Cleanup(func() {
		world.send(t, http.MethodDelete, "/admin/integrations/mcp-egress-policies?company=acme&area=cx", nil)
	})
	const base = "/admin/integrations/mcp-servers/"
	cases := []readBack{{
		name: "remote with a bearer token and every tuning field",
		path: base + "readback-remote", sealed: settings.KindMCPServer, key: "readback-remote",
		body: map[string]any{
			"transport": "http", "url": "https://mcp.example.test/mcp", "protocolMode": "legacy",
			"token":              "readback-bearer-secret",
			"surface":            []string{"search", "fetch"},
			"rateLimit":          map[string]any{"ratePerSecond": 2.5, "burst": 5},
			"callTimeoutSeconds": 90,
			"cache":              map[string]any{"ttlSeconds": 30, "maxEntries": 10},
			"enabled":            false,
		},
		writeOnly: map[string]string{"token": "hasSecret"},
		secrets:   []string{"readback-bearer-secret"},
	}, {
		// NT-019: an area's server, named by where it is stored.
		name: "remote, stored in an area",
		path: base + "readback-area", sealed: settings.KindMCPServer, key: "readback-area",
		body: map[string]any{
			"scopeKind": "area", "company": "acme", "area": "cx",
			"transport": "http", "url": "https://mcp.example.test/mcp", "token": "readback-area-secret",
		},
		writeOnly: map[string]string{"token": "hasSecret"},
		secrets:   []string{"readback-area-secret"},
	}, {
		name: "remote with headers and a surface chosen as empty",
		path: base + "readback-headers", sealed: settings.KindMCPServer, key: "readback-headers",
		body: map[string]any{
			"transport": "http", "url": "https://mcp.example.test/mcp",
			"headers": map[string]string{"Api-Key": "readback-header-secret"},
			"surface": []string{},
		},
		writeOnly: map[string]string{"headers": "hasSecret"},
		secrets:   []string{"readback-header-secret"},
	}, {
		name: "remote with an OAuth grant",
		path: base + "readback-oauth", sealed: settings.KindMCPServer, key: "readback-oauth",
		body: map[string]any{
			"transport": "http", "url": "https://mcp.example.test/mcp",
			"oauth": map[string]any{
				"accessToken": "readback-access-secret", "refreshToken": "readback-refresh-secret",
				"clientSecret": "readback-client-secret", "tokenURL": "https://idp.example.test/token",
				"clientID": "readback-client", "scopes": []string{"read"},
			},
		},
		writeOnly: map[string]string{"oauth": "hasOAuth"},
		secrets:   []string{"readback-access-secret", "readback-refresh-secret", "readback-client-secret"},
	}, {
		name: "remote as a GitHub App, with the headers that configure it",
		path: base + "readback-app", sealed: settings.KindMCPServer, key: "readback-app",
		body: map[string]any{
			"transport": "http", "url": "https://mcp.example.test/mcp",
			"headers": map[string]string{"X-MCP-Toolsets": "readback-toolset"},
			"githubApp": map[string]any{
				"appId": 11, "installationId": 22, "privateKey": githubapptest.New(t, 11, 22).PKCS1(),
				"repositories": []string{"one", "two"}, "apiBaseURL": "https://ghe.example.test/api/v3",
			},
		},
		writeOnly: map[string]string{"headers": "hasSecret"},
		normalised: map[string]any{"githubApp": map[string]any{
			"appId": 11, "installationId": 22, "hasPrivateKey": true,
			"repositories": []string{"one", "two"}, "apiBaseURL": "https://ghe.example.test/api/v3",
		}},
		secrets: []string{"PRIVATE KEY", "readback-toolset"},
	}, {
		// The sign-in's client secret is sealed in a row of its own, beside
		// the server; the read answers the rest, and says the secret is held.
		name: "remote people sign in to from their browser",
		path: base + "readback-signin", sealed: settings.KindMCPOAuthLogin, key: "readback-signin",
		body: map[string]any{
			"transport": "http", "url": "https://mcp.example.test/mcp",
			"oauthLogin": map[string]any{
				"clientID": "readback-agents", "clientSecret": "readback-login-secret",
				"scopes": []string{"openid"}, "tokenURL": "https://mcp.example.test/token",
			},
		},
		normalised: map[string]any{"oauthLogin": map[string]any{
			"clientID": "readback-agents", "scopes": []string{"openid"}, "tokenURL": "https://mcp.example.test/token",
			"tokenAuthMethod": "client_secret_basic", "hasClientSecret": true,
		}},
		secrets: []string{"readback-login-secret"},
	}, {
		name: "local process with variables, a file and proxied egress",
		path: base + "readback-local", sealed: settings.KindMCPServer, key: "readback-local",
		body: map[string]any{
			"transport": "stdio", "command": "readback-server", "args": []string{"--stdio", "--verbose"},
			"acceptsLocalExecution": true,
			"env":                   map[string]string{"READBACK_KEY": "readback-env-secret"},
			"configFile":            "readback-file-secret",
			"configFileEnv":         "READBACK_CONFIG",
			"stdioEgress": map[string]any{
				"mode": "proxied",
				"allowedDestinations": []map[string]any{
					{"host": "Api.Example.Test", "port": 443},
					{"host": "api.example.test", "port": 443},
				},
			},
		},
		writeOnly: map[string]string{"env": "hasVariables", "configFile": "hasConfigFile"},
		// A hostname is stored in one spelling, once.
		normalised: map[string]any{"stdioEgress": map[string]any{
			"mode":                "proxied",
			"allowedDestinations": []map[string]any{{"host": "api.example.test", "port": 443}},
		}},
		secrets: []string{"readback-env-secret", "readback-file-secret"},
	}, {
		name: "the fewest fields a local process can take",
		path: base + "readback-bare",
		body: map[string]any{"command": "readback-server", "acceptsLocalExecution": true},
	}, {
		name: "fields that switch something off, which GET then leaves out",
		path: base + "readback-off",
		body: map[string]any{
			"transport": "stdio", "command": "readback-server", "acceptsLocalExecution": true,
			"rateLimit":          map[string]any{"ratePerSecond": 0, "burst": 0},
			"cache":              map[string]any{"ttlSeconds": 0, "maxEntries": 0},
			"callTimeoutSeconds": 0,
			"stdioEgress":        map[string]any{"mode": "inherit"},
			"args":               []string{},
		},
		normalised: map[string]any{
			"rateLimit": nil, "cache": nil, "callTimeoutSeconds": nil, "stdioEgress": nil, "args": nil,
		},
	}, {
		name: "a cache given no size gets the default one",
		path: base + "readback-cache",
		body: map[string]any{
			"transport": "http", "url": "https://mcp.example.test/mcp",
			"cache": map[string]any{"ttlSeconds": 30},
		},
		normalised: map[string]any{"cache": map[string]any{"ttlSeconds": 30, "maxEntries": 256}},
	}}
	assertEveryAcceptedFieldIsWalked(t, base+"{name}", cases)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { world.walk(t, c) })
	}
}

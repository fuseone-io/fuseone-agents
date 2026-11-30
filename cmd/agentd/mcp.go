package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/githubapp"
	"github.com/fuseone/agents/internal/mcpauth"
	"github.com/fuseone/agents/internal/netguard"
	"github.com/fuseone/agents/internal/tools"
)

// toolRefresh bounds how long a tool server configured in the console takes to
// start offering its tools.
//
// It exists because the alternative is worse than slow: before it, a server
// added from the administration area did nothing at all until somebody
// restarted the worker, and nothing on the screen said so. An operator
// configured a server, saw no tools, and had no way to tell a wrong address
// from a process that had not read the change yet.
const toolRefresh = 30 * time.Second

// connectServer reaches one tool server and imports its tools.
//
// The two transports are a real difference, not a detail. A command with
// arguments is code this installation executes inside the worker's container;
// a URL is a request it sends. Both end at the same AddServer, so a tool is a
// tool once it is here — but only one of them is remote code execution by
// configuration, and the form that offers them says so.
func connectServer(
	ctx context.Context, catalog *tools.Catalog, server domain.MCPServer,
	creds domain.MCPCredentials, oauth OAuthGrantStore, personal MCPUserCredentialStore,
	policy credentialPolicy, observer stdioEgressObserver,
) error {
	// An area's or a company's server is remote (NT-019, decided 2026-11-13):
	// the doors and the database refuse a local one, and so does the worker,
	// before any process starts, whatever brought the row here. A command an
	// area named would run on the platform's host.
	if !serverOfTheInstallation(server.Scope) && server.TransportOf() != domain.TransportHTTP {
		return fmt.Errorf("connect %s: a local server of %s is refused; an area's server is remote",
			server.Name, server.Scope)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "fuseone-agents", Version: version}, nil)

	transport, cleanup, err := transportFor(ctx, server, creds, oauth, personal, policy, observer)
	if err != nil {
		return err
	}
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		cleanup()
		return fmt.Errorf("connect %s: %w", server.Name, err)
	}
	managed := tools.Session(session)
	if cleanup != nil {
		managed = cleanupSession{Session: session, cleanup: cleanup}
	}
	if policy.discoverAs != nil {
		managed = discoveryOnly{Session: managed, server: server.Name}
	}
	if err := catalog.AddServer(ctx, server.Name, managed, server.Surface,
		tools.WithRateLimit(server.RateLimit),
		tools.WithResultCache(server.Cache),
		tools.WithCallTimeout(server.CallTimeout),
		tools.WithProvenance(domain.HostedGitHubProvenance(server, creds)),
		// Where the row that configures it is stored (NT-019). Zero is a
		// server no row describes, a --mcp flag's, and the catalogue reads
		// that as the installation's.
		tools.WithScope(server.Scope),
		personalSessions(server, creds, oauth, personal, policy.forCalls()),
	); err != nil {
		_ = managed.Close()
		return fmt.Errorf("import tools from %s: %w", server.Name, err)
	}
	return nil
}

func transportFor(
	ctx context.Context, server domain.MCPServer, creds domain.MCPCredentials,
	oauth OAuthGrantStore, personal MCPUserCredentialStore, policy credentialPolicy,
	observer stdioEgressObserver,
) (mcp.Transport, func(), error) {
	switch server.TransportOf() {
	case domain.TransportHTTP:
		if err := egressAllowsServer(server); err != nil {
			return nil, noop, err
		}
		client, err := authenticatedClientWithPolicy(server, creds, oauth, personal, policy)
		if err != nil {
			return nil, noop, fmt.Errorf("%s: prepare HTTP credential: %w", server.Name, err)
		}
		if server.MCPProtocolModeOf() == domain.MCPProtocolLegacy {
			client = legacyMCPClient(client)
		}
		client = withTolerantCancel(server.Name, client)
		client = applyCallTimeout(server, client)
		client = withEgress(server, client)
		client = discoveryClient(client, policy)
		return &mcp.StreamableClientTransport{
			Endpoint:   server.URL,
			HTTPClient: client,
			// Tool calls are request/response. The optional standalone SSE stream
			// is an idle GET that proxies commonly close, and the SDK then closes
			// the whole client after retries without progress.
			DisableStandaloneSSE: true,
		}, noop, nil

	case domain.TransportStdio:
		cmd, cleanup, err := commandFor(ctx, server, creds, observer)
		if err != nil {
			return nil, noop, err
		}
		return &mcp.CommandTransport{Command: cmd}, cleanup, nil

	default:
		return nil, noop, fmt.Errorf("%s: unknown transport %q", server.Name, server.Transport)
	}
}

func noop() {}

// applyCallTimeout lifts the transport bound to fit the server's own
// per-call ceiling. Lifts only: the client is shared with connect and
// discovery, so a short ceiling must not strangle a cold start — the precise
// per-call bound lives in the catalogue's Invoke context, not here. Nothing
// chosen changes nothing, and a credential-less server grows a client only
// when there is a ceiling for it to carry.
func applyCallTimeout(server domain.MCPServer, client *http.Client) *http.Client {
	if server.CallTimeout == nil {
		return client
	}
	chosen := time.Duration(*server.CallTimeout) * time.Second
	if client == nil {
		client = &http.Client{Transport: baseHTTPTransport(), Timeout: 60 * time.Second}
	}
	if chosen > client.Timeout {
		client.Timeout = chosen
	}
	return client
}

func legacyMCPClient(client *http.Client) *http.Client {
	if client == nil {
		return &http.Client{Transport: legacyMCPDiscover{base: baseHTTPTransport()}, Timeout: 60 * time.Second}
	}
	out := *client
	base := out.Transport
	if base == nil {
		base = baseHTTPTransport()
	}
	out.Transport = legacyMCPDiscover{base: base}
	return &out
}

type legacyMCPDiscover struct {
	base http.RoundTripper
}

func (l legacyMCPDiscover) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodPost || r.Body == nil {
		return l.base.RoundTrip(r)
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	_ = r.Body.Close()

	out := r.Clone(r.Context())
	out.Body = io.NopCloser(bytes.NewReader(body))
	out.ContentLength = int64(len(body))

	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
	}
	if err := json.Unmarshal(body, &req); err != nil || req.Method != "server/discover" {
		return l.base.RoundTrip(out)
	}
	if len(req.ID) == 0 {
		req.ID = json.RawMessage("null")
	}
	payload, err := json.Marshal(struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}{
		JSONRPC: "2.0",
		ID:      req.ID,
		Error: struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}{
			Code:    -32601,
			Message: `method not found: "server/discover"`,
		},
	})
	if err != nil {
		return nil, err
	}
	return &http.Response{
		StatusCode:    http.StatusOK,
		Status:        "200 OK",
		Header:        http.Header{"Content-Type": []string{"application/json"}},
		Body:          io.NopCloser(bytes.NewReader(payload)),
		ContentLength: int64(len(payload)),
		Request:       r,
	}, nil
}

type cleanupSession struct {
	tools.Session
	cleanup func()
}

func (s cleanupSession) Close() error {
	err := s.Session.Close()
	s.cleanup()
	return err
}

// authenticatedClient carries the server's remote credential on every request.
// A local server never sees it: it is a credential for an address, and a
// program started inside the worker has no address to receive it for.
//
// A client of its own rather than the shared default: the token belongs to one
// server, and a transport installed on http.DefaultClient would send it to
// everything this process talks to.
func authenticatedClient(
	server string, creds domain.MCPCredentials,
	oauth OAuthGrantStore, personal MCPUserCredentialStore,
) (*http.Client, error) {
	return authenticatedClientWithPolicy(domain.MCPServer{Name: server}, creds, oauth, personal, credentialPolicy{})
}

// authenticatedClientWithPolicy authenticates requests to the server row the
// worker connected: a person's credential and a refreshed grant are read and
// written for that row, by where it is stored, never another of its name
// (NT-019).
func authenticatedClientWithPolicy(
	server domain.MCPServer, creds domain.MCPCredentials,
	oauth OAuthGrantStore, personal MCPUserCredentialStore,
	policy credentialPolicy,
) (*http.Client, error) {
	base := baseHTTPTransport()
	creds = creds.ForTransport(domain.TransportHTTP)
	// A server that takes each person's own credential uses the shared one
	// only to discover; refused here, it would take every person's call down
	// with it. Its discovery is refused instead, by credentials below.
	if domain.CheckOAuthUsable(creds.OAuth) != nil && !policy.requirePersonal {
		return nil, errUnusableGrant
	}
	if creds.Empty() && personal == nil && !policy.requirePersonal {
		return nil, nil
	}
	return &http.Client{
		Transport: &credentialAuth{
			server: server.Name, scope: server.Scope, egress: effectiveEgress(server),
			shared: creds, personal: personal,
			policy: policy,
			oauth:  oauth, base: base, grants: make(map[domain.UserID]*oauthTransport),
		},
		Timeout: 60 * time.Second,
	}, nil
}

type credentialPolicy struct {
	requirePersonal bool
	// discoverAs is the person a discovery session is opened as; nil is
	// with the shared credential, or as nobody.
	discoverAs *discoverer
}

func baseHTTPTransport() http.RoundTripper {
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		transport = &http.Transport{}
	}
	out := transport.Clone()
	netguard.GuardHTTPTransport(out)
	return netguard.RefuseEnvironmentProxy(out)
}

type bearer struct {
	token string
	base  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	// Cloned: RoundTrip must not modify the request it is given, and the same
	// request is retried by the transport underneath.
	out := r.Clone(r.Context())
	out.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(out)
}

type headerAuth struct {
	headers map[string]string
	base    http.RoundTripper
}

// RoundTrip fails closed on a map that names one header twice: sent, its
// value would depend on map order, request by request.
func (h headerAuth) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := domain.CheckHeaderNames(h.headers); err != nil {
		return nil, err
	}
	out := r.Clone(r.Context())
	for name, value := range h.headers {
		out.Header.Set(name, value)
	}
	return h.base.RoundTrip(out)
}

type credentialAuth struct {
	mu     sync.Mutex
	server string
	// scope is where the server row the worker connected is stored (NT-019).
	scope domain.Scope
	// egress is the platform's policy for that scope; nil is the
	// installation's server (NT-019).
	egress   *domain.MCPEgress
	shared   domain.MCPCredentials
	personal MCPUserCredentialStore
	policy   credentialPolicy
	oauth    OAuthGrantStore
	base     http.RoundTripper
	grants   map[domain.UserID]*oauthTransport
	// clock is where GitHub App tokens read the time. Nil is the system
	// clock; tests drive it to cross a token's expiry.
	clock githubapp.Clock
	app   *githubAppAuth
}

type mcpCredentialError struct {
	code    string
	server  string
	message string
	err     error
}

func (e *mcpCredentialError) Error() string {
	if e.err != nil {
		return fmt.Sprintf("%s: %s: %v", e.server, e.message, e.err)
	}
	return fmt.Sprintf("%s: %s", e.server, e.message)
}

func (e *mcpCredentialError) Unwrap() error { return e.err }

func (e *mcpCredentialError) Summary() domain.FailureSummary {
	return domain.FailureSummary{
		Code:      e.code,
		Retryable: false,
	}
}

func credentialFailure(code, server, message string, err error) error {
	return &mcpCredentialError{
		code: code, server: server, message: message, err: err,
	}
}

func (a *credentialAuth) RoundTrip(r *http.Request) (*http.Response, error) {
	creds, owner, err := a.credentials(r.Context())
	if err != nil {
		return nil, err
	}
	if creds.OAuth != nil && !creds.OAuth.Empty() {
		return a.oauthRoundTrip(r, owner, *creds.OAuth)
	}
	if creds.GitHubApp != nil && !creds.GitHubApp.Empty() {
		return a.githubAppRoundTrip(r, *creds.GitHubApp, creds.Headers)
	}
	if len(creds.Headers) > 0 {
		return headerAuth{headers: creds.Headers, base: a.base}.RoundTrip(r)
	}
	if creds.Token != "" {
		return bearer{token: creds.Token, base: a.base}.RoundTrip(r)
	}
	return a.base.RoundTrip(r)
}

func (a *credentialAuth) credentials(ctx context.Context) (domain.MCPCredentials, domain.UserID, error) {
	if a.shared.GitHubApp != nil && !a.shared.GitHubApp.Empty() {
		return a.appCredentials(ctx)
	}
	principal, hasCaller := tools.CallerFrom(ctx)
	if hasCaller && a.personal != nil {
		creds, found, err := a.personalCredentials(ctx, principal)
		if err != nil || found {
			return creds, principal, err
		}
	}
	if a.policy.requirePersonal && tools.IsInvocation(ctx) {
		if !hasCaller {
			return domain.MCPCredentials{}, "", credentialFailure(
				tools.CodeMCPPersonalCredentialCaller, a.server,
				"this MCP server requires a personal credential, but the run has no person to resolve one for", nil)
		}
		if !a.shared.Empty() {
			return domain.MCPCredentials{}, "", credentialFailure(
				tools.CodeMCPPersonalCredentialMissing, a.server,
				fmt.Sprintf("this MCP server has an installation credential for discovery, but tool calls require a personal MCP credential for %s", principal), nil)
		}
		return domain.MCPCredentials{}, "", credentialFailure(
			tools.CodeMCPPersonalCredentialMissing, a.server,
			fmt.Sprintf("no personal MCP credential is configured for %s", principal), nil)
	}
	if domain.CheckOAuthUsable(a.shared.OAuth) != nil {
		return domain.MCPCredentials{}, "", errUnusableGrant
	}
	return a.shared, "", nil
}

// errUnusableGrant is the shared grant no request could carry, named as the
// worker has always named it.
var errUnusableGrant = errors.New("oauth grant has no access token and cannot refresh")

func (a *credentialAuth) oauthRoundTrip(
	r *http.Request, owner domain.UserID, grant domain.MCPOAuthGrant,
) (*http.Response, error) {
	a.mu.Lock()
	transport := a.grants[owner]
	if transport == nil || !transport.derivedFrom(grant) {
		transport = newOAuthTransport(a.server, owner, grant, a.oauth, a.base)
		transport.scope = a.scope
		// The token endpoint is a request of this server's too (NT-019).
		transport.refresh.Transport = guardEgress(a.server, a.egress, transport.refresh.Transport)
		a.grants[owner] = transport
	}
	a.mu.Unlock()
	return transport.RoundTrip(r)
}

type oauthTransport struct {
	mu     sync.Mutex
	server string
	// scope is where the server row it refreshes for is stored (NT-019).
	scope     domain.Scope
	owner     domain.UserID
	grant     domain.MCPOAuthGrant
	base      http.RoundTripper
	refresh   *http.Client
	store     OAuthGrantStore
	dirty     bool
	dirtyFrom domain.MCPOAuthGrant
}

func newOAuthTransport(
	server string, owner domain.UserID,
	grant domain.MCPOAuthGrant, store OAuthGrantStore, base http.RoundTripper,
) *oauthTransport {
	return &oauthTransport{
		server: server,
		owner:  owner,
		grant:  grant,
		base:   base,
		store:  store,
		refresh: &http.Client{
			Transport: baseHTTPTransport(),
			Timeout:   30 * time.Second,
		},
	}
}

func (t *oauthTransport) derivedFrom(grant domain.MCPOAuthGrant) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	return t.grant.Equal(grant) || (t.dirty && t.dirtyFrom.Equal(grant))
}

func (t *oauthTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	token, scheme, err := t.token(r.Context())
	if err != nil {
		return nil, err
	}
	out := r.Clone(r.Context())
	out.Header.Set("Authorization", scheme+" "+token)
	return t.base.RoundTrip(out)
}

func (t *oauthTransport) token(ctx context.Context) (string, string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if err := t.persist(ctx); err != nil {
		return "", "", err
	}
	if t.grant.AccessToken != "" && !oauthExpired(t.grant) {
		return t.grant.AccessToken, t.grant.AuthorizationScheme(), nil
	}
	if !t.grant.CanRefresh() {
		return "", "", errNoRefreshToken
	}
	if renewer, ok := t.store.(OAuthRenewer); ok {
		return t.renewHeld(ctx, renewer)
	}
	was := t.grant
	next, err := t.refreshed(ctx)
	if err != nil {
		return "", "", err
	}
	t.grant = next
	t.dirty = true
	t.dirtyFrom = was
	if err := t.persist(ctx); err != nil {
		return "", "", err
	}
	return t.grant.AccessToken, t.grant.AuthorizationScheme(), nil
}

func (t *oauthTransport) persist(ctx context.Context) error {
	if !t.dirty {
		return nil
	}
	if t.store == nil {
		t.dirty = false
		t.dirtyFrom = domain.MCPOAuthGrant{}
		return nil
	}
	if err := t.store.RefreshMCPServerOAuth(ctx, admin.MCPOAuthRefresh{
		Server: t.server, Scope: t.scope, Principal: t.owner, Was: t.dirtyFrom, Next: t.grant,
	}); err != nil {
		return fmt.Errorf("persist refreshed oauth grant: %w", err)
	}
	t.dirty = false
	t.dirtyFrom = domain.MCPOAuthGrant{}
	return nil
}

func oauthExpired(grant domain.MCPOAuthGrant) bool {
	if grant.ExpiresAtUnix == 0 {
		return false
	}
	return time.Now().Add(time.Minute).Unix() >= grant.ExpiresAtUnix
}

func refreshOAuthGrant(
	ctx context.Context, client *http.Client, grant domain.MCPOAuthGrant,
) (domain.MCPOAuthGrant, error) {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", grant.RefreshToken)
	if grant.ClientID != "" {
		form.Set("client_id", grant.ClientID)
	}
	if grant.ClientSecret != "" {
		form.Set("client_secret", grant.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, grant.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return domain.MCPOAuthGrant{}, fmt.Errorf("oauth refresh request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := client.Do(req)
	if err != nil {
		return domain.MCPOAuthGrant{}, fmt.Errorf("oauth refresh: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		// The code alone, from a closed set: a description may quote what
		// was sent.
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return domain.MCPOAuthGrant{}, fmt.Errorf("oauth refresh: %s: %w", resp.Status, mcpauth.RefusalOf(raw))
	}

	var body struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int64  `json:"expires_in"`
		Scope        string `json:"scope"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return domain.MCPOAuthGrant{}, fmt.Errorf("oauth refresh response: %w", err)
	}
	if body.AccessToken == "" {
		return domain.MCPOAuthGrant{}, fmt.Errorf("oauth refresh response omitted access_token")
	}

	/*
		A provider that rotates refresh tokens spends the old one here. The
		caller must persist this result before sending a request with it: a
		worker restart that reuses the spent token can make OAuth providers
		revoke the whole grant family.
	*/
	next := grant
	next.AccessToken = body.AccessToken
	if body.RefreshToken != "" {
		next.RefreshToken = body.RefreshToken
	}
	if strings.TrimSpace(body.TokenType) != "" {
		next.TokenType = strings.TrimSpace(body.TokenType)
	}
	if body.ExpiresIn > 0 {
		next.ExpiresAtUnix = time.Now().Add(time.Duration(body.ExpiresIn) * time.Second).Unix()
	} else {
		next.ExpiresAtUnix = 0
	}
	if strings.TrimSpace(body.Scope) != "" {
		next.Scopes = strings.Fields(body.Scope)
	}
	return next, nil
}

/*
fingerprint is what makes a change detectable without storing the config twice.

Two servers with the same name and different addresses are different servers,
and the one connected has to be replaced.

When it was last written counts too, and it is the part that is easy to leave
out because it is not part of the address. A rotated token changes nothing this
can see — same command, same URL, same flags — so the session in hand kept
being used with the credential that was replaced, until a restart or an
unrelated edit. A credential is rotated most urgently when it has leaked, which
is exactly when "it takes effect at the next deploy" is the wrong answer.

The timestamp rather than the credential itself. Reading every server's secret
on every reconcile pass would unseal the vault on a timer to answer a question
the row already answers.
*/
func fingerprint(server domain.MCPServer) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		server.TransportOf(), server.Command, strings.Join(server.Args, " "), server.URL,
		server.MCPProtocolModeOf(), server.ConfigFileEnvName(),
		rateLimitFingerprint(server.RateLimit), resultCacheFingerprint(server.Cache),
		stdioEgressFingerprint(server.StdioEgress),
		fmt.Sprint(server.Enabled), server.UpdatedAt.UTC().Format(time.RFC3339Nano),
		egressFingerprint(effectiveEgress(server)),
	}, "\x00")))
	return hex.EncodeToString(sum[:8])
}

func rateLimitFingerprint(limit *domain.MCPRateLimit) string {
	if limit == nil {
		return ""
	}
	return fmt.Sprintf("%g/%d", limit.RatePerSecond, limit.Burst)
}

func resultCacheFingerprint(cache *domain.MCPResultCache) string {
	if cache == nil {
		return ""
	}
	return fmt.Sprintf("%d/%d", cache.TTLSeconds, cache.MaxEntries)
}

func stdioEgressFingerprint(egress *domain.MCPStdioEgress) string {
	if egress == nil {
		return domain.MCPEgressInherit
	}
	parts := []string{egress.Mode}
	for _, dest := range egress.AllowedDestinations {
		parts = append(parts, fmt.Sprintf("%s:%d", dest.Host, dest.Port))
	}
	return strings.Join(parts, ",")
}

// Servers is where the configured set is read from, declared here by the
// consumer.
type Servers interface {
	MCPServers(ctx context.Context) ([]domain.MCPServer, error)
	// MCPServerCredentials opens the credential of the row the worker read,
	// where it is stored and at its revision, never another of the name
	// (NT-019). admin.ErrMCPServerChanged is a row that is not that one now.
	MCPServerCredentials(ctx context.Context, server domain.MCPServer) (domain.MCPCredentials, error)
}

var _ Servers = (*admin.Integrations)(nil)

// MCPUserCredentialStore resolves a per-person credential at the only moment
// it can be chosen: a concrete tool call carrying OnBehalfOf.
type MCPUserCredentialStore interface {
	// at is where the server row the worker connected is stored: a
	// credential stored for another of the name is not handed (NT-019).
	MCPPersonalCredential(
		ctx context.Context, at domain.Scope, name string, principal domain.UserID,
	) (domain.MCPCredentials, bool, error)
}

var _ MCPUserCredentialStore = (*admin.Integrations)(nil)

// OAuthGrantStore persists refresh-token rotation before a request is sent
// with a grant that only exists in memory.
type OAuthGrantStore interface {
	// The refresh names the row the worker connected (NT-019).
	RefreshMCPServerOAuth(ctx context.Context, r admin.MCPOAuthRefresh) error
}

var _ OAuthGrantStore = (*admin.Integrations)(nil)

// Publisher records what the installation now offers, so the administration
// area shows the tools of a server that connected after start-up. Optional: a
// worker with no database still connects, it just has nowhere to publish to.
type Publisher interface {
	Publish(ctx context.Context, pub domain.ToolPublication) error
}

type connector func(
	ctx context.Context, catalog *tools.Catalog, server domain.MCPServer,
	creds domain.MCPCredentials, oauth OAuthGrantStore, personal MCPUserCredentialStore,
	policy credentialPolicy, observer stdioEgressObserver,
) error

type personalCredentialPolicy interface {
	RequiresPersonalCredential(server string) bool
}

type mcpProtocolPolicy interface {
	MCPProtocolMode(server string) string
}

type probeClaimer interface {
	// Each with where the server it was asked of was stored (NT-019).
	ClaimMCPProbes(ctx context.Context, limit int) ([]admin.MCPServerRequest, error)
}

// The administration is found by assertion at run time, so a drifted
// signature would stop probes without a word. The compiler says it instead.
var _ probeClaimer = (*admin.Integrations)(nil)

const probeBatch = 20

// reconciler keeps the connected servers matching the configured ones.
type reconciler struct {
	catalog   *tools.Catalog
	servers   Servers
	health    healthRecorder
	publisher Publisher
	rulings   tools.Classifier
	connectTo connector
	policy    personalCredentialPolicy
	protocol  mcpProtocolPolicy
	egress    stdioEgressObserver
	// connected maps a server name to the fingerprint of what was connected
	// under it, so a changed address is noticed rather than assumed stable.
	connected map[string]string
	// generations is the configuration each connected server was discovered
	// under, so the administration can tell a discovery of the server as it
	// is configured now from one of a configuration that has since changed.
	generations map[string]time.Time
	// holder names this worker in its publications and in the leases it
	// holds on the servers its flags started; leases is where it renews them.
	holder string
	leases toolLeases
	// flags is each server a --mcp flag names, as the flag describes it.
	flags map[string]domain.MCPServer
	// rediscovery is what the administration asked every worker to look at
	// again, and what this one has answered (#287).
	rediscovery rediscoveries
	// unpublished is a publication the administration refused, still owed.
	unpublished bool
	// discovering is each server discovered as a person, and as whom;
	// announced, each server and person this worker has said it discovered
	// as; owedTrail, what it has yet to write of that (delivery 3).
	discovering map[string]discoverer
	announced   map[string]struct{}
	owedTrail   map[string]admin.MCPDiscoveredOnBehalf
}

func newReconciler(catalog *tools.Catalog, servers Servers, health healthRecorder) *reconciler {
	return &reconciler{
		catalog: catalog, servers: servers, health: health,
		connectTo:   connectServer,
		connected:   make(map[string]string),
		generations: make(map[string]time.Time),
		flags:       make(map[string]domain.MCPServer),
		holder:      defaultOwner(),
		discovering: make(map[string]discoverer),
		announced:   make(map[string]struct{}),
		owedTrail:   make(map[string]admin.MCPDiscoveredOnBehalf),
	}
}

// publishingTo wires where the catalogue is published after it changes.
func (r *reconciler) publishingTo(p Publisher) *reconciler {
	r.publisher = p
	return r
}

func (r *reconciler) classifyingWith(c tools.Classifier) *reconciler {
	r.rulings = c
	return r
}

func (r *reconciler) withCredentialPolicy(p personalCredentialPolicy) *reconciler {
	r.policy = p
	return r
}

func (r *reconciler) withProtocolPolicy(p mcpProtocolPolicy) *reconciler {
	r.protocol = p
	return r
}

func (r *reconciler) withStdioEgressObserver(o stdioEgressObserver) *reconciler {
	r.egress = o
	return r
}

// hold marks a server as connected by something other than the reconciler —
// a --mcp flag. It is never disconnected here: the flag owns it, and the
// console cannot see or change it.
//
// What the flag says is kept, so a session that dies under it can be started
// again: the flag still names the server.
func (r *reconciler) hold(server domain.MCPServer) {
	r.connected[server.Name] = flagMark
	r.flags[server.Name] = server
}

// flagMark stands for a fingerprint on a server a --mcp flag connected.
const flagMark = "flag"

// reconcile connects what is newly configured and disconnects what is not.
func (r *reconciler) reconcile(ctx context.Context) {
	configured, err := r.servers.MCPServers(ctx)
	if err != nil {
		slog.Error("could not read the configured tool servers", "err", err)
		return
	}

	r.readRediscoveries(ctx)
	wanted := make(map[string]domain.MCPServer, len(configured))
	for _, server := range configured {
		if server.Enabled {
			wanted[server.Name] = server
		}
	}

	// First, so a slow pass below cannot let this worker's leases run out —
	// and after the flag servers that died are started again, because only
	// a live session is leased.
	changed := r.reviveFlagServers(ctx)
	changed = r.renewLeases(ctx) || changed
	changed = r.retireMovedDiscoverers(ctx, wanted) || changed
	changed = r.disconnectStale(wanted) || changed
	for name, server := range wanted {
		if _, already := r.connected[name]; already {
			continue
		}
		// Only a connection that took changes the catalogue. A server that
		// stays down is retried every pass, and publishing each time would
		// take the catalogue's lock to say nothing new.
		if r.connect(ctx, server) {
			changed = true
		}
	}

	r.refreshHealth(ctx)
	if r.consumeProbes(ctx, wanted) {
		changed = true
	}
	changed = r.rediscover(ctx, wanted) || changed

	// Published after the pass rather than only at start-up. Without this a
	// server that connected later offered its tools to every agent and
	// appeared on no screen, so the one place an operator goes to classify a
	// new tool would not list it.
	//
	// A publication refused is owed until one is taken: nothing else would send
	// it again before the next change, and until then the worker offers tools
	// no screen lists.
	if (changed || r.unpublished) && r.publisher != nil {
		err := r.publisher.Publish(ctx, r.publication())
		if err != nil {
			slog.Error("could not publish the tool catalogue; will try again", "err", err)
		}
		r.unpublished = err != nil
	}
	r.settleTrail(ctx)
}

// publication is the catalogue with each server's standing: the
// configuration it was discovered under, or unmanaged for a server the
// command line started. A session this reconciler cannot place is left out
// rather than published without a configuration to be judged by.
func (r *reconciler) publication() domain.ToolPublication {
	pub := r.catalog.Publication()
	servers := make([]domain.PublishedServer, 0, len(pub.Servers))
	for _, server := range pub.Servers {
		if r.connected[server.Name] == flagMark {
			server.Unmanaged = true
		} else if generation, known := r.generations[server.Name]; known {
			server.Generation = generation
		} else {
			continue
		}
		servers = append(servers, server)
	}
	pub.Servers = servers
	pub.Holder = r.holder
	return pub
}

// disconnectStale drops every session that is not a working one for what is
// configured, and reports whether any was dropped because the configuration
// no longer wants it.
//
// Gone, switched off, pointing somewhere else, or a session that died under
// an unchanged configuration all end the session in hand. The first two are
// worth a publication even with nothing new connected: it is what lets the
// administration clear their tools without waiting for another change. The
// administration judges against its own configuration, so this only says
// when, never what.
func (r *reconciler) disconnectStale(wanted map[string]domain.MCPServer) bool {
	withdrew := false
	for name, mark := range r.connected {
		if mark == flagMark {
			continue
		}
		server, still := wanted[name]
		if still && fingerprint(r.withProtocol(server)) == mark && r.catalog.Connected(name) {
			continue
		}
		if err := r.catalog.RemoveServer(name); err != nil {
			slog.Error("could not disconnect a tool server", "server", name, "err", err)
		}
		delete(r.connected, name)
		delete(r.generations, name)
		delete(r.discovering, name)
		withdrew = withdrew || !still
	}
	return withdrew
}

// refreshHealth restates what is connected right now.
//
// Without it an observation only ever records the moment a server was reached,
// so a server connected by a process that has since died reads as reachable
// for ever — and the console has no way to tell a live integration from the
// ghost of one.
func (r *reconciler) refreshHealth(ctx context.Context) {
	for name := range r.connected {
		// A flag server whose session died stays held, to be started again;
		// it is not reachable meanwhile.
		if !r.catalog.Connected(name) {
			continue
		}
		observe(ctx, r.health, name, true, r.catalog.CountFrom(name), "")
	}
}

func (r *reconciler) consumeProbes(ctx context.Context, wanted map[string]domain.MCPServer) bool {
	claimer, ok := r.servers.(probeClaimer)
	if !ok {
		return false
	}
	claims, err := claimer.ClaimMCPProbes(ctx, probeBatch)
	if err != nil {
		slog.Error("could not claim MCP probe requests", "err", err)
		return false
	}

	changed := false
	for _, claim := range claims {
		server, ok := wanted[claim.Name]
		if !ok {
			// The server was deleted or disabled after the operator clicked.
			// There is no configured integration left for a worker to reach.
			continue
		}
		if !sameServerScope(server.Scope, claim.Scope) {
			// The name is another scope's server now: the probe was asked of
			// the one stored where it was authorized, which is gone (NT-019).
			slog.Info("probe request for a server stored elsewhere now; not answered",
				"server", claim.Name, "requested", claim.Scope, "held", server.Scope)
			continue
		}
		if r.connect(ctx, server) {
			changed = true
		}
	}
	return changed
}

// sameServerScope compares where two descriptions of one name say the server
// is stored. A server no row describes, a --mcp flag's, is the installation's.
func sameServerScope(a, b domain.Scope) bool {
	installation := domain.Scope{Company: domain.Installation}
	if a == (domain.Scope{}) {
		a = installation
	}
	if b == (domain.Scope{}) {
		b = installation
	}
	return a == b
}

func (r *reconciler) connect(ctx context.Context, server domain.MCPServer) bool {
	server = r.withProtocol(server)
	creds, err := r.servers.MCPServerCredentials(ctx, server)
	if errors.Is(err, admin.ErrMCPServerChanged) {
		// Not a failure of the server's: the row is not the one this pass
		// read, and the next pass reads it again (NT-019).
		slog.Info("tool server changed since it was read; connecting on the next pass",
			"server", server.Name, "err", err)
		return false
	}
	if err != nil {
		slog.Error("tool server has no readable credential", "server", server.Name, "err", err)
		observe(ctx, r.health, server.Name, false, 0, err.Error())
		return false
	}

	as, err := r.reach(ctx, r.linkFor(server, creds))
	if err != nil {
		// Recorded and skipped, never fatal. One broken integration used to
		// mean nothing on the installation ran, including every agent that
		// never touches it.
		slog.Error("tool server did not answer; its tools are unavailable",
			"server", server.Name, "transport", server.TransportOf(), "err", err)
		r.unreached(ctx, server, err)
		return false
	}
	if r.rulings != nil {
		if _, err := r.catalog.Sync(ctx, r.rulings, domain.Scope{}); err != nil {
			slog.Error("could not apply tool classifications after discovery",
				"server", server.Name, "transport", server.TransportOf(), "err", err)
			observe(ctx, r.health, server.Name, false, 0, err.Error())
			return false
		}
	}

	r.connected[server.Name] = fingerprint(server)
	r.generations[server.Name] = server.UpdatedAt
	r.discoveredAs(server, as)
	r.answeredByConnecting(ctx, server)
	count := r.catalog.CountFrom(server.Name)
	slog.Info("tool server connected",
		"server", server.Name, "transport", server.TransportOf(), "tools", count)
	observe(ctx, r.health, server.Name, true, count, "")
	return true
}

func (r *reconciler) withProtocol(server domain.MCPServer) domain.MCPServer {
	if server.TransportOf() != domain.TransportHTTP ||
		server.MCPProtocolModeOf() != domain.MCPProtocolAuto ||
		r.protocol == nil {
		return server
	}
	if mode := r.protocol.MCPProtocolMode(server.Name); mode != "" {
		server.ProtocolMode = mode
	}
	return server
}

// watchEvery reconciles on a timer until ctx is cancelled. Its caller owns it.
func (r *reconciler) watchEvery(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	r.watch(ctx, ticker.C)
}

// watch reconciles on every tick until ctx is cancelled. A tick is taken
// only between passes, never during one.
func (r *reconciler) watch(ctx context.Context, ticks <-chan time.Time) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks:
			r.reconcile(ctx)
		}
	}
}

/*
commandFor builds the local process, with an environment it was given rather
than one it inherited.

`exec.Cmd` with a nil `Env` hands the child everything the parent holds. For
this parent that is `DATABASE_URL` and `FUSEONE_MASTER_KEY`, so a tool server
somebody configured could open the database and unseal the vault without
calling a single tool: no Gate decision, no ledger step, nothing to audit. The
Gate governs what a tool may do and has never governed what a process may read.

Scrubbing does not make stdio safe. The child still runs as the worker, on the
worker's filesystem, from inside the worker's network — that is what stdio *is*,
and it is why the form that offers it has to say so. What this removes is the
platform handing over its own credentials to do it with.

An allowlist and not a denylist. A denylist is correct only until somebody adds
the next secret to the deployment, and then it is silently wrong.
*/
func commandFor(
	ctx context.Context, server domain.MCPServer, creds domain.MCPCredentials,
	observers ...stdioEgressObserver,
) (*exec.Cmd, func(), error) {
	if !server.AcceptsLocalExecution {
		// Checked again here, and not only where it is written. A row can
		// arrive by restore, by migration, or from a version of this that did
		// not ask — and the moment a program is about to be started is the
		// moment the answer matters.
		return nil, noop, fmt.Errorf(
			"%s: a local server runs code inside the worker, and nobody has accepted that for this one",
			server.Name)
	}
	fields := strings.Fields(server.Command)
	if len(fields) == 0 {
		return nil, noop, fmt.Errorf("%s: no command to run", server.Name)
	}
	cmd := exec.CommandContext(ctx, fields[0], append(fields[1:], server.Args...)...)
	cmd.Stderr = os.Stderr
	/*
		The allowlist, and then what this server was configured with.

		Its own variables last so they win a collision: a server told to use a
		particular PATH means it. What this never does is reopen inheritance —
		a variable in neither list does not reach the child, however much the
		worker holds.

		They come from the vault rather than from the settings value, because
		the reason a server needs a variable is almost always that the variable
		is a key, and a field that is sometimes a secret is stored as one
		always.
	*/
	cmd.Env = append(childEnv(), creds.Environ()...)
	cleanup := noop
	fail := func(err error) (*exec.Cmd, func(), error) {
		cleanup()
		return nil, noop, err
	}
	var observer stdioEgressObserver
	if len(observers) > 0 {
		observer = observers[0]
	}
	egressEnv, egressCleanup, err := stdioEgressEnv(server, observer)
	if err != nil {
		return fail(err)
	}
	cleanup = cleanupBoth(cleanup, egressCleanup)
	cmd.Env = append(cmd.Env, egressEnv...)
	if creds.ConfigFile != "" {
		path, remove, err := materializeConfigFile(server.Name, creds.ConfigFile)
		if err != nil {
			return fail(err)
		}
		cleanup = cleanupBoth(cleanup, remove)
		// The platform-managed path is more specific than a hand-written env
		// variable. If both name the same variable, the generated path wins.
		cmd.Env = append(cmd.Env, server.ConfigFileEnvName()+"="+path)
	}
	return cmd, cleanup, nil
}

const stdioEgressAllowedEnv = "FUSEONE_MCP_EGRESS_ALLOWED"

var (
	errStdioEgressProxyBad = errors.New(
		"stdio egress proxy requires at least one valid destination")
)

func stdioEgressEnv(server domain.MCPServer, observer stdioEgressObserver) ([]string, func(), error) {
	if server.StdioEgress == nil || server.StdioEgress.Mode != domain.MCPEgressProxied {
		return nil, noop, nil
	}
	allowed, err := stdioEgressAllowed(server.StdioEgress.AllowedDestinations)
	if err != nil {
		return nil, noop, fmt.Errorf("%s: %w", server.Name, err)
	}
	proxy, cleanup, err := startStdioEgressProxy(
		server.Name, server.StdioEgress.AllowedDestinations, observer)
	if err != nil {
		return nil, noop, fmt.Errorf("%s: %w", server.Name, err)
	}
	return []string{
		"HTTP_PROXY=" + proxy,
		"HTTPS_PROXY=" + proxy,
		"NO_PROXY=",
		stdioEgressAllowedEnv + "=" + allowed,
	}, cleanup, nil
}

func stdioEgressAllowed(destinations []domain.MCPEgressDestination) (string, error) {
	if len(destinations) == 0 {
		return "", errStdioEgressProxyBad
	}
	out := make([]string, 0, len(destinations))
	for _, dest := range destinations {
		if !domain.ValidMCPEgressDestination(dest) {
			return "", errStdioEgressProxyBad
		}
		out = append(out, fmt.Sprintf("%s:%d", dest.Host, dest.Port))
	}
	return strings.Join(out, ","), nil
}

func cleanupBoth(first, second func()) func() {
	if first == nil {
		first = noop
	}
	if second == nil {
		second = noop
	}
	return func() {
		second()
		first()
	}
}

const configTempPrefix = "fuseone-mcp-config-"

func materializeConfigFile(server, content string) (string, func(), error) {
	root, err := os.MkdirTemp("", fmt.Sprintf("%s%d-%s-", configTempPrefix, os.Getpid(), safeTempPart(server)))
	if err != nil {
		return "", noop, fmt.Errorf("%s: create managed config directory: %w", server, err)
	}
	path := filepath.Join(root, "config")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		_ = os.RemoveAll(root)
		return "", noop, fmt.Errorf("%s: write managed config file: %w", server, err)
	}
	return path, func() {
		if err := os.RemoveAll(root); err != nil {
			slog.Warn("could not remove managed MCP config file", "server", server, "path", root, "err", err)
		}
	}, nil
}

func safeTempPart(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "server"
	}
	return b.String()
}

func cleanupStaleConfigFiles() {
	/*
		This cleanup assumes the worker is the sole owner of the temp directory it
		can see. That is true for the Kubernetes pod-local /tmp this code runs in:
		a directory tagged with a dead PID belongs to a process that can no longer
		read it.

		If a deployment later shares /tmp between workers, sidecars, hostPath
		mounts, or PID namespaces, this stops being a safe inference. A PID that is
		absent here may still be alive in the namespace that created the file, and
		deleting the directory would remove a config file from a running MCP
		server. In that shape, cleanup needs an ownership marker stronger than
		"this PID is not visible from this process."
	*/
	entries, err := os.ReadDir(os.TempDir())
	if err != nil {
		slog.Warn("could not list temp directory for managed MCP config cleanup", "err", err)
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), configTempPrefix) {
			continue
		}
		pid, ok := configTempPID(entry.Name())
		if ok && processExists(pid) {
			continue
		}
		path := filepath.Join(os.TempDir(), entry.Name())
		if err := os.RemoveAll(path); err != nil {
			slog.Warn("could not remove stale managed MCP config directory", "path", path, "err", err)
		}
	}
}

func configTempPID(name string) (int, bool) {
	rest := strings.TrimPrefix(name, configTempPrefix)
	pidText, _, ok := strings.Cut(rest, "-")
	if !ok {
		return 0, false
	}
	pid, err := strconv.Atoi(pidText)
	return pid, err == nil
}

func processExists(pid int) bool {
	if pid <= 0 {
		return false
	}
	if pid == os.Getpid() {
		return true
	}
	if _, err := os.Stat(filepath.Join("/proc", strconv.Itoa(pid))); err == nil {
		return true
	}
	if _, err := os.Stat("/proc"); err != nil {
		// Outside Linux, do not guess. A stale file is better than deleting a
		// config file that another live worker still needs.
		return true
	}
	return false
}

/*
carried are the variables a program needs to be a program.

None of them is a credential, and each earns its place: PATH so a runtime can
start its own children, HOME because npx and pip write caches there and fail
without it, TMPDIR for the same reason, and the locale and zone so a server
formats dates the way the rest of the installation does.

HOME deserves the objection it invites — it points at files the child could
read. It could read them anyway: it runs as the worker's user. HOME tells it
where they are; it grants nothing it did not already have.
*/
var carried = []string{"PATH", "HOME", "TMPDIR", "LANG", "LC_ALL", "TZ"}

// childEnv is never nil, because nil is the inheriting one.
func childEnv() []string {
	env := make([]string, 0, len(carried))
	for _, name := range carried {
		// Unset stays unset. `PATH=` is not "no PATH" — it is a PATH that
		// finds nothing, which fails in a way nobody reads as configuration.
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// serverOfTheInstallation is a server no area owns: one a --mcp flag started,
// with no row, or one stored at the installation.
func serverOfTheInstallation(scope domain.Scope) bool {
	return scope == (domain.Scope{}) || scope == (domain.Scope{Company: domain.Installation})
}

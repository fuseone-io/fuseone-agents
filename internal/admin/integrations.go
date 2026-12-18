package admin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/netguard"
	"github.com/fuseone/agents/internal/settings"
)

var (
	ErrNoName        = errors.New("admin: an integration needs a name")
	ErrNoURL         = errors.New("admin: a remote tool server needs an address")
	ErrBadMCPURL     = errors.New("admin: a remote tool server address must be http or https")
	ErrBlockedMCPURL = errors.New(
		"admin: a remote tool server address cannot target cloud metadata or link-local networks")
	ErrNoCommand        = errors.New("admin: an MCP server needs a command to run")
	ErrBadMCPProtocol   = errors.New("admin: unknown MCP protocol mode")
	ErrBadConfigFileEnv = errors.New(
		"admin: the managed config file environment variable must be a shell variable name")
	ErrBadMCPCallTimeout = errors.New(
		"admin: a call timeout is between 5 and 600 seconds")
	ErrBadMCPRateLimit = errors.New(
		"admin: MCP rate limit needs both a positive rate and a positive burst, or neither")
	ErrBadMCPResultCache = errors.New(
		"admin: MCP result cache needs a positive TTL; max entries must be zero or positive")
	ErrBadMCPStdioEgress = errors.New(
		"admin: stdio egress must be inherit or proxied with host and port destinations")
	// ErrLocalExecutionNotAccepted means a local server was configured without
	// anybody saying they accept what a local server is.
	//
	// Refused on the way in and refused again when it is reached. A row can
	// arrive by restore or by a version of this that did not check, and the
	// runtime must not trust a rule it only enforces at the door.
	ErrLocalExecutionNotAccepted = errors.New(
		"admin: a local server runs code inside the worker, and that has to be accepted explicitly")
	// ErrAreaServerIsRemote is a company's or an area's server that is not a
	// remote one (NT-019, decided 2026-11-13): a stdio server runs on the
	// platform's worker, which no area may command. The database refuses
	// the row too (0110).
	ErrAreaServerIsRemote = errors.New(
		"admin: an area's or a company's MCP server is remote; a local server runs on the platform's worker and is the platform's")
	ErrNoBaseURL         = errors.New("admin: a provider needs a base URL")
	ErrOAuthGrantChanged = errors.New(
		"admin: the stored OAuth grant changed before the refresh could be saved")
	ErrMCPServerUnknown           = errors.New("admin: no such MCP server")
	ErrMCPServerDisabled          = errors.New("admin: the MCP server is disabled")
	ErrMCPPersonalCredentialLocal = errors.New(
		"admin: personal MCP credentials only apply to remote HTTP servers")
	ErrMCPPersonalCredentialApp = errors.New(
		"admin: this MCP server acts as a GitHub App for everyone, so a personal credential would never be used")
	ErrNoMCPCredential              = errors.New("admin: no MCP credential was supplied")
	ErrMCPPersonalCredentialCorrupt = errors.New("admin: personal MCP credential metadata is corrupted")
)

const kindMCPProbe settings.Kind = "mcp_probe"

// The configured shapes are domain types: the API renders them and this
// package writes them, and neither imports the other. What lives here is only
// how they are encoded into a settings row.

type storedServer struct {
	Transport    string   `json:"transport,omitempty"`
	Command      string   `json:"command,omitempty"`
	Args         []string `json:"args,omitempty"`
	URL          string   `json:"url,omitempty"`
	ProtocolMode string   `json:"protocolMode,omitempty"`
	// ConfigFileEnv is metadata about a sealed config file, not the file
	// itself. Empty means the platform default.
	ConfigFileEnv string `json:"configFileEnv,omitempty"`
	// HasConfigFile mirrors the sealed document without exposing it, so a
	// read-model can offer the revoke gesture without opening the vault.
	HasConfigFile bool `json:"hasConfigFile,omitempty"`
	// HasVariables is the same read-model hint for local process variables.
	HasVariables bool `json:"hasVariables,omitempty"`
	// HasOAuth is the same read-model hint for a remote OAuth grant.
	HasOAuth bool `json:"hasOAuth,omitempty"`
	// GitHubApp is the non-secret half of a GitHub App credential.
	GitHubApp *storedGitHubApp `json:"githubApp,omitempty"`
	// OAuthLogin is the public half of a browser sign-in; its client secret
	// is sealed in a row of its own (KindMCPOAuthLogin).
	OAuthLogin *storedOAuthLogin `json:"oauthLogin,omitempty"`
	/*
		Surface is which of the server's tools this installation brought in.

		A pointer, because absent and empty are different answers and the
		difference is an upgrade. A server nobody has chosen a surface for goes
		on offering what it always did; one chosen as empty offers nothing.
	*/
	Surface *[]string `json:"surface,omitempty"`
	// RateLimit is per worker process. In a deployment with multiple workers,
	// the effective cap scales with the replica count; it is an operational
	// guard, not a distributed quota.
	RateLimit *domain.MCPRateLimit `json:"rateLimit,omitempty"`
	// CallTimeoutSeconds is the per-call ceiling for this server; absent is
	// the platform default.
	CallTimeoutSeconds *int `json:"callTimeoutSeconds,omitempty"`
	// Cache is also per worker process. It is an optimisation for read results,
	// not a distributed truth about the external system.
	Cache *domain.MCPResultCache `json:"cache,omitempty"`
	// StdioEgress records the operator's egress policy for a local process.
	// Nil is inherit: the worker does not request a proxy for the child.
	StdioEgress *domain.MCPStdioEgress `json:"stdioEgress,omitempty"`
	// AcceptsLocalExecution is stored rather than assumed from the transport.
	// A row written before this existed has not been accepted by anybody, and
	// reading it as accepted would grant on upgrade what nobody granted.
	AcceptsLocalExecution bool `json:"acceptsLocalExecution,omitempty"`
}

type storedProvider struct {
	Kind    string   `json:"kind"`
	BaseURL string   `json:"baseURL"`
	Models  []string `json:"models,omitempty"`
	// AutoToolChoiceModels is the declared tool_choice downgrade — see
	// domain.ModelProvider. Absent in rows stored before it existed.
	AutoToolChoiceModels []string `json:"autoToolChoiceModels,omitempty"`
}

type storedMCPUserCredential struct {
	Server     string `json:"server"`
	Principal  string `json:"principal"`
	HasHeaders bool   `json:"hasHeaders,omitempty"`
	HasOAuth   bool   `json:"hasOAuth,omitempty"`
	// ServerAt is the row of the server it was stored for (NT-019). Absent,
	// it was stored before credentials named one: the installation's.
	ServerAt *requestedAt `json:"serverAt,omitempty"`
	// ConfiguredAt is when the person last wrote it, kept through every
	// rewrite by the system: who discovers the server is read from it.
	ConfiguredAt time.Time `json:"configuredAt,omitzero"`
	// Refused is a grant the provider refused to renew (invalid_grant). It is
	// kept, and used by nobody, until the person writes it again; every
	// rewrite builds this anew, so a renewal that succeeds clears it too.
	Refused bool `json:"refused,omitempty"`
}

// Integrations configures what the platform talks to.
type Integrations struct {
	pool     *pgxpool.Pool
	settings *settings.Store
	// health is where observations are forgotten when a server is removed.
	health *Health
}

func NewIntegrations(pool *pgxpool.Pool, store *settings.Store) *Integrations {
	return &Integrations{pool: pool, settings: store}
}

func (i *Integrations) MCPServers(ctx context.Context) ([]domain.MCPServer, error) {
	rows, err := i.settings.List(ctx, settings.KindMCPServer)
	if err != nil {
		return nil, err
	}

	// Every server outside the installation carries the platform's egress
	// policy for its scope (NT-019): the worker holds its requests to it.
	policies, err := i.MCPEgressPolicies(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]domain.MCPServer, 0, len(rows))
	for _, row := range rows {
		server, err := serverFromRow(row)
		if err != nil {
			return nil, err
		}
		server.Egress = egressFor(policies, server.Scope)
		out = append(out, server)
	}
	return out, nil
}

// serverFromRow reads one stored server, without its sealed half.
func serverFromRow(row settings.Setting) (domain.MCPServer, error) {
	var stored storedServer
	if err := json.Unmarshal(row.Value, &stored); err != nil {
		return domain.MCPServer{}, fmt.Errorf("admin: decode MCP server %s: %w", row.Name, err)
	}
	transport := stored.Transport
	if transport == "" {
		transport = domain.TransportStdio
	}
	hasVariables := stored.HasVariables
	if !hasVariables && row.HasSecret && transport == domain.TransportStdio && !stored.HasConfigFile {
		// Rows written after per-server env existed but before this
		// read-model bit have a sealed document and no way to say which
		// half. Config files did not exist then, so keep the old revoke
		// affordance for local variables instead of hiding it on upgrade.
		hasVariables = true
	}
	server := domain.MCPServer{
		Name: row.Name, Transport: stored.Transport,
		Command: stored.Command, Args: stored.Args, URL: stored.URL,
		ProtocolMode:          stored.ProtocolMode,
		Surface:               stored.Surface,
		RateLimit:             stored.RateLimit,
		CallTimeout:           stored.CallTimeoutSeconds,
		Cache:                 stored.Cache,
		StdioEgress:           stored.StdioEgress,
		AcceptsLocalExecution: stored.AcceptsLocalExecution,
		HasSecret:             row.HasSecret,
		HasOAuth:              stored.HasOAuth,
		GitHubApp:             stored.GitHubApp.summary(),
		OAuthLogin:            stored.OAuthLogin.login(),
		HasVariables:          hasVariables,
		HasConfigFile:         stored.HasConfigFile,
		ConfigFileEnv:         configFileEnv(stored.ConfigFileEnv),
		Enabled:               row.Enabled,
		UpdatedBy:             row.UpdatedBy, UpdatedAt: row.UpdatedAt,
		Scope: mcpServerRuntimeScope(row.ScopeKind, row.Scope),
	}
	server.Transport = server.TransportOf()
	return server, nil
}

/*
PutMCPServer records a server and who configured it.

A field the request does not mention is left as it is: a token nobody
re-entered, a surface this write was not about. What removes something is
sending it empty, which is a different request from not sending it — and both
folds happen inside the write's transaction, so "as it is" means as it is when
the write happens rather than when the request was read.
*/
func (i *Integrations) PutMCPServer(
	ctx context.Context, by domain.UserID, scope domain.Scope,
	server domain.MCPServer, given domain.MCPCredentialPatch,
) error {
	_, err := i.WriteMCPServer(ctx, MCPServerWrite{By: by, Scope: scope, Server: server, Given: given})
	return err
}

// MCPServerWrite is a server being configured, and the precondition it answers.
type MCPServerWrite struct {
	By domain.UserID
	// Scope is the audit's: where the write is recorded.
	Scope domain.Scope
	// At and Stored are where the row lives (NT-019). Zero At is the
	// installation, as every server was before areas wrote their own.
	At     settings.ScopeKind
	Stored domain.Scope
	Server domain.MCPServer
	Given  domain.MCPCredentialPatch
	// Login is the browser sign-in configuration. Nil keeps what is stored.
	Login  *domain.MCPOAuthLoginPatch
	Expect domain.IfMatch
}

// mcpRevision names a server by its configuration, what a read says about its credentials
// (the OAuth client lives only in the sealed document), a fingerprint of those, and where
// it is stored. A server can move (NT-019), and one with no shared credential has nothing
// else that changes when it does: without the scope, a revision read before a move would
// still allow a write after it.
func (i *Integrations) mcpRevision(set settings.Setting) domain.Revision {
	creds := domain.ReadMCPCredentials(set.Secret)
	return i.settings.Revision(set, creds.FingerprintMaterial(), struct {
		Credentials any                `json:"credentials"`
		ScopeKind   settings.ScopeKind `json:"scopeKind"`
		Company     domain.CompanyID   `json:"company"`
		Area        domain.AreaID      `json:"area"`
	}{creds.Summary(), set.ScopeKind, set.Scope.Company, set.Scope.Area})
}

// WriteMCPServer stores a server and answers its resulting revision.
func (i *Integrations) WriteMCPServer(ctx context.Context, w MCPServerWrite) (domain.Revision, error) {
	by, scope, server, given := w.By, w.Scope, w.Server, w.Given
	at, storedScope := w.At, w.Stored
	// Judged on what this write gives, not on what is stored: a header kept
	// from before the rule keeps working until somebody rewrites it.
	if err := domain.CheckWrittenHeaders(given.Headers); err != nil {
		return "", err
	}
	if at == "" {
		at, storedScope = settings.ScopeInstallation, domain.Scope{}
	}
	transport := server.TransportOf()
	switch {
	case strings.TrimSpace(server.Name) == "":
		return "", ErrNoName
	case at != settings.ScopeInstallation && transport != domain.TransportHTTP:
		return "", ErrAreaServerIsRemote
	case transport == domain.TransportStdio && strings.TrimSpace(server.Command) == "":
		return "", ErrNoCommand
	case transport == domain.TransportStdio && !server.AcceptsLocalExecution:
		return "", ErrLocalExecutionNotAccepted
	case transport == domain.TransportHTTP && strings.TrimSpace(server.URL) == "":
		return "", ErrNoURL
	case transport == domain.TransportHTTP:
		if err := netguard.ValidateHTTPURL(server.URL); errors.Is(err, netguard.ErrBlockedAddress) {
			return "", fmt.Errorf("%w: %v", ErrBlockedMCPURL, err)
		} else if err != nil {
			return "", fmt.Errorf("%w: %v", ErrBadMCPURL, err)
		}
	case server.MCPProtocolModeOf() != domain.MCPProtocolAuto &&
		server.MCPProtocolModeOf() != domain.MCPProtocolLegacy:
		return "", ErrBadMCPProtocol
	case transport != domain.TransportHTTP && server.MCPProtocolModeOf() != domain.MCPProtocolAuto:
		return "", ErrBadMCPProtocol
	case server.ConfigFileEnv != nil && !validConfigFileEnv(*server.ConfigFileEnv):
		return "", ErrBadConfigFileEnv
	}
	if server.CallTimeout != nil && *server.CallTimeout != 0 &&
		(*server.CallTimeout < 5 || *server.CallTimeout > 600) {
		return "", ErrBadMCPCallTimeout
	}
	rateLimit, err := normalizedRateLimit(server.RateLimit)
	if err != nil {
		return "", err
	}
	cache, err := normalizedResultCache(server.Cache)
	if err != nil {
		return "", err
	}
	stdioEgress, stdioEgressMentioned, err := normalizedStdioEgress(server.StdioEgress)
	if err != nil {
		return "", err
	}

	/*
		Both folds happen inside the write's own transaction, under the row's
		lock.

		Read before it, either one is a lost update waiting for two people: one
		narrows the server's surface, the other saves a token having read the
		older value, and whichever commits second puts the older value back.
		The dangerous direction is the same for both — a surface restored to
		"nobody chose" reopens every tool, and a credential restored is one
		somebody believes they revoked.
	*/
	// Where a server outside the installation may send requests (NT-019):
	// read by the guard, judged in the fold on the credential that will be
	// stored.
	var egress *domain.MCPEgress
	var toolsRemoved int64
	// What the write does to the sign-in's sealed secret, decided by the fold
	// and carried out after the server row, in the same transaction.
	var loginSecret domain.LoginSecretChange
	// Whether the server's address changed under its people's own credentials.
	var personalGone bool
	return writeRevised(ctx, i.pool, i.settings, folded{
		then: func(ctx context.Context, tx settings.DB) error {
			if err := i.writeLoginSecret(ctx, tx, at, storedScope, server.Name, by, loginSecret); err != nil {
				return err
			}
			if !personalGone {
				return nil
			}
			return i.dropPersonalCredentials(ctx, tx, server.Name)
		},
		by: by, scope: scope, action: "mcp_server.configured", target: server.Name,
		// The guard takes the row's lock, after the name's: a removal takes
		// the name then the row, and the two orders must agree (NT-019).
		revised: &revised{expect: w.Expect, of: i.mcpRevision, lockedByGuard: true},
		// Switched off, its tools go in the same transaction, as on removal:
		// the worker that published them may be gone, and one that never
		// reached the server has nothing to withdraw.
		//
		// Lock order, the same as DeleteMCPServer: the catalogue's lock first,
		// then the server's row (read under lock by the fold). Publish takes
		// the catalogue's lock and never a server row's, so no two of the
		// three can each hold what the other waits for.
		guard: func(ctx context.Context, tx settings.DB) error {
			// First, before any row: a removal of this name in flight finishes
			// before this write decides anything (NT-019).
			if err := LockMCPServerName(ctx, tx, server.Name); err != nil {
				return err
			}
			if err := settings.GuardTx(ctx, tx, settings.Setting{
				ScopeKind: at, Scope: storedScope, Kind: settings.KindMCPServer, Name: server.Name,
			}); err != nil {
				return err
			}
			// A name another scope holds is a 409 before anything else this
			// write could be refused for (NT-019).
			if err := nameHeldElsewhere(ctx, tx, server.Name, at, storedScope); err != nil {
				return err
			}
			var err error
			if egress, err = i.egressAtTx(ctx, tx, at, storedScope); err != nil {
				return err
			}
			if server.Enabled {
				return nil
			}
			toolsRemoved, err = dropServerTools(ctx, tx, server.Name)
			return err
		},
		set: settings.Setting{
			ScopeKind: at, Scope: storedScope,
			Kind: settings.KindMCPServer, Name: server.Name,
			Enabled: server.Enabled, UpdatedBy: string(by),
		},
		fold: func(stored settings.Setting) (settings.Setting, any, error) {
			var was storedServer
			if len(stored.Value) > 0 {
				if err := json.Unmarshal(stored.Value, &was); err != nil {
					return settings.Setting{}, nil, fmt.Errorf(
						"admin: read the stored server for %s: %w", server.Name, err)
				}
			}

			surface := server.Surface
			if surface == nil {
				surface = was.Surface
			}
			// Omitted keeps the stored ceiling; zero is the explicit way
			// back to the default — the same word the rate limit uses.
			callTimeout := server.CallTimeout
			if callTimeout == nil {
				callTimeout = was.CallTimeoutSeconds
			} else if *callTimeout == 0 {
				callTimeout = nil
			}
			if server.RateLimit == nil {
				rateLimit = was.RateLimit
			}
			if server.Cache == nil {
				cache = was.Cache
			}
			if !stdioEgressMentioned {
				stdioEgress = was.StdioEgress
			}
			configEnv := was.ConfigFileEnv
			if server.ConfigFileEnv != nil {
				configEnv = *server.ConfigFileEnv
			}

			held := domain.ReadMCPCredentials(stored.Secret)
			merged := given.Apply(held).ForTransport(transport)
			merged.OAuth = domain.Regranted(held.OAuth, merged.OAuth)
			if err := domain.CheckOAuthUsable(merged.OAuth); err != nil {
				return settings.Setting{}, nil, err
			}
			if err := domain.CheckHeaderNames(merged.Headers); err != nil {
				return settings.Setting{}, nil, err
			}
			if err := withinEgress(egress, server.URL, merged); err != nil {
				return settings.Setting{}, nil, err
			}
			login, err := i.foldLogin(was.OAuthLogin, w, merged, egress)
			if err != nil {
				return settings.Setting{}, nil, err
			}
			loginSecret = login.secret
			// Judged on what will be stored, not on what was sent: an edit
			// that only moves the URL still decides where the token goes.
			if merged.GitHubApp != nil && !merged.GitHubApp.Empty() {
				if err := validGitHubApp(merged.GitHubApp, server.URL, merged.Headers); err != nil {
					return settings.Setting{}, nil, err
				}
			}
			if personalGone, err = i.keptCredentialsStay(stored, was, w, held, merged, login); err != nil {
				return settings.Setting{}, nil, err
			}
			if transport != domain.TransportStdio {
				configEnv = ""
				stdioEgress = nil
			}
			value, err := json.Marshal(storedServer{
				Transport: transport, Command: server.Command,
				Args: server.Args, URL: server.URL,
				ProtocolMode:          storedProtocolMode(transport, server.MCPProtocolModeOf()),
				Surface:               surface,
				RateLimit:             rateLimit,
				CallTimeoutSeconds:    callTimeout,
				Cache:                 cache,
				StdioEgress:           stdioEgress,
				ConfigFileEnv:         configEnv,
				HasVariables:          len(merged.Env) > 0,
				HasOAuth:              merged.OAuth != nil && !merged.OAuth.Empty(),
				GitHubApp:             storedGitHubAppOf(merged.GitHubApp),
				OAuthLogin:            login.stored,
				HasConfigFile:         merged.ConfigFile != "",
				AcceptsLocalExecution: server.AcceptsLocalExecution,
			})
			if err != nil {
				return settings.Setting{}, nil, fmt.Errorf("admin: encode MCP server: %w", err)
			}

			return settings.Setting{
					ScopeKind: at, Scope: storedScope,
					Kind: settings.KindMCPServer, Name: server.Name,
					Value: value, Secret: merged.Sealed(),
					// Nothing left to keep is a removal to carry out, not a
					// write to skip: the store's own rule makes "clear it" and
					// "do not mention it" the same request otherwise, and one
					// of those is somebody revoking.
					ClearSecret: merged.Empty(),
					Enabled:     server.Enabled, UpdatedBy: string(by),
				}, map[string]any{
					// Never a credential, only which of them are now held.
					//
					// `transport`, not `kind`: `kind` is the provider's word,
					// and an administrative trail that renames a field is a
					// trail whose older half no longer answers the query that
					// reads its newer half.
					"transport": transport, "command": server.Command, "url": server.URL,
					"protocolMode": server.MCPProtocolModeOf(),
					"enabled":      server.Enabled, "tokenChanged": given.Token != nil,
					"headersChanged":        given.Headers != nil,
					"oauthChanged":          given.OAuth != nil,
					"acceptsLocalExecution": server.AcceptsLocalExecution,
					"variables":             len(merged.Env),
					"hasOAuth":              merged.OAuth != nil && !merged.OAuth.Empty(),
					"githubAppChanged":      given.GitHubApp != nil,
					"hasGitHubApp":          merged.GitHubApp != nil,
					// The sign-in as booleans only: never its configuration, nor
					// whether a given secret is new beyond that it was sent.
					"oauthLoginChanged":       w.Login != nil,
					"oauthLoginSecretChanged": login.secret.Set != nil || login.secret.Remove,
					"hasOAuthLogin":           login.stored != nil,
					"configFileChanged":       given.ConfigFile != nil,
					"hasConfigFile":           merged.ConfigFile != "",
					"configFileEnv":           configEnv,
					"surface":                 surfaceSize(surface),
					"rateLimit":               rateLimitDetail(rateLimit),
					"cache":                   resultCacheDetail(cache),
					"stdioEgress":             stdioEgressDetail(stdioEgress),
					"toolsRemoved":            toolsRemoved,
					"personalDropped":         personalGone,
				}, nil
		},
	})
}

func configFileEnv(name string) *string {
	if name == "" {
		return nil
	}
	return &name
}

func storedProtocolMode(transport, mode string) string {
	if transport != domain.TransportHTTP || mode == domain.MCPProtocolAuto {
		return ""
	}
	return mode
}

func normalizedRateLimit(limit *domain.MCPRateLimit) (*domain.MCPRateLimit, error) {
	if limit == nil {
		return nil, nil
	}
	disabled := limit.RatePerSecond == 0 && limit.Burst == 0
	if disabled {
		return nil, nil
	}
	if math.IsNaN(limit.RatePerSecond) || math.IsInf(limit.RatePerSecond, 0) ||
		limit.RatePerSecond <= 0 || limit.Burst <= 0 {
		return nil, ErrBadMCPRateLimit
	}
	return &domain.MCPRateLimit{RatePerSecond: limit.RatePerSecond, Burst: limit.Burst}, nil
}

func normalizedResultCache(cache *domain.MCPResultCache) (*domain.MCPResultCache, error) {
	if cache == nil {
		return nil, nil
	}
	disabled := cache.TTLSeconds == 0 && cache.MaxEntries == 0
	if disabled {
		return nil, nil
	}
	if cache.TTLSeconds <= 0 || cache.MaxEntries < 0 {
		return nil, ErrBadMCPResultCache
	}
	maxEntries := cache.MaxEntries
	if maxEntries == 0 {
		maxEntries = 256
	}
	return &domain.MCPResultCache{TTLSeconds: cache.TTLSeconds, MaxEntries: maxEntries}, nil
}

func normalizedStdioEgress(
	egress *domain.MCPStdioEgress,
) (*domain.MCPStdioEgress, bool, error) {
	if egress == nil {
		return nil, false, nil
	}
	mode := strings.TrimSpace(egress.Mode)
	if mode == "" || mode == domain.MCPEgressInherit {
		return nil, true, nil
	}
	if mode != domain.MCPEgressProxied || len(egress.AllowedDestinations) == 0 {
		return nil, true, ErrBadMCPStdioEgress
	}
	out := make([]domain.MCPEgressDestination, 0, len(egress.AllowedDestinations))
	seen := map[domain.MCPEgressDestination]bool{}
	for _, dest := range egress.AllowedDestinations {
		host := strings.TrimSpace(strings.ToLower(dest.Host))
		next := domain.MCPEgressDestination{Host: host, Port: dest.Port}
		if !domain.ValidMCPEgressDestination(next) {
			return nil, true, ErrBadMCPStdioEgress
		}
		if !seen[next] {
			seen[next] = true
			out = append(out, next)
		}
	}
	return &domain.MCPStdioEgress{
		Mode:                domain.MCPEgressProxied,
		AllowedDestinations: out,
	}, true, nil
}

func rateLimitDetail(limit *domain.MCPRateLimit) any {
	if limit == nil {
		return nil
	}
	return map[string]any{"ratePerSecond": limit.RatePerSecond, "burst": limit.Burst}
}

func resultCacheDetail(cache *domain.MCPResultCache) any {
	if cache == nil {
		return nil
	}
	return map[string]any{"ttlSeconds": cache.TTLSeconds, "maxEntries": cache.MaxEntries}
}

func stdioEgressDetail(egress *domain.MCPStdioEgress) any {
	if egress == nil {
		return map[string]any{"mode": domain.MCPEgressInherit}
	}
	return map[string]any{
		"mode":                egress.Mode,
		"allowedDestinations": len(egress.AllowedDestinations),
	}
}

var configFileEnvPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validConfigFileEnv(name string) bool {
	return name == "" || configFileEnvPattern.MatchString(name)
}

// MCPCredentials opens what a server was given. Separate and explicit:
// reading configuration is routine, reading a credential is not.
func (i *Integrations) MCPCredentials(
	ctx context.Context, name string,
) (domain.MCPCredentials, error) {
	set, err := i.settings.RevealNamed(ctx, settings.KindMCPServer, name)
	if err != nil {
		return domain.MCPCredentials{}, err
	}
	return domain.ReadMCPCredentials(set.Secret), nil
}

// MCPPersonalCredentials lists the caller's own remote MCP credentials,
// without exposing the material sealed under them.
func (i *Integrations) MCPPersonalCredentials(
	ctx context.Context, principal domain.UserID,
) ([]domain.MCPPersonalCredential, error) {
	rows, err := i.settings.List(ctx, settings.KindMCPUserCredential)
	if err != nil {
		return nil, err
	}

	out := make([]domain.MCPPersonalCredential, 0, len(rows))
	for _, row := range rows {
		var stored storedMCPUserCredential
		if err := json.Unmarshal(row.Value, &stored); err != nil {
			return nil, fmt.Errorf("admin: decode personal MCP credential %s: %w", row.Name, err)
		}
		if stored.Principal != string(principal) {
			continue
		}
		out = append(out, domain.MCPPersonalCredential{
			Server: rowServer(stored, row.Name), Principal: principal,
			HasSecret: row.HasSecret, HasHeaders: stored.HasHeaders,
			HasOAuth: stored.HasOAuth, NeedsReconnect: stored.Refused,
			UpdatedBy: row.UpdatedBy, UpdatedAt: row.UpdatedAt,
		})
	}
	slices.SortFunc(out, func(a, b domain.MCPPersonalCredential) int {
		return strings.Compare(a.Server, b.Server)
	})
	return out, nil
}

// MCPPersonalCredentialPresence reports which named remote servers have a
// credential for this principal. It reads exact keys instead of scanning every
// user's credential row; the integrations page grows with connected servers,
// not with every person in the installation.
func (i *Integrations) MCPPersonalCredentialPresence(
	ctx context.Context, principal domain.UserID, servers []string,
) (map[string]bool, error) {
	out := map[string]bool{}
	seen := map[string]bool{}
	for _, server := range servers {
		if server == "" || seen[server] {
			continue
		}
		seen[server] = true
		set, err := i.settings.Get(ctx,
			settings.ScopeInstallation, domain.Scope{},
			settings.KindMCPUserCredential, mcpUserCredentialName(server, principal))
		switch {
		case errors.Is(err, settings.ErrNotFound):
			continue
		case err != nil:
			return nil, err
		}
		stored, err := storedPersonalCredential(set, server, principal)
		if err != nil {
			return nil, err
		}
		if set.HasSecret && !stored.Refused {
			out[server] = true
		}
	}
	return out, nil
}

// MCPPersonalCredential opens one person's credential for one server. It is
// used only at call time, when the run has an OnBehalfOf to name whose
// credential may be sent.
//
// at is where the server the worker connected is stored: a credential stored
// for a server of the name stored elsewhere is not this one's (NT-019).
func (i *Integrations) MCPPersonalCredential(
	ctx context.Context, at domain.Scope, name string, principal domain.UserID,
) (domain.MCPCredentials, bool, error) {
	if principal == "" {
		return domain.MCPCredentials{}, false, nil
	}
	set, err := i.settings.Reveal(ctx,
		settings.ScopeInstallation, domain.Scope{},
		settings.KindMCPUserCredential, mcpUserCredentialName(name, principal))
	switch {
	case errors.Is(err, settings.ErrNotFound):
		return domain.MCPCredentials{}, false, nil
	case err != nil:
		return domain.MCPCredentials{}, false, err
	case !set.HasSecret:
		return domain.MCPCredentials{}, false, nil
	}
	stored, err := storedPersonalCredential(set, name, principal)
	if err != nil {
		return domain.MCPCredentials{}, false, err
	}
	if stored.Refused || !sameServerRow(stored.serverRuntime(), at) {
		return domain.MCPCredentials{}, false, nil
	}
	return domain.ReadMCPCredentials(set.Secret).ForTransport(domain.TransportHTTP), true, nil
}

// PutMCPPersonalCredential stores the caller's own credential for a configured
// remote server.
func (i *Integrations) PutMCPPersonalCredential(
	ctx context.Context, by domain.UserID, scope domain.Scope,
	name string, given domain.MCPCredentialPatch,
) error {
	return i.WriteMCPPersonalCredential(ctx, PersonalCredentialWrite{
		By: by, Scope: scope, Visible: []domain.Scope{scope}, Server: name, Given: given,
	})
}

// PersonalCredentialWrite is one person's credential for a server, and the
// scopes they may read tools in: the server has to be one of theirs (NT-019).
type PersonalCredentialWrite struct {
	By      domain.UserID
	Scope   domain.Scope
	Visible []domain.Scope
	Server  string
	Given   domain.MCPCredentialPatch
}

// WriteMCPPersonalCredential stores a person's credential for a server their
// scopes reach. Checked under the server's row, inside the write: a server
// moved to another area between a check and the write would otherwise take a
// credential its new area never let this person hold.
func (i *Integrations) WriteMCPPersonalCredential(ctx context.Context, w PersonalCredentialWrite) error {
	by, scope, name, given := w.By, w.Scope, w.Server, w.Given
	if strings.TrimSpace(name) == "" {
		return ErrNoName
	}
	if err := domain.CheckWrittenHeaders(given.Headers); err != nil {
		return err
	}
	// Where the server is stored, read under its row's lock by the guard: the
	// credential records it, and is handed only for that row (NT-019).
	var (
		serverKind settings.ScopeKind
		serverAt   domain.Scope
		serverURL  string
		// The policy of the server's scope, read under the policies' lock held
		// shared until the commit, as the server's own write reads it: the
		// worker refreshes this grant through the same guard (NT-019).
		egress *domain.MCPEgress
		// configured is the write's own time, the one its row is stamped
		// with: one clock for rows that recorded it and rows that did not.
		configured time.Time
	)

	key := mcpUserCredentialName(name, by)
	return writeFolded(ctx, i.pool, i.settings, folded{
		guard: func(ctx context.Context, tx settings.DB) (err error) {
			serverKind, serverAt, serverURL, err = personalCredentialTarget(ctx, tx, name, w.Visible)
			if err != nil {
				return err
			}
			if egress, err = i.egressAtTx(ctx, tx, serverKind, serverAt); err != nil {
				return err
			}
			return tx.QueryRow(ctx, `select now()`).Scan(&configured)
		},
		by: by, scope: scope, action: "mcp_credential.configured", target: name,
		set: settings.Setting{
			ScopeKind: settings.ScopeInstallation,
			Kind:      settings.KindMCPUserCredential, Name: key,
			Enabled: true, UpdatedBy: string(by),
		},
		fold: func(stored settings.Setting) (settings.Setting, any, error) {
			target := mcpServerRuntimeScope(serverKind, serverAt)
			kept := domain.ReadMCPCredentials(stored.Secret)
			held, err := storedPersonalCredential(stored, name, by)
			if stored.Kind != "" && (err != nil || !sameServerRow(held.serverRuntime(), target)) {
				// Stored for a server of the name stored elsewhere, since
				// removed: nothing of it carries over to this one (NT-019).
				kept, held = domain.MCPCredentials{}, storedMCPUserCredential{}
			}
			merged := given.Apply(kept).ForTransport(domain.TransportHTTP)
			merged.OAuth = domain.Regranted(kept.OAuth, merged.OAuth)
			if merged.Empty() {
				return settings.Setting{}, nil, ErrNoMCPCredential
			}
			if err := domain.CheckOAuthUsable(merged.OAuth); err != nil {
				return settings.Setting{}, nil, err
			}
			if err := domain.CheckHeaderNames(merged.Headers); err != nil {
				return settings.Setting{}, nil, err
			}
			if err := withinEgress(egress, serverURL, merged); err != nil {
				return settings.Setting{}, nil, err
			}
			value, err := json.Marshal(storedMCPUserCredential{
				Server: name, Principal: string(by),
				ServerAt:     serverRow(serverKind, serverAt),
				HasHeaders:   len(merged.Headers) > 0,
				HasOAuth:     merged.OAuth != nil && !merged.OAuth.Empty(),
				ConfiguredAt: configured,
				Refused:      stillRefused(held, kept, merged),
			})
			if err != nil {
				return settings.Setting{}, nil, fmt.Errorf(
					"admin: encode personal MCP credential: %w", err)
			}
			return settings.Setting{
					ScopeKind: settings.ScopeInstallation,
					Kind:      settings.KindMCPUserCredential, Name: key,
					Value: value, Secret: merged.Sealed(),
					Enabled: true, UpdatedBy: string(by),
				}, map[string]any{
					"server": name, "principal": string(by),
					"tokenChanged":   given.Token != nil,
					"headersChanged": given.Headers != nil,
					"oauthChanged":   given.OAuth != nil,
					"hasHeaders":     len(merged.Headers) > 0,
					"hasOAuth":       merged.OAuth != nil && !merged.OAuth.Empty(),
				}, nil
		},
	})
}

func (i *Integrations) DeleteMCPPersonalCredential(
	ctx context.Context, by domain.UserID, scope domain.Scope, name string,
) error {
	if strings.TrimSpace(name) == "" {
		return ErrNoName
	}
	key := mcpUserCredentialName(name, by)
	detail, err := json.Marshal(map[string]any{
		"server": name, "principal": string(by),
	})
	if err != nil {
		return fmt.Errorf("admin: encode personal MCP credential removal: %w", err)
	}

	tx, err := i.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("admin: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := i.settings.DeleteTx(ctx, tx,
		settings.ScopeInstallation, domain.Scope{},
		settings.KindMCPUserCredential, key); err != nil {
		return err
	}
	if err := Record(ctx, tx, Event{
		Principal: by, Scope: scope, Action: "mcp_credential.removed",
		Target: name, Detail: detail,
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// personalCredentialTarget is the server a person may hold a credential for:
// remote, not a GitHub App, and reached by one of their scopes. Its row is held
// for share until the write commits, so it cannot move or change under it. A
// server out of reach answers as one that does not exist. Its URL is answered
// with it: the egress policy judges the address the row holds.
func personalCredentialTarget(
	ctx context.Context, tx settings.DB, name string, visible []domain.Scope,
) (settings.ScopeKind, domain.Scope, string, error) {
	var kind, company, area string
	var raw []byte
	err := tx.QueryRow(ctx, `
		select scope_kind, company_id, area_id, value from settings
		where kind = $1 and name = $2 for share`, string(settings.KindMCPServer), name,
	).Scan(&kind, &company, &area, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", domain.Scope{}, "", ErrMCPServerUnknown
	}
	if err != nil {
		return "", domain.Scope{}, "", fmt.Errorf("admin: read MCP server %s: %w", name, err)
	}
	// Both ways, as the listing has it: a server the person's scopes inherit,
	// and one stored in a scope a grant of theirs contains, such as an area
	// of their company (NT-019).
	runtime := storedRuntimeScope(kind, company, area)
	reached := func(v domain.Scope) bool { return runtime.Contains(v) || v.Contains(runtime) }
	if !slices.ContainsFunc(visible, reached) {
		return "", domain.Scope{}, "", ErrMCPServerUnknown
	}
	var stored storedServer
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &stored); err != nil {
			return "", domain.Scope{}, "", fmt.Errorf("admin: decode MCP server %s: %w", name, err)
		}
	}
	transport := stored.Transport
	if transport == "" {
		transport = domain.TransportStdio
	}
	if transport != domain.TransportHTTP {
		return "", domain.Scope{}, "", ErrMCPPersonalCredentialLocal
	}
	if stored.GitHubApp != nil {
		return "", domain.Scope{}, "", ErrMCPPersonalCredentialApp
	}
	return settings.ScopeKind(kind), domain.Scope{Company: domain.CompanyID(company), Area: domain.AreaID(area)}, stored.URL, nil
}

func mcpUserCredentialName(server string, principal domain.UserID) string {
	return encodeSettingPart(server) + "." + encodeSettingPart(string(principal))
}

func storedPersonalCredential(
	set settings.Setting, server string, principal domain.UserID,
) (storedMCPUserCredential, error) {
	var stored storedMCPUserCredential
	if err := json.Unmarshal(set.Value, &stored); err != nil {
		return storedMCPUserCredential{}, fmt.Errorf("%w: %s: %v",
			ErrMCPPersonalCredentialCorrupt, set.Name, err)
	}
	if stored.Principal != string(principal) || rowServer(stored, set.Name) != server {
		return storedMCPUserCredential{}, fmt.Errorf("%w: %s",
			ErrMCPPersonalCredentialCorrupt, set.Name)
	}
	return stored, nil
}

func encodeSettingPart(s string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}

func rowServer(stored storedMCPUserCredential, name string) string {
	if stored.Server != "" {
		return stored.Server
	}
	server, _, ok := strings.Cut(name, ".")
	if !ok {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(server)
	if err != nil {
		return ""
	}
	return string(raw)
}

// RequestMCPProbe records that an operator asked a worker to reach a server.
//
// The API process must not do this itself. For stdio it would start code in
// the API pod, not in the worker that will later offer the tools to agents.
// The request is therefore a small durable queue item: the worker consumes it
// and runs the same connection path ordinary reconciliation uses.
func (i *Integrations) RequestMCPProbe(
	ctx context.Context, by domain.UserID, scope domain.Scope, name string,
) error {
	at, err := i.at(ctx, name, scope)
	if err != nil {
		return err
	}
	return i.RequestMCPProbeAt(ctx, by, at, name)
}

// RequestMCPProbeAt asks for a probe of the server at the exact row a door
// authorized, held while the request is written (NT-019).
func (i *Integrations) RequestMCPProbeAt(ctx context.Context, by domain.UserID, at MCPServerAt, name string) error {
	if strings.TrimSpace(name) == "" {
		return ErrNoName
	}
	return writeFolded(ctx, i.pool, i.settings, folded{
		guard: func(ctx context.Context, tx settings.DB) error {
			enabled, err := lockMCPServerAt(ctx, tx, at, name)
			if err == nil && !enabled {
				return ErrMCPServerDisabled
			}
			return err
		},
		by: by, scope: at.Audit, action: "mcp_server.probe_requested", target: name,
		set: settings.Setting{
			ScopeKind: settings.ScopeInstallation,
			Kind:      kindMCPProbe,
			Name:      name,
			// The row the probe was asked of, which the worker checks
			// before it acts (NT-019).
			Value:     probeRequestValue(at.Kind, at.Stored),
			Enabled:   true,
			UpdatedBy: string(by),
		},
		detail: map[string]any{"server": name},
	})
}

// ClaimMCPProbes returns the explicit probe requests this worker owns now,
// each with the row it was asked of, removing them in the same statement.
func (i *Integrations) ClaimMCPProbes(ctx context.Context, limit int) ([]MCPServerRequest, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := i.pool.Query(ctx, `
		with picked as materialized (
			select scope_kind, company_id, area_id, kind, name
			from settings
			where scope_kind = $1 and company_id = '' and area_id = '' and kind = $2
			order by updated_at
			for update skip locked
			limit $3
		)
		delete from settings s
		using picked p
		where s.scope_kind = p.scope_kind
		  and s.company_id = p.company_id
		  and s.area_id = p.area_id
		  and s.kind = p.kind
		  and s.name = p.name
		returning s.name, s.value`,
		string(settings.ScopeInstallation), string(kindMCPProbe), limit)
	if err != nil {
		return nil, fmt.Errorf("admin: claim MCP probes: %w", err)
	}
	defer rows.Close()

	var out []MCPServerRequest
	for rows.Next() {
		var (
			name string
			raw  []byte
		)
		if err := rows.Scan(&name, &raw); err != nil {
			return nil, fmt.Errorf("admin: read claimed MCP probe: %w", err)
		}
		out = append(out, MCPServerRequest{Name: name, Scope: requestedScope(raw)})
	}
	return out, rows.Err()
}

/*
RefreshMCPServerOAuth persists the grant a worker received from an OAuth
refresh.

It is deliberately not PutMCPServer with a different caller. Refresh is the
worker preserving an operator's earlier credential decision, not a new
configuration act by a person. It still takes the one configuration write path:
the stored secret and the event that explains it commit together.
*/
//
// It lands on the row the worker connected, named by r.Scope, and on no other
// of the name: a late refresh of a server since removed and stored again
// elsewhere, even with the same grant, finds nothing to rewrite (NT-019).
func (i *Integrations) RefreshMCPServerOAuth(ctx context.Context, r MCPOAuthRefresh) error {
	name, was, next := r.Server, r.Was, r.Next
	if strings.TrimSpace(name) == "" {
		return ErrNoName
	}
	if next.Empty() {
		return ErrOAuthGrantChanged
	}
	resolve := swapFrom(was, next)
	if r.Principal != "" {
		return i.refreshMCPPersonalOAuth(ctx, r, resolve)
	}
	return i.refreshServerOAuth(ctx, r, resolve)
}

// grantResolver is what a refresh writes, given the grant stored now under
// the row's lock: the next grant, or a refusal that writes nothing.
type grantResolver func(current domain.MCPOAuthGrant) (domain.MCPOAuthGrant, error)

// swapFrom writes next only over the grant the worker refreshed: one changed
// since by anybody else is not overwritten.
func swapFrom(was, next domain.MCPOAuthGrant) grantResolver {
	return func(current domain.MCPOAuthGrant) (domain.MCPOAuthGrant, error) {
		if !current.Equal(was) {
			return domain.MCPOAuthGrant{}, ErrOAuthGrantChanged
		}
		return next, nil
	}
}

func (i *Integrations) refreshServerOAuth(ctx context.Context, r MCPOAuthRefresh, resolve grantResolver) error {
	name := r.Server
	// Sealed under the scope of the row it rewrites: an area's server
	// refreshed into an installation row would leave two rows for one name,
	// which the database refuses.
	kind, at := storedAt(r.Scope)
	return writeFolded(ctx, i.pool, i.settings, folded{
		by:     domain.SystemWorker,
		scope:  mcpServerRuntimeScope(kind, at),
		action: "mcp_oauth.refreshed",
		target: name,
		set: settings.Setting{
			ScopeKind: kind, Scope: at,
			Kind: settings.KindMCPServer, Name: name,
			UpdatedBy: string(domain.SystemWorker),
		},
		fold: func(stored settings.Setting) (settings.Setting, any, error) {
			if stored.Kind == "" {
				return settings.Setting{}, nil, ErrOAuthGrantChanged
			}
			var server storedServer
			if len(stored.Value) > 0 {
				if err := json.Unmarshal(stored.Value, &server); err != nil {
					return settings.Setting{}, nil, fmt.Errorf(
						"admin: read the stored server for %s: %w", name, err)
				}
			}
			transport := server.Transport
			if transport == "" {
				transport = domain.TransportStdio
			}
			if transport != domain.TransportHTTP {
				return settings.Setting{}, nil, ErrOAuthGrantChanged
			}

			creds := domain.ReadMCPCredentials(stored.Secret).ForTransport(domain.TransportHTTP)
			if creds.OAuth == nil {
				return settings.Setting{}, nil, ErrOAuthGrantChanged
			}
			was := *creds.OAuth
			next, err := resolve(was)
			if err != nil {
				return settings.Setting{}, nil, err
			}
			kept := domain.KeptGeneration(was, next)
			merged := domain.MCPCredentialPatch{OAuth: &kept}.Apply(creds).ForTransport(domain.TransportHTTP)
			server.HasOAuth = merged.OAuth != nil && !merged.OAuth.Empty()
			value, err := json.Marshal(server)
			if err != nil {
				return settings.Setting{}, nil, fmt.Errorf("admin: encode MCP server: %w", err)
			}

			return settings.Setting{
					ScopeKind: kind, Scope: at,
					Kind: settings.KindMCPServer, Name: name,
					Value: value, Secret: merged.Sealed(),
					ClearSecret: merged.Empty(),
					Enabled:     stored.Enabled, UpdatedBy: string(domain.SystemWorker),
				}, map[string]any{
					"accessTokenChanged":  was.AccessToken != next.AccessToken,
					"refreshTokenChanged": was.RefreshToken != next.RefreshToken,
					"tokenTypeChanged":    was.TokenType != next.TokenType,
					"expiresAtChanged":    was.ExpiresAtUnix != next.ExpiresAtUnix,
					"scopesChanged":       !slices.Equal(was.Scopes, next.Scopes),
					"hasRefreshToken":     next.RefreshToken != "",
					"scopeCount":          len(next.Scopes),
				}, nil
		},
	})
}

func (i *Integrations) refreshMCPPersonalOAuth(ctx context.Context, r MCPOAuthRefresh, resolve grantResolver) error {
	name, principal := r.Server, r.Principal
	key := mcpUserCredentialName(name, principal)
	return writeFolded(ctx, i.pool, i.settings, folded{
		by:     domain.SystemWorker,
		scope:  domain.Scope{Company: domain.Installation},
		action: "mcp_personal_oauth.refreshed",
		target: name,
		set: settings.Setting{
			ScopeKind: settings.ScopeInstallation,
			Kind:      settings.KindMCPUserCredential, Name: key,
			UpdatedBy: string(domain.SystemWorker),
		},
		fold: func(stored settings.Setting) (settings.Setting, any, error) {
			if stored.Kind == "" {
				return settings.Setting{}, nil, ErrOAuthGrantChanged
			}
			held, err := storedPersonalCredential(stored, name, principal)
			if err != nil {
				return settings.Setting{}, nil, err
			}
			if !sameServerRow(held.serverRuntime(), r.Scope) {
				// Stored for a server of the name stored elsewhere: not the
				// credential the worker refreshed (NT-019).
				return settings.Setting{}, nil, ErrOAuthGrantChanged
			}
			creds := domain.ReadMCPCredentials(stored.Secret).ForTransport(domain.TransportHTTP)
			if creds.OAuth == nil {
				return settings.Setting{}, nil, ErrOAuthGrantChanged
			}
			was := *creds.OAuth
			next, err := resolve(was)
			if err != nil {
				return settings.Setting{}, nil, err
			}
			kept := domain.KeptGeneration(was, next)
			merged := domain.MCPCredentialPatch{OAuth: &kept}.Apply(creds).ForTransport(domain.TransportHTTP)
			value, err := json.Marshal(storedMCPUserCredential{
				Server: name, Principal: string(principal), ServerAt: held.ServerAt,
				HasHeaders: len(merged.Headers) > 0,
				HasOAuth:   merged.OAuth != nil && !merged.OAuth.Empty(),
				// The worker's rewrite, not the person's: when they configured
				// it stays what it was.
				ConfiguredAt: held.configuredOr(stored.UpdatedAt),
			})
			if err != nil {
				return settings.Setting{}, nil, fmt.Errorf(
					"admin: encode personal MCP credential: %w", err)
			}

			return settings.Setting{
					ScopeKind: settings.ScopeInstallation,
					Kind:      settings.KindMCPUserCredential, Name: key,
					Value: value, Secret: merged.Sealed(),
					ClearSecret: merged.Empty(),
					Enabled:     stored.Enabled, UpdatedBy: string(domain.SystemWorker),
				}, map[string]any{
					"server": name, "principal": string(principal),
					"accessTokenChanged":  was.AccessToken != next.AccessToken,
					"refreshTokenChanged": was.RefreshToken != next.RefreshToken,
					"tokenTypeChanged":    was.TokenType != next.TokenType,
					"expiresAtChanged":    was.ExpiresAtUnix != next.ExpiresAtUnix,
					"scopesChanged":       !slices.Equal(was.Scopes, next.Scopes),
					"hasRefreshToken":     next.RefreshToken != "",
					"scopeCount":          len(next.Scopes),
				}, nil
		},
	})
}

// ForgettingHealth wires where observations are dropped when a server is
// removed. Optional: a store without it still removes the configuration.
func (i *Integrations) ForgettingHealth(h *Health) *Integrations {
	i.health = h
	return i
}

func (i *Integrations) DeleteMCPServer(ctx context.Context, by domain.UserID, scope domain.Scope, name string) error {
	return i.RemoveMCPServer(ctx, Removal{By: by, Scope: scope, Name: name})
}

// RemoveMCPServer deletes a server, if it is still at a revision the caller named.
func (i *Integrations) RemoveMCPServer(ctx context.Context, r Removal) error {
	by, scope, name := r.By, r.Scope, r.Name
	kind, at := r.At, r.Stored
	if kind == "" {
		var err error
		if kind, at, err = i.mcpServerAt(ctx, name); err != nil {
			return err
		}
	}
	tx, err := i.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("admin: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// The name before anything else, for the whole transaction: a creation of
	// it in another scope waits until this removal has decided and cleared.
	if err := LockMCPServerName(ctx, tx, name); err != nil {
		return err
	}

	// First of all, before the catalogue's lock below and before anything is dropped.
	if err := removalGuard(ctx, tx, i.settings, settings.Setting{
		ScopeKind: kind, Scope: at, Kind: settings.KindMCPServer, Name: name,
	}, &revised{expect: r.Expect, of: i.mcpRevision}); err != nil {
		return err
	}

	// Only the row this removal is about. Held, it cannot be replaced under
	// us. Gone while a server of the same name is stored elsewhere, the name
	// is another scope's now, and so are the tools and observations under it:
	// nothing here is this removal's (NT-019). Gone everywhere, the removal
	// still clears what is left under the name, as for a server a flag
	// started and nobody configured.
	if _, err := lockMCPServerAt(ctx, tx, MCPServerAt{Kind: kind, Stored: at}, name); errors.Is(err, ErrMCPServerUnknown) {
		var elsewhere bool
		if err := tx.QueryRow(ctx, `
			select exists (select 1 from settings where kind = $1 and name = $2)`,
			string(settings.KindMCPServer), name).Scan(&elsewhere); err != nil {
			return fmt.Errorf("admin: look for %s elsewhere: %w", name, err)
		}
		if elsewhere {
			return nil
		}
	} else if err != nil {
		return err
	}

	// Its tools go with it, in the same transaction: a worker may not be
	// running to notice, and the console would go on offering them.
	tools, err := dropServerTools(ctx, tx, name)
	if err != nil {
		return err
	}
	if err := i.settings.DeleteTx(ctx, tx, kind, at, settings.KindMCPServer, name); err != nil {
		return err
	}
	// Its sign-in's secret goes with it: nothing is left to sign in to.
	if err := i.settings.DeleteTx(ctx, tx, kind, at, settings.KindMCPOAuthLogin, name); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		delete from settings
		where scope_kind = $1 and company_id = '' and area_id = ''
		  and kind = $2 and (value->>'server' = $3 or name like $4)`,
		string(settings.ScopeInstallation), string(settings.KindMCPUserCredential), name,
		encodeSettingPart(name)+".%")
	if err != nil {
		return fmt.Errorf("admin: delete personal MCP credentials: %w", err)
	}
	detail, err := json.Marshal(map[string]any{
		"personalCredentialsRemoved": tag.RowsAffected(),
		"toolsRemoved":               tools,
	})
	if err != nil {
		return fmt.Errorf("admin: encode MCP server removal: %w", err)
	}
	if err := Record(ctx, tx, Event{
		Principal: by, Scope: scope, Action: "mcp_server.removed", Target: name,
		Detail: detail,
	}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if i.health == nil {
		return nil
	}
	// After the configuration, and separately: the removal has happened either
	// way, and a screen showing a stale observation is better than a server
	// that could not be removed because its observation could not be.
	return i.health.Forget(ctx, name)
}

// surfaceSize reports how many tools were brought in, or -1 for a server
// nobody has chosen a surface for. The two are different facts and an
// administrative record that showed both as zero would be recording the
// opposite of what happened for one of them.
func surfaceSize(surface *[]string) int {
	if surface == nil {
		return -1
	}
	return len(*surface)
}

package connectortools

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/fuseone/agents/internal/connectors"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

// Layer adds governed connector tools beside an existing tool layer.
type Layer struct {
	base          engine.Tools
	catalog       engine.Catalog
	content       engine.ContentStore
	vault         VaultClient
	sql           SQLRunner
	gravitee      engine.ApprovalEvidencer
	inspect       GraviteeInspectionRunner
	accept        GraviteeAcceptanceRunner
	answers       *TicketAnswers
	cloudflare    *CloudflareBlocker
	elasticsearch ElasticsearchSearcher
	evidence      EvidenceFetcher
	keycloak      *KeycloakClients

	mu        sync.RWMutex
	instances map[instanceKey]Instance
}

// SQLRunner executes one registered template under authority resolved by the
// platform. Kept smaller than SQLRuntime so the native boundary can be tested
// without a database or a Vault server.
type SQLRunner interface {
	RunBound(
		ctx context.Context, instance, templateID, contractDigest string,
		scope domain.Scope, params map[string]any,
	) (SQLResult, error)
}

type GraviteeInspectionRunner interface {
	Inspect(context.Context, string, engine.Call, GraviteeInspectInput) (engine.ToolResult, error)
}

type GraviteeAcceptanceRunner interface {
	Accept(context.Context, string, engine.Call, GraviteeInspectInput) (engine.ToolResult, error)
}

type instanceKey struct {
	connector string
	name      string
}

func New(base engine.Tools, catalog engine.Catalog, content engine.ContentStore, vault VaultClient) *Layer {
	return &Layer{
		base: base, catalog: catalog, content: content, vault: vault,
		instances: map[instanceKey]Instance{},
	}
}

// WithSQLRuntime enables the SQL native path. Without it, a configured SQL
// instance remains unavailable rather than falling through to an MCP server.
func (l *Layer) WithSQLRuntime(sql SQLRunner) *Layer {
	l.sql = sql
	return l
}

// WithGraviteeInspector enables the trusted inspection/evidence boundary.
// Execution remains unavailable until the final activation wires its runtime.
func (l *Layer) WithGraviteeInspector(inspector engine.ApprovalEvidencer) *Layer {
	l.gravitee = inspector
	if runner, ok := inspector.(GraviteeInspectionRunner); ok {
		l.inspect = runner
	}
	return l
}

// WithGraviteeRuntime enables the write half only after the durable attempt
// journal and reconciler have been composed by the worker.
func (l *Layer) WithGraviteeRuntime(runtime GraviteeAcceptanceRunner) *Layer {
	l.accept = runtime
	return l
}

// WithSQLMetrics attaches process metrics after the worker registry exists.
// A test runner or another SQLRunner has no metrics hook to configure, which
// keeps the execution port itself small.
func (l *Layer) WithSQLMetrics(metrics SQLRuntimeMetrics) *Layer {
	if runtime, ok := l.sql.(*SQLRuntime); ok {
		runtime.WithMetrics(metrics)
	}
	return l
}

// WithTicketAnswers enables the platform's own ticket answer. Optional: an
// installation that wires no ticket store cannot govern an answer, and the
// tool is then unavailable rather than half-present.
func (l *Layer) WithTicketAnswers(answers *TicketAnswers) *Layer {
	l.answers = answers
	return l
}

func (l *Layer) SetInstances(instances []Instance) error {
	next := make(map[instanceKey]Instance, len(instances))
	// The name alone is an instance's identity (NT-019, migration 0108); the
	// key below is only how a tool id finds it.
	named := make(map[string]bool, len(instances))
	for _, instance := range instances {
		if !instance.Enabled {
			continue
		}
		if _, err := instance.ToolID("noop"); err != nil {
			return err
		}
		key := instanceKey{connector: instance.Connector, name: instance.Name}
		if named[instance.Name] {
			return fmt.Errorf("%w: %s", ErrDuplicateInstance, instance.Name)
		}
		named[instance.Name] = true
		next[key] = cloneInstance(instance)
	}
	l.mu.Lock()
	l.instances = next
	l.mu.Unlock()
	return nil
}

func (l *Layer) Effect(id domain.ToolID) (domain.Effect, bool) {
	if id == TicketAnswerTool {
		return domain.EffectWrite, l.answers != nil
	}
	if native, op, ok := l.native(id); ok {
		return operationEffect(op), native.Enabled && native.offers(op)
	}
	if l.catalog == nil {
		return domain.EffectUnknown, false
	}
	return l.catalog.Effect(id)
}

func (l *Layer) Dedupe(id domain.ToolID) (domain.ToolDedupe, bool) {
	if _, _, ok := l.native(id); ok {
		return domain.ToolDedupe{}, false
	}
	if l.catalog == nil {
		return domain.ToolDedupe{}, false
	}
	return l.catalog.Dedupe(id)
}

func (l *Layer) ApprovalBinding(call engine.Call) string {
	instance, op, ok := l.native(call.Tool)
	if !ok {
		if binder, ok := l.base.(engine.ApprovalBinder); ok {
			return binder.ApprovalBinding(call)
		}
		return ""
	}
	switch instance.Connector {
	case "sql":
		if op.ID != "sql.run_query_template" {
			return ""
		}
		args, ok := decodeSQLRunArgs(call.Args)
		if !ok {
			return ""
		}
		vault, ok := l.sqlVaultEndpoint(instance)
		if !ok {
			return ""
		}
		digest, _ := sqlContractDigest(instance.SQL, vault, args.TemplateID)
		return digest
	case "gravitee":
		if op.ID != "gravitee.accept_subscription" {
			return ""
		}
		vault, ok := l.graviteeVaultEndpoint(instance)
		if !ok {
			return ""
		}
		digest, _ := graviteeContractDigest(instance.Gravitee, vault, op.ID)
		return digest
	case "evidence":
		return evidenceApprovalBinding(instance, op, call)
	case "keycloak":
		return keycloakApprovalBinding(instance, op, call)
	default:
		return ""
	}
}

func (l *Layer) ApprovalEvidence(
	ctx context.Context, call engine.Call,
) (domain.ApprovalEvidence, error) {
	if call.Tool == TicketAnswerTool {
		if l.answers == nil {
			return domain.ApprovalEvidence{}, ErrUnavailable
		}
		return l.answers.ApprovalEvidence(ctx, call)
	}
	instance, op, ok := l.native(call.Tool)
	if !ok {
		if provider, ok := l.base.(engine.ApprovalEvidencer); ok {
			return provider.ApprovalEvidence(ctx, call)
		}
		return domain.ApprovalEvidence{}, nil
	}
	if instance.Connector != "gravitee" || op.ID != "gravitee.accept_subscription" {
		return domain.ApprovalEvidence{}, nil
	}
	if l.gravitee == nil {
		return domain.ApprovalEvidence{}, ErrUnavailable
	}
	return l.gravitee.ApprovalEvidence(ctx, call)
}

func (l *Layer) sqlVaultEndpoint(sql Instance) (VaultConfig, bool) {
	key := instanceKey{connector: "vault", name: sql.SQL.CredentialSource.VaultInstance}
	l.mu.RLock()
	vault, found := l.instances[key]
	l.mu.RUnlock()
	if !found || !vault.Enabled || !vault.Scope.Contains(sql.Scope) || vault.Vault.Address == "" {
		return VaultConfig{}, false
	}
	return vault.Vault, true
}

func (l *Layer) graviteeVaultEndpoint(gravitee Instance) (VaultConfig, bool) {
	key := instanceKey{connector: "vault", name: gravitee.Gravitee.CredentialSource.VaultInstance}
	l.mu.RLock()
	vault, found := l.instances[key]
	l.mu.RUnlock()
	if !found || !vault.Enabled || !vault.Scope.Contains(gravitee.Scope) || vault.Vault.Address == "" {
		return VaultConfig{}, false
	}
	if _, allowed := allowedPath(vault.Vault.AllowedPathPrefixes,
		gravitee.Gravitee.CredentialSource.Path); !allowed {
		return VaultConfig{}, false
	}
	return vault.Vault, true
}

func (l *Layer) Schema(id domain.ToolID) (string, string, map[string]any, bool) {
	if id == TicketAnswerTool {
		entry := TicketAnswerEntry()
		return string(id), entry.Description, ticketAnswerSchema(), l.answers != nil
	}
	instance, op, ok := l.native(id)
	if ok {
		schema, ok := schemaFor(op.ID)
		description := op.Summary
		if instance.Connector == "evidence" {
			description = evidenceDescription(instance, op)
		}
		if instance.Connector == "cloudflare" {
			description = cloudflareDescription(instance, op)
		}
		if instance.Connector == "keycloak" {
			description = keycloakDescription(instance, op)
		}
		return string(id), description, schema, ok && instance.Enabled && instance.offers(op)
	}
	if schemas, ok := l.catalog.(interface {
		Schema(domain.ToolID) (string, string, map[string]any, bool)
	}); ok {
		return schemas.Schema(id)
	}
	return "", "", nil, false
}

/*
Session follows the same precedence as every other resolution on this layer.

A tool a native connector claims has no MCP session to be missing: its
schema and its execution are the connector's, whatever an MCP server
registered under the colliding name — so a dead spoofed session must not
park runs the connector serves. Everything the layer does not claim stays
the catalogue's to answer, Connected included.
*/
func (l *Layer) Session(id domain.ToolID) (server string, live, owned bool) {
	if _, _, ok := l.native(id); ok {
		return "", false, false
	}
	if sessions, ok := l.catalog.(interface {
		Session(domain.ToolID) (string, bool, bool)
	}); ok {
		return sessions.Session(id)
	}
	return "", false, false
}

// Connected delegates liveness to the catalogue; a rig without one holds no
// sessions at all.
func (l *Layer) Connected(server string) bool {
	if connected, ok := l.catalog.(interface{ Connected(string) bool }); ok {
		return connected.Connected(server)
	}
	return false
}

func (l *Layer) Reserve(ctx context.Context, call engine.Call) error {
	if call.Tool == TicketAnswerTool {
		if l.answers == nil {
			return fmt.Errorf("%w: %s", ErrUnavailable, call.Tool)
		}
		// The ticket is the scope here: an answer published into a thread the
		// run does not belong to is the one mistake this tool could make.
		if !call.Ticket.Ref.Valid() {
			return ErrTicketAnswerScope
		}
		return nil
	}
	instance, op, ok := l.native(call.Tool)
	if !ok {
		if l.base == nil {
			return fmt.Errorf("connector: no tool layer for %s", call.Tool)
		}
		return l.base.Reserve(ctx, call)
	}
	if !instance.Enabled || !instance.offers(op) {
		return fmt.Errorf("%w: %s", ErrUnavailable, call.Tool)
	}
	if !instance.Reach().Reaches(call.Scope) {
		return fmt.Errorf("%w: %s in %s", ErrOutOfScope, call.Tool, call.Scope)
	}
	if instance.Connector == "sql" && op.ID == "sql.run_query_template" {
		current := l.ApprovalBinding(call)
		if current != call.ContractDigest && (current != "" || call.ContractDigest != "") {
			return ErrSQLContractChanged
		}
	}
	if instance.Connector == "evidence" && l.ApprovalBinding(call) != call.ContractDigest {
		return ErrEvidenceContractChanged
	}
	if instance.Connector == "keycloak" {
		if err := keycloakReserve(instance, op, call); err != nil {
			return err
		}
	}
	if instance.Connector == "gravitee" && op.ID == "gravitee.accept_subscription" {
		current := l.ApprovalBinding(call)
		if current == "" || current != call.ContractDigest {
			return ErrGraviteeContract
		}
		if call.ApprovalEvidence.Kind != ApprovalEvidenceGraviteeSubscription ||
			!call.ApprovalEvidence.Valid() || call.ApprovalEvidence.Ticket != call.Ticket.Ref {
			return ErrGraviteeEvidence
		}
	}
	return nil
}

func (l *Layer) Invoke(ctx context.Context, call engine.Call) (engine.ToolResult, error) {
	if call.Tool == TicketAnswerTool {
		if l.answers == nil {
			return engine.ToolResult{}, fmt.Errorf("%w: %s", ErrUnavailable, call.Tool)
		}
		return l.answers.Answer(ctx, call)
	}
	instance, op, ok := l.native(call.Tool)
	if !ok {
		if l.base == nil {
			return engine.ToolResult{}, fmt.Errorf("connector: no tool layer for %s", call.Tool)
		}
		return l.base.Invoke(ctx, call)
	}
	if !instance.offers(op) {
		return failed(CodeConnectorUnavailable), nil
	}
	switch instance.Connector {
	case "vault":
		return l.invokeVaultNative(ctx, instance, op, call)
	case "sql":
		return l.invokeSQLNative(ctx, instance, op, call)
	case "gravitee":
		return l.invokeGraviteeNative(ctx, instance, op, call)
	case "cloudflare":
		return l.invokeCloudflareNative(ctx, instance, op, call)
	case "elasticsearch":
		return l.invokeElasticsearchNative(ctx, instance, op, call)
	case "evidence":
		return l.invokeEvidenceNative(ctx, instance, op, call)
	case "keycloak":
		return l.invokeKeycloakNative(ctx, instance, op, call)
	default:
		return failed(CodeConnectorUnavailable), nil
	}
}

func (l *Layer) native(id domain.ToolID) (Instance, connectors.Operation, bool) {
	connector, name, operation, ok := parseToolID(id)
	if !ok {
		return Instance{}, connectors.Operation{}, false
	}
	l.mu.RLock()
	instance, found := l.instances[instanceKey{connector: connector, name: name}]
	l.mu.RUnlock()
	if !found {
		return Instance{}, connectors.Operation{}, false
	}
	// Every operation of the instance's connector is claimed, offered or not.
	// One it withholds is unavailable here, never an MCP server's to answer:
	// a server publishing the same id would otherwise run it with none of the
	// connector's guards.
	_, op, found := connectors.OperationByID(connector + "." + operation)
	return cloneInstance(instance), op, found
}

func cloneInstance(in Instance) Instance {
	out := in
	out.Vault.AllowedPathPrefixes = slices.Clone(in.Vault.AllowedPathPrefixes)
	out.Gravitee.AllowedReferences = slices.Clone(in.Gravitee.AllowedReferences)
	out.SQL.Templates = slices.Clone(in.SQL.Templates)
	for i := range out.SQL.Templates {
		out.SQL.Templates[i].Parameters = slices.Clone(in.SQL.Templates[i].Parameters)
	}
	out.Evidence = cloneEvidence(in.Evidence)
	out.Cloudflare.ProtectedRanges = slices.Clone(in.Cloudflare.ProtectedRanges)
	out.Cloudflare.Lists = slices.Clone(in.Cloudflare.Lists)
	out.Keycloak.ManagedClients = slices.Clone(in.Keycloak.ManagedClients)
	out.Keycloak.ClientPrefixes = slices.Clone(in.Keycloak.ClientPrefixes)
	out.Keycloak.ExcludedClientIDs = slices.Clone(in.Keycloak.ExcludedClientIDs)
	out.SharedWith = slices.Clone(in.SharedWith)
	return out
}

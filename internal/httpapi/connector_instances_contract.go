package httpapi

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/settings"
)

func connectorInstanceInput(
	name string, body openapi.ConnectorInstanceInput,
) (settings.ScopeKind, domain.Scope, connectortools.Instance, *string, bool, error) {
	scope, err := connectorScope(body.ScopeKind, body.Company, body.Area)
	if err != nil {
		return "", domain.Scope{}, connectortools.Instance{}, nil, false, err
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	instance := connectortools.Instance{
		Name: name, Connector: strings.TrimSpace(body.Connector),
		Enabled: enabled, Vault: vaultConfigFromRequest(body.Vault),
		SQL: sqlConfigFromInput(body.Sql), Gravitee: graviteeConfigFromInput(body.Gravitee),
		Cloudflare:    cloudflareConfigFromInput(body.Cloudflare),
		Elasticsearch: elasticsearchConfigFromInput(body.Elasticsearch),
		Evidence:      evidenceConfigFromInput(body.Evidence),
		Keycloak:      keycloakConfigFromInput(body.Keycloak),
	}
	clear := body.ClearToken != nil && *body.ClearToken
	return settings.ScopeKind(body.ScopeKind), scope, instance, body.Token, clear, nil
}

func connectorScope(kind openapi.ConnectorScopeKind, company, area *string) (domain.Scope, error) {
	if !kind.Valid() {
		return domain.Scope{}, fmt.Errorf("unknown connector scope kind %q", kind)
	}
	scope := scopeParams(company, area)
	switch kind {
	case openapi.ConnectorScopeKindInstallation:
		if scope.Company != "" || scope.Area != "" {
			return domain.Scope{}, fmt.Errorf("installation connector scope must not name company or area")
		}
	case openapi.ConnectorScopeKindCompany:
		if scope.Company == "" || scope.Area != "" {
			return domain.Scope{}, fmt.Errorf("company connector scope needs company only")
		}
	case openapi.ConnectorScopeKindArea:
		if scope.Company == "" || scope.Area == "" {
			return domain.Scope{}, fmt.Errorf("area connector scope needs company and area")
		}
	}
	if err := realScope(scope); err != nil {
		return domain.Scope{}, err
	}
	return scope, nil
}

// realScope refuses a company or area no company or area could have (NT-019):
// "*" is the installation's company, and a row stored at company/* reads back
// as the installation's. An identifier in a form the platform would store
// differently is refused rather than folded, so the row is the one named.
func realScope(scope domain.Scope) error {
	if scope.Company != "" {
		if err := domain.ValidCompanyID(string(scope.Company)); err != nil {
			return err
		}
		if strings.TrimSpace(string(scope.Company)) != string(scope.Company) {
			return fmt.Errorf("company %q: no surrounding spaces", scope.Company)
		}
	}
	if scope.Area != "" {
		folded, err := domain.NormalizeAreaID(string(scope.Area))
		if err != nil {
			return err
		}
		if folded != scope.Area {
			return fmt.Errorf("area %q: the identifier is %q", scope.Area, folded)
		}
	}
	return nil
}

func vaultConfigFromRequest(in *openapi.ConnectorVaultConfig) connectortools.VaultConfig {
	if in == nil {
		return connectortools.VaultConfig{}
	}
	var namespace string
	if in.Namespace != nil {
		namespace = *in.Namespace
	}
	return connectortools.VaultConfig{
		Address: in.Address, Mount: in.Mount, Namespace: namespace,
		AllowedPathPrefixes: append([]string(nil), in.AllowedPathPrefixes...),
	}
}

func connectorInstanceResponse(instance connectortools.ConfiguredInstance) openapi.ConnectorInstance {
	item := openapi.ConnectorInstance{
		Name: instance.Name, Connector: instance.Connector, Enabled: instance.Enabled,
		HasToken: instance.HasToken, ScopeKind: openapi.ConnectorScopeKind(instance.ScopeKind),
		UpdatedBy: ptr(instance.UpdatedBy), UpdatedAt: ptr(instance.UpdatedAt),
	}
	company, area := responseScope(instance.ScopeKind, instance.Scope)
	item.Company, item.Area = company, area
	if instance.Connector == "vault" {
		item.Vault = ptr(vaultConfigToResponse(instance.Vault))
	}
	if instance.Connector == "sql" {
		item.Sql = ptr(sqlConfigToResponse(instance.SQL))
	}
	if instance.Connector == "gravitee" {
		item.Gravitee = ptr(graviteeConfigToResponse(instance.Gravitee))
	}
	if instance.Connector == "cloudflare" {
		item.Cloudflare = ptr(cloudflareConfigToAPI(instance.Cloudflare))
	}
	if instance.Connector == "elasticsearch" {
		item.Elasticsearch = ptr(elasticsearchConfigToAPI(instance.Elasticsearch))
	}
	if instance.Connector == "keycloak" {
		item.Keycloak = ptr(keycloakConfigToAPI(instance.Keycloak))
	}
	if instance.Connector == "evidence" {
		item.Evidence = ptr(openapi.ConnectorEvidenceSummary{
			BaseUrl: instance.Evidence.BaseURL, Queries: len(instance.Evidence.Queries),
		})
	}
	return item
}

func connectorInstanceDetailResponse(instance connectortools.ConfiguredInstance) openapi.ConnectorInstanceDetail {
	item := openapi.ConnectorInstanceDetail{
		Name: instance.Name, Connector: instance.Connector, Enabled: instance.Enabled,
		HasToken: instance.HasToken, ScopeKind: openapi.ConnectorScopeKind(instance.ScopeKind),
		UpdatedBy: ptr(instance.UpdatedBy), UpdatedAt: ptr(instance.UpdatedAt),
	}
	item.Company, item.Area = responseScope(instance.ScopeKind, instance.Scope)
	item.SharedWith = sharedWithOutput(instance.SharedWith)
	if instance.Connector == "vault" {
		item.Vault = ptr(vaultConfigToResponse(instance.Vault))
	}
	if instance.Connector == "sql" {
		item.Sql = ptr(sqlConfigToInput(instance.SQL))
	}
	if instance.Connector == "gravitee" {
		item.Gravitee = ptr(graviteeConfigToInput(instance.Gravitee))
	}
	if instance.Connector == "cloudflare" {
		item.Cloudflare = ptr(cloudflareConfigToAPI(instance.Cloudflare))
	}
	if instance.Connector == "elasticsearch" {
		item.Elasticsearch = ptr(elasticsearchConfigToAPI(instance.Elasticsearch))
	}
	if instance.Connector == "evidence" {
		item.Evidence = evidenceConfigToAPI(instance.Evidence)
	}
	if instance.Connector == "keycloak" {
		item.Keycloak = ptr(keycloakConfigToAPI(instance.Keycloak))
	}
	return item
}

/*
evidenceConfigFromInput and evidenceConfigToAPI cross the wire by the JSON both
shapes already share.

The declaration is deep and every field matters: a field a hand-written copy
forgot would be dropped without a word, and that is how a query loses its filter.
A value that cannot convert stays empty, which validation refuses.
*/
func evidenceConfigFromInput(in *openapi.ConnectorEvidenceConfig) connectortools.EvidenceConfig {
	var out connectortools.EvidenceConfig
	if in == nil {
		return out
	}
	raw, err := json.Marshal(in)
	if err != nil || json.Unmarshal(raw, &out) != nil {
		return connectortools.EvidenceConfig{}
	}
	return out
}

// evidenceConfigToAPI is for the detail, which only configurers read. The token
// lives sealed beside the declaration, never in it.
func evidenceConfigToAPI(cfg connectortools.EvidenceConfig) *openapi.ConnectorEvidenceConfig {
	var out openapi.ConnectorEvidenceConfig
	raw, err := json.Marshal(cfg)
	if err != nil || json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return &out
}

// elasticsearchConfigToAPI serves listing and detail alike: the whole shape
// is non-secret — the password lives sealed beside it, never in it.
func elasticsearchConfigToAPI(cfg connectortools.ElasticsearchConfig) openapi.ConnectorElasticsearchConfig {
	out := openapi.ConnectorElasticsearchConfig{
		BaseUrl: cfg.BaseURL, Username: cfg.Username, Index: cfg.Index,
	}
	if cfg.TimestampField != "" {
		out.TimestampField = ptr(cfg.TimestampField)
	}
	if cfg.IPField != "" {
		out.IpField = ptr(cfg.IPField)
	}
	if cfg.PathField != "" {
		out.PathField = ptr(cfg.PathField)
	}
	if cfg.StatusField != "" {
		out.StatusField = ptr(cfg.StatusField)
	}
	if cfg.MaxWindowDays != 0 {
		out.MaxWindowDays = ptr(cfg.MaxWindowDays)
	}
	return out
}

func elasticsearchConfigFromInput(in *openapi.ConnectorElasticsearchConfig) connectortools.ElasticsearchConfig {
	if in == nil {
		return connectortools.ElasticsearchConfig{}
	}
	out := connectortools.ElasticsearchConfig{
		BaseURL: in.BaseUrl, Username: in.Username, Index: in.Index,
	}
	if in.TimestampField != nil {
		out.TimestampField = *in.TimestampField
	}
	if in.IpField != nil {
		out.IPField = *in.IpField
	}
	if in.PathField != nil {
		out.PathField = *in.PathField
	}
	if in.StatusField != nil {
		out.StatusField = *in.StatusField
	}
	if in.MaxWindowDays != nil {
		out.MaxWindowDays = *in.MaxWindowDays
	}
	return out
}

// cloudflareConfigToAPI serves listing and detail alike: the whole shape is
// non-secret — the token lives sealed beside it, never in it.
func cloudflareConfigToAPI(cfg connectortools.CloudflareConfig) openapi.ConnectorCloudflareConfig {
	out := openapi.ConnectorCloudflareConfig{
		AccountId: cfg.AccountID, ListId: cfg.ListID,
	}
	if cfg.BaseURL != "" {
		out.BaseUrl = ptr(cfg.BaseURL)
	}
	if len(cfg.ProtectedRanges) > 0 {
		out.ProtectedRanges = ptr(append([]string{}, cfg.ProtectedRanges...))
	}
	if cfg.MaxBlocksPerDay != 0 {
		out.MaxBlocksPerDay = ptr(cfg.MaxBlocksPerDay)
	}
	out.Lists = cloudflareListsToAPI(cfg.Lists)
	if cfg.MaxEntries != 0 {
		out.MaxEntries = ptr(cfg.MaxEntries)
	}
	return out
}

func cloudflareConfigFromInput(in *openapi.ConnectorCloudflareConfig) connectortools.CloudflareConfig {
	if in == nil {
		return connectortools.CloudflareConfig{}
	}
	out := connectortools.CloudflareConfig{
		AccountID: in.AccountId, ListID: in.ListId,
	}
	if in.BaseUrl != nil {
		out.BaseURL = *in.BaseUrl
	}
	if in.ProtectedRanges != nil {
		out.ProtectedRanges = append([]string{}, (*in.ProtectedRanges)...)
	}
	if in.MaxBlocksPerDay != nil {
		out.MaxBlocksPerDay = *in.MaxBlocksPerDay
	}
	out.Lists = cloudflareListsFromInput(in.Lists)
	out.MaxEntries = deref(in.MaxEntries)
	return out
}

func graviteeConfigFromInput(in *openapi.ConnectorGraviteeInput) connectortools.GraviteeConfig {
	if in == nil {
		return connectortools.GraviteeConfig{}
	}
	return connectortools.GraviteeConfig{
		Address: in.Address, Organization: in.Organization, Environment: in.Environment,
		AllowedReferences: graviteeReferencesFromAPI(in.AllowedReferences),
		MinTTLSeconds:     in.MinTTLSeconds, MaxTTLSeconds: in.MaxTTLSeconds,
		AllowNoExpiry: in.AllowNoExpiry,
		CredentialSource: connectortools.GraviteeCredentialSource{
			Kind:          connectortools.GraviteeCredentialSourceKind(in.CredentialSource.Kind),
			VaultInstance: in.CredentialSource.VaultInstance,
			Path:          in.CredentialSource.Path, Field: in.CredentialSource.Field,
		},
	}
}

func graviteeConfigToResponse(cfg connectortools.GraviteeConfig) openapi.ConnectorGraviteeResponse {
	return openapi.ConnectorGraviteeResponse{
		Address: cfg.Address, Organization: cfg.Organization, Environment: cfg.Environment,
		AllowedReferences: graviteeReferencesToAPI(cfg.AllowedReferences),
		MinTTLSeconds:     cfg.MinTTLSeconds, MaxTTLSeconds: cfg.MaxTTLSeconds,
		AllowNoExpiry: cfg.AllowNoExpiry,
		CredentialSource: openapi.ConnectorGraviteeCredentialBinding{
			Kind:          openapi.ConnectorGraviteeCredentialBindingKind(cfg.CredentialSource.Kind),
			VaultInstance: cfg.CredentialSource.VaultInstance,
		},
	}
}

func graviteeConfigToInput(cfg connectortools.GraviteeConfig) openapi.ConnectorGraviteeInput {
	return openapi.ConnectorGraviteeInput{
		Address: cfg.Address, Organization: cfg.Organization, Environment: cfg.Environment,
		AllowedReferences: graviteeReferencesToAPI(cfg.AllowedReferences),
		MinTTLSeconds:     cfg.MinTTLSeconds, MaxTTLSeconds: cfg.MaxTTLSeconds,
		AllowNoExpiry: cfg.AllowNoExpiry,
		CredentialSource: openapi.ConnectorGraviteeCredentialSource{
			Kind:          openapi.ConnectorGraviteeCredentialSourceKind(cfg.CredentialSource.Kind),
			VaultInstance: cfg.CredentialSource.VaultInstance,
			Path:          cfg.CredentialSource.Path, Field: cfg.CredentialSource.Field,
		},
	}
}

func graviteeReferencesFromAPI(in []openapi.ConnectorGraviteeReference) []connectortools.GraviteeReference {
	out := make([]connectortools.GraviteeReference, 0, len(in))
	for _, reference := range in {
		out = append(out, connectortools.GraviteeReference{
			Type: connectortools.GraviteeReferenceType(reference.Type), ID: reference.Id,
		})
	}
	return out
}

func graviteeReferencesToAPI(in []connectortools.GraviteeReference) []openapi.ConnectorGraviteeReference {
	out := make([]openapi.ConnectorGraviteeReference, 0, len(in))
	for _, reference := range in {
		out = append(out, openapi.ConnectorGraviteeReference{
			Type: openapi.ConnectorGraviteeReferenceType(reference.Type), Id: reference.ID,
		})
	}
	return out
}

// sqlConfigToResponse is addressing plus the safe identity of the binding.
// Built field by field rather than by copying the struct: a field added to
// SQLConfig later must be a decision to expose it, not an inheritance.
func sqlConfigToResponse(cfg connectortools.SQLConfig) openapi.ConnectorSQLResponse {
	templates := make([]openapi.ConnectorSQLTemplateSummary, 0, len(cfg.Templates))
	for _, tpl := range cfg.Templates {
		templates = append(templates, openapi.ConnectorSQLTemplateSummary{
			Id: tpl.ID, Parameters: sqlParametersToResponse(tpl.Parameters),
			TimeoutSeconds: tpl.TimeoutSeconds, MaxRows: tpl.MaxRows, MaxBytes: tpl.MaxBytes,
		})
	}
	return openapi.ConnectorSQLResponse{
		Driver: openapi.ConnectorSQLResponseDriver(cfg.Driver),
		Host:   cfg.Host, Port: cfg.Port, Database: cfg.Database,
		Templates: templates,
		CredentialSource: openapi.ConnectorCredentialSource{
			Kind:          openapi.ConnectorCredentialSourceKind(cfg.CredentialSource.Kind),
			VaultInstance: cfg.CredentialSource.VaultInstance,
			Mount:         cfg.CredentialSource.Mount,
			Role:          cfg.CredentialSource.Role,
		},
	}
}

func sqlConfigFromInput(in *openapi.ConnectorSQLInput) connectortools.SQLConfig {
	if in == nil {
		return connectortools.SQLConfig{}
	}
	templates := make([]connectortools.SQLTemplate, 0, len(in.Templates))
	for _, tpl := range in.Templates {
		params := make([]connectortools.SQLParameter, 0, len(tpl.Parameters))
		for _, param := range tpl.Parameters {
			params = append(params, connectortools.SQLParameter{
				Name: param.Name, Type: connectortools.SQLParamType(param.Type),
			})
		}
		templates = append(templates, connectortools.SQLTemplate{
			ID: tpl.Id, SQL: tpl.Sql, Parameters: params,
			TimeoutSeconds: tpl.TimeoutSeconds, MaxRows: tpl.MaxRows, MaxBytes: tpl.MaxBytes,
		})
	}
	return connectortools.SQLConfig{
		Driver: connectortools.SQLDriver(in.Driver),
		Host:   in.Host, Port: in.Port, Database: in.Database,
		Templates: templates,
		CredentialSource: connectortools.CredentialSource{
			Kind:          connectortools.CredentialSourceKind(in.CredentialSource.Kind),
			VaultInstance: in.CredentialSource.VaultInstance,
			Mount:         in.CredentialSource.Mount,
			Role:          in.CredentialSource.Role,
		},
	}
}

func sqlConfigToInput(cfg connectortools.SQLConfig) openapi.ConnectorSQLInput {
	templates := make([]openapi.ConnectorSQLTemplate, 0, len(cfg.Templates))
	for _, tpl := range cfg.Templates {
		templates = append(templates, openapi.ConnectorSQLTemplate{
			Id: tpl.ID, Sql: tpl.SQL, Parameters: sqlParametersToResponse(tpl.Parameters),
			TimeoutSeconds: tpl.TimeoutSeconds, MaxRows: tpl.MaxRows, MaxBytes: tpl.MaxBytes,
		})
	}
	return openapi.ConnectorSQLInput{
		Driver: openapi.ConnectorSQLInputDriver(cfg.Driver),
		Host:   cfg.Host, Port: cfg.Port, Database: cfg.Database,
		CredentialSource: openapi.ConnectorCredentialSource{
			Kind:          openapi.ConnectorCredentialSourceKind(cfg.CredentialSource.Kind),
			VaultInstance: cfg.CredentialSource.VaultInstance,
			Mount:         cfg.CredentialSource.Mount, Role: cfg.CredentialSource.Role,
		},
		Templates: templates,
	}
}

func responseScope(kind settings.ScopeKind, scope domain.Scope) (*string, *string) {
	if kind == settings.ScopeInstallation {
		return nil, nil
	}
	company := string(scope.Company)
	if kind == settings.ScopeCompany {
		return &company, nil
	}
	area := string(scope.Area)
	return &company, &area
}

func vaultConfigToResponse(in connectortools.VaultConfig) openapi.ConnectorVaultConfig {
	out := openapi.ConnectorVaultConfig{
		Address: in.Address, Mount: in.Mount,
		AllowedPathPrefixes: append([]string(nil), in.AllowedPathPrefixes...),
	}
	if in.Namespace != "" {
		out.Namespace = ptr(in.Namespace)
	}
	return out
}

func sqlParametersToResponse(in []connectortools.SQLParameter) []openapi.ConnectorSQLParameter {
	out := make([]openapi.ConnectorSQLParameter, 0, len(in))
	for _, param := range in {
		out = append(out, openapi.ConnectorSQLParameter{
			Name: param.Name, Type: openapi.ConnectorSQLParameterType(param.Type),
		})
	}
	return out
}

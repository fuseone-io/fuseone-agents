import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api/client";
import { ifMatch, revised, revisionReads, written } from "@/lib/api/revision";
import type { components } from "@/lib/api/schema.gen";

export type MCPServer = components["schemas"]["MCPServer"];
export type MCPUserCredential = components["schemas"]["MCPUserCredential"];
export type MCPCredentialServer = components["schemas"]["MCPCredentialServer"];
export type MCPOAuthGrant = components["schemas"]["MCPOAuthGrant"];
export type MCPOAuthClient = components["schemas"]["MCPOAuthClient"];
export type MCPOAuthLogin = components["schemas"]["MCPOAuthLogin"];
export type MCPOAuthLoginInput = components["schemas"]["MCPOAuthLoginInput"];
export type MCPGitHubApp = components["schemas"]["MCPGitHubApp"];
export type ModelProvider = components["schemas"]["ModelProvider"];
export type IntegrationHealth = components["schemas"]["IntegrationHealth"];
export type GovernedConnector = components["schemas"]["GovernedConnector"];
export type ConnectorInstance = components["schemas"]["ConnectorInstance"];
export type ConnectorCloudflareConfig =
  components["schemas"]["ConnectorCloudflareConfig"];
export type ConnectorCloudflareList =
  components["schemas"]["ConnectorCloudflareList"];
export type ConnectorEvidenceConfig =
  components["schemas"]["ConnectorEvidenceConfig"];
export type ConnectorInstanceDetail =
  components["schemas"]["ConnectorInstanceDetail"];
export type ConnectorInstanceInput =
  components["schemas"]["ConnectorInstanceInput"];
export type ConnectorKeycloakMandates =
  components["schemas"]["ConnectorKeycloakMandates"];
export type ConnectorScopeKind = components["schemas"]["ConnectorScopeKind"];
/** What names one instance: a read by name needs nothing else. */
export type ConnectorInstanceKey = Pick<
  ConnectorInstance,
  "name" | "scopeKind" | "company" | "area"
>;
export type ConnectorVaultConfig =
  components["schemas"]["ConnectorVaultConfig"];

export const integrationKeys = {
  all: ["integrations"] as const,
  list: () => [...integrationKeys.all, "list"] as const,
  mcpCredentials: () => [...integrationKeys.all, "mcp-credentials"] as const,
  mcpServer: (name: string) =>
    [...integrationKeys.all, "mcp-server", name] as const,
  mcpRediscovery: (name: string) =>
    [...integrationKeys.all, "mcp-rediscovery", name] as const,
  provider: (name: string) =>
    [...integrationKeys.all, "provider", name] as const,
  connectorCatalog: () =>
    [...integrationKeys.all, "connectors", "catalog"] as const,
  connectorInstances: () =>
    [...integrationKeys.all, "connectors", "instances"] as const,
  connectorInstance: (instance: ConnectorInstanceKey) =>
    [
      ...integrationKeys.connectorInstances(),
      instance.scopeKind,
      instance.company ?? "",
      instance.area ?? "",
      instance.name,
    ] as const,
};

export function useIntegrations(enabled = true) {
  return useQuery({
    queryKey: integrationKeys.list(),
    queryFn: async () => unwrap(await api.GET("/admin/integrations")),
    enabled,
  });
}

/** One tool server as it is stored now, with the revision a write over it answers. */
export async function readMCPServer(name: string) {
  return revised(
    await api.GET("/admin/integrations/mcp-servers/{name}", {
      params: { path: { name } },
    }),
  );
}

/**
 * One tool server, read by name where it is edited. Read again on every mount:
 * a form seeded from a cached copy would save over a version nobody saw.
 */
export function useMCPServerRevision(name: string | undefined) {
  return useQuery({
    queryKey: integrationKeys.mcpServer(name ?? ""),
    queryFn: () => readMCPServer(name!),
    enabled: Boolean(name),
    ...revisionReads,
  });
}

/**
 * A row's scope, as a write names it; nothing for a row that predates scopes.
 * Only the outer spaces of a typed identifier go, as the connectors' do: the
 * case stays, since the server refuses one it would store differently.
 */
export function storedScope(row: {
  scopeKind?: ConnectorScopeKind;
  company?: string;
  area?: string;
}) {
  if (!row.scopeKind) return {};
  return {
    scopeKind: row.scopeKind,
    company: row.scopeKind === "installation" ? undefined : row.company?.trim(),
    area: row.scopeKind === "area" ? row.area?.trim() : undefined,
  };
}

export function usePutMCPServer() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async (input: {
      name: string;
      /**
       * Where the server is stored (NT-019). Absent is the installation. An
       * existing server's is sent back as read: written elsewhere, its name
       * is another scope's and the write is refused.
       */
      scope?: Pick<MCPServer, "scopeKind" | "company" | "area">;
      transport: "stdio" | "http";
      protocolMode: "auto" | "legacy";
      command: string;
      args: string[];
      url: string;
      /**
       * Absent leaves the stored one; an empty string removes it.
       *
       * Two different requests that a truthiness check collapses into one —
       * which is how the page grew a revoke button that did not revoke: it
       * sent an empty token, the client dropped it as falsy, and the server
       * read the silence as "keep what you have".
       */
      token?: string;
      /**
       * Exact HTTP headers for remote credentials that are not bearer tokens.
       * Absent leaves stored headers alone; an empty object revokes them.
       */
      headers?: Record<string, string>;
      /**
       * Absent leaves the stored OAuth grant; an empty object removes it.
       * A non-empty grant becomes the active HTTP credential and replaces a
       * stored bearer.
       */
      oauth?: MCPOAuthGrant;
      /**
       * Absent leaves the stored GitHub App; an empty object removes it. One
       * without a private key keeps the stored key.
       */
      githubApp?: MCPGitHubApp;
      /**
       * How people sign in to the server from their browser. Absent leaves
       * the stored one; an empty object removes it with its client secret.
       * Otherwise it is the configuration, whole, and a client secret left
       * out is kept.
       */
      oauthLogin?: MCPOAuthLoginInput;
      /**
       * Variables a local server is given. Omitted when the field was left
       * alone, because an empty object means "clear them" and an absent one
       * means "leave what is stored" — an edit to a command must not silently
       * drop a credential.
       */
      env?: Record<string, string>;
      /**
       * Managed configuration content for a local server. Omitted keeps the
       * stored file; an empty string removes it.
       */
      configFile?: string;
      /**
       * Variable that receives the managed config file path. Empty means the
       * platform default; omitted leaves the stored choice alone.
       */
      configFileEnv?: string;
      rateLimit?: components["schemas"]["MCPRateLimit"];
      callTimeoutSeconds?: number;
      cache?: components["schemas"]["MCPResultCache"];
      stdioEgress?: components["schemas"]["MCPStdioEgress"];
      acceptsLocalExecution: boolean;
      enabled: boolean;
      /** The revision this write answers; connecting a new server has none. */
      etag?: string;
    }) =>
      written(
        await api.PUT("/admin/integrations/mcp-servers/{name}", {
          params: { path: { name: input.name }, header: ifMatch(input.etag) },
          body: {
            ...storedScope(input.scope ?? {}),
            transport: input.transport,
            protocolMode: input.protocolMode,
            command: input.command,
            args: input.args,
            url: input.url,
            // Omitted rather than emptied: an empty one would read as
            // "clear it", and correcting a URL must not drop the token.
            token: input.token,
            headers: input.headers,
            oauth: input.oauth,
            githubApp: input.githubApp,
            oauthLogin: input.oauthLogin,
            env: input.env,
            configFile: input.configFile,
            configFileEnv: input.configFileEnv,
            rateLimit: input.rateLimit,
            callTimeoutSeconds: input.callTimeoutSeconds,
            cache: input.cache,
            stdioEgress: input.stdioEgress,
            acceptsLocalExecution: input.acceptsLocalExecution,
            enabled: input.enabled,
          },
        }),
      ),
    // Returned, so the write is not done until the server has been read
    // again: the next write on the page answers the revision this one made.
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: integrationKeys.all }),
  });
}

export function useDeleteMCPServer() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async ({ name, etag }: { name: string; etag: string }) =>
      unwrap(
        await api.DELETE("/admin/integrations/mcp-servers/{name}", {
          params: { path: { name }, header: ifMatch(etag) },
        }),
      ),
    // Refused as stale or not, what is on screen may be older than what is
    // stored: show it again either way.
    onSettled: () =>
      void queryClient.invalidateQueries({ queryKey: integrationKeys.all }),
  });
}

export function useMCPUserCredentials(enabled = true) {
  return useQuery({
    queryKey: integrationKeys.mcpCredentials(),
    queryFn: async () => unwrap(await api.GET("/integrations/mcp-credentials")),
    enabled,
  });
}

export function useConnectorCatalog(enabled = true) {
  return useQuery({
    queryKey: integrationKeys.connectorCatalog(),
    queryFn: async () =>
      unwrap(await api.GET("/admin/integrations/connectors/catalog")),
    enabled,
  });
}

export function useConnectorInstances(enabled = true) {
  return useQuery({
    queryKey: integrationKeys.connectorInstances(),
    queryFn: async () =>
      unwrap(await api.GET("/admin/integrations/connectors/instances")),
    enabled,
  });
}

/**
 * One connector instance as it is stored now, with the revision a write over
 * it answers. Body and revision come from one read of one row.
 */
export async function readConnectorInstance(instance: ConnectorInstanceKey) {
  const detail = revised(
    await api.GET("/admin/integrations/connectors/instances/{name}", {
      params: {
        path: { name: instance.name },
        query: {
          scopeKind: instance.scopeKind,
          company: instance.company,
          area: instance.area,
        },
      },
    }),
  );
  if (!detail.body) throw new Error("connector instance detail is missing");
  return detail;
}

export function useConnectorInstance(
  instance: ConnectorInstanceKey | undefined,
) {
  return useQuery({
    queryKey: instance
      ? integrationKeys.connectorInstance(instance)
      : [...integrationKeys.connectorInstances(), "detail", "idle"],
    queryFn: async () => {
      if (!instance) throw new Error("connector instance is required");
      return readConnectorInstance(instance);
    },
    enabled: Boolean(instance),
    // A cached authored boundary must not seed a read-edit-write form while a
    // fresher detail is loading. The form reads defaultValues only once.
    ...revisionReads,
  });
}

/**
 * For a Keycloak instance not saved yet: the active standing approvals that
 * would release its writes under this name and scope. A removal revokes none,
 * so a name used before brings them back (NT-021). Under the instances' key,
 * so a save or a removal asks again.
 */
export function useKeycloakMandatePreview(key: ConnectorInstanceKey | undefined) {
  return useQuery({
    queryKey: [
      ...integrationKeys.connectorInstances(),
      "keycloak-mandates",
      key?.scopeKind ?? "",
      key?.company ?? "",
      key?.area ?? "",
      key?.name ?? "",
    ] as const,
    queryFn: async () => {
      if (!key) throw new Error("a name and a scope are required");
      return unwrap(
        await api.GET("/admin/integrations/connectors/keycloak-mandates", {
          params: { query: key },
        }),
      );
    },
    enabled: Boolean(key),
    // Never fresh: the console keeps reads fresh for five seconds, and a
    // count served from that cache with no read behind it is a guess. Every
    // visit to a name reads again; the form shows only a read that answered.
    staleTime: 0,
  });
}

export function usePutConnectorInstance() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async (input: {
      name: string;
      body: ConnectorInstanceInput;
      /** The revision this write answers; a new instance has none. */
      etag?: string;
    }) =>
      unwrap(
        await api.PUT("/admin/integrations/connectors/instances/{name}", {
          params: { path: { name: input.name }, header: ifMatch(input.etag) },
          body: input.body,
        }),
      ),
    onSuccess: () =>
      void queryClient.invalidateQueries({ queryKey: integrationKeys.all }),
  });
}

export function useDeleteConnectorInstance() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async ({
      instance,
      etag,
    }: {
      instance: ConnectorInstance;
      etag: string;
    }) =>
      unwrap(
        await api.DELETE("/admin/integrations/connectors/instances/{name}", {
          params: {
            header: ifMatch(etag),
            path: { name: instance.name },
            query: {
              scopeKind: instance.scopeKind,
              company: instance.company,
              area: instance.area,
            },
          },
        }),
      ),
    onSettled: () =>
      void queryClient.invalidateQueries({ queryKey: integrationKeys.all }),
  });
}

export function usePutMCPUserCredential() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async (input: {
      name: string;
      token?: string;
      headers?: Record<string, string>;
      oauth?: MCPOAuthGrant;
    }) =>
      unwrap(
        await api.PUT("/integrations/mcp-credentials/{name}", {
          params: { path: { name: input.name } },
          body: {
            token: input.token,
            headers: input.headers,
            oauth: input.oauth,
          },
        }),
      ),
    onSuccess: () =>
      void queryClient.invalidateQueries({
        queryKey: integrationKeys.mcpCredentials(),
      }),
  });
}

/**
 * Begins the signed-in person's browser sign-in to a server, and answers the
 * address to send their browser to. Nothing is stored until it comes back.
 */
export function useStartMCPSignIn() {
  return useMutation({
    mutationFn: async (name: string) =>
      unwrap(
        await api.POST("/integrations/mcp-credentials/{name}/oauth/start", {
          params: { path: { name } },
        }),
      ),
  });
}

export function useDeleteMCPUserCredential() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async (name: string) =>
      unwrap(
        await api.DELETE("/integrations/mcp-credentials/{name}", {
          params: { path: { name } },
        }),
      ),
    onSuccess: () =>
      void queryClient.invalidateQueries({
        queryKey: integrationKeys.mcpCredentials(),
      }),
  });
}

export function useProbeMCPServer() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async (name: string) =>
      unwrap(
        await api.POST("/admin/integrations/mcp-servers/{name}/probe", {
          params: { path: { name } },
        }),
      ),
    onSuccess: () =>
      void queryClient.invalidateQueries({ queryKey: integrationKeys.all }),
  });
}

/** One model provider as it is stored now, with the revision a write over it answers. */
export async function readProvider(name: string) {
  return revised(
    await api.GET("/admin/integrations/providers/{name}", {
      params: { path: { name } },
    }),
  );
}

/** One model provider, read by name where it is edited, and again on every mount. */
export function useProviderRevision(name: string | undefined) {
  return useQuery({
    queryKey: integrationKeys.provider(name ?? ""),
    queryFn: () => readProvider(name!),
    enabled: Boolean(name),
    ...revisionReads,
  });
}

/**
 * An omitted key keeps the stored one, so the form sends nothing rather than
 * an empty string when the operator left the field alone.
 */
export function usePutProvider() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async (input: {
      name: string;
      kind: "anthropic" | "openai_compatible";
      baseUrl: string;
      models?: string[];
      autoToolChoiceModels?: string[];
      apiKey?: string;
      enabled: boolean;
      /** The revision this write answers; adding a provider has none. */
      etag?: string;
      /** Where the provider is stored (NT-019). Absent is the installation. */
      scope?: Pick<ModelProvider, "scopeKind" | "company" | "area">;
    }) =>
      unwrap(
        await api.PUT("/admin/integrations/providers/{name}", {
          params: { path: { name: input.name }, header: ifMatch(input.etag) },
          body: {
            ...storedScope(input.scope ?? {}),
            kind: input.kind,
            baseUrl: input.baseUrl,
            models: input.models,
            autoToolChoiceModels: input.autoToolChoiceModels,
            enabled: input.enabled,
            ...(input.apiKey ? { apiKey: input.apiKey } : {}),
          },
        }),
      ),
    onSuccess: () =>
      void queryClient.invalidateQueries({ queryKey: integrationKeys.all }),
  });
}

export function useDeleteProvider() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async ({ name, etag }: { name: string; etag: string }) =>
      unwrap(
        await api.DELETE("/admin/integrations/providers/{name}", {
          params: { path: { name }, header: ifMatch(etag) },
        }),
      ),
    onSettled: () =>
      void queryClient.invalidateQueries({ queryKey: integrationKeys.all }),
  });
}

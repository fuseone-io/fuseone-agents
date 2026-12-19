import { z } from "zod";
import type {
  ConnectorInstance,
  ConnectorInstanceInput,
} from "@/features/integrations/api";
import {
  applyConnectorScope,
  connectorInstanceName,
  type ConnectorInstanceSaveInput,
} from "@/features/integrations/connectors/connector-instance-model";
import {
  keycloakNames,
  keycloakReachIssues,
} from "@/features/integrations/connectors/keycloak-reach-model";

/**
 * One Keycloak realm whose clients in reach agents may read, disable and
 * re-enable (NT-021). The connector logs in as its own confidential client;
 * that client's secret is the sealed token, never prefilled.
 */
export const keycloakInstanceSchema = z
  .object({
    name: z.string().regex(connectorInstanceName, "connectors.instanceNameInvalid"),
    enabled: z.boolean(),
    scopeKind: z.enum(["installation", "company", "area"]),
    company: z.string(),
    area: z.string(),
    // The authority holds no credentials; nothing follows the path.
    baseUrl: z
      .string()
      .trim()
      .regex(/^https?:\/\/[^\s/?#@]+(\/[^\s?#]*)?$/, "connectors.keycloakBaseUrlInvalid"),
    realm: z.string(),
    clientId: z.string().trim().min(1, "connectors.keycloakClientIdRequired"),
    // One name a line: prefixes in reach, and exact clientIds kept out.
    clientPrefixes: z.string(),
    excludedClientIds: z.string(),
    token: z.string(),
    clearToken: z.boolean(),
  })
  .superRefine((values, ctx) => {
    const realm = realmIssue(values.realm.trim());
    if (realm) ctx.addIssue({ code: "custom", path: ["realm"], message: realm });
    for (const issue of keycloakReachIssues(values.clientPrefixes, values.excludedClientIds)) {
      ctx.addIssue({ code: "custom", ...issue });
    }
    if (values.scopeKind !== "installation" && values.company.trim() === "") {
      ctx.addIssue({ code: "custom", path: ["company"], message: "connectors.companyRequired" });
    }
    if (values.scopeKind === "area" && values.area.trim() === "") {
      ctx.addIssue({ code: "custom", path: ["area"], message: "connectors.areaRequired" });
    }
  });

export type KeycloakInstanceValues = z.infer<typeof keycloakInstanceSchema>;

// master administers every other realm; "." and ".." survive path escaping.
function realmIssue(realm: string): string | undefined {
  if (realm.toLowerCase() === "master") return "connectors.keycloakRealmMaster";
  if (realm === "" || realm === "." || realm === ".." || realm.includes("/")) {
    return "connectors.keycloakRealmInvalid";
  }
  return undefined;
}

export function keycloakInstanceDefaults(
  instance: ConnectorInstance | null,
  company: string,
  area: string,
): KeycloakInstanceValues {
  const keycloak = instance?.keycloak;
  return {
    name: instance?.name ?? "",
    enabled: instance?.enabled ?? true,
    scopeKind: instance?.scopeKind ?? "area",
    company: instance?.company ?? company,
    area: instance?.area ?? area,
    baseUrl: keycloak?.baseUrl ?? "",
    realm: keycloak?.realm ?? "",
    clientId: keycloak?.clientId ?? "",
    clientPrefixes: (keycloak?.clientPrefixes ?? []).join("\n"),
    excludedClientIds: (keycloak?.excludedClientIds ?? []).join("\n"),
    token: "",
    clearToken: false,
  };
}

/**
 * Why the save cannot go as typed, or nothing. A stored secret belongs to the
 * endpoint it was given for: moving the address, the realm or the connector's
 * client needs it again, enabled or not, as the server refuses otherwise.
 */
export function keycloakTokenIssue(
  values: KeycloakInstanceValues,
  stored: ConnectorInstance | null,
): string | undefined {
  const typed = values.token.trim() !== "";
  if (typed) return undefined;
  if (values.enabled && (stored?.hasToken !== true || values.clearToken)) {
    return "connectors.tokenRequired";
  }
  if (stored?.hasToken && !values.clearToken && endpointMoved(values, stored)) {
    return "connectors.keycloakTokenEndpoint";
  }
  return undefined;
}

function endpointMoved(values: KeycloakInstanceValues, stored: ConnectorInstance) {
  const was = stored.keycloak;
  const root = (url: string) => url.trim().replace(/\/+$/, "");
  return (
    root(values.baseUrl) !== root(was?.baseUrl ?? "") ||
    values.realm.trim() !== (was?.realm ?? "") ||
    values.clientId.trim() !== (was?.clientId ?? "")
  );
}

export function keycloakInstancePayload(values: KeycloakInstanceValues): ConnectorInstanceSaveInput {
  const body: ConnectorInstanceInput = {
    connector: "keycloak",
    enabled: values.enabled,
    scopeKind: values.scopeKind,
    keycloak: {
      baseUrl: values.baseUrl.trim(),
      realm: values.realm.trim(),
      clientId: values.clientId.trim(),
      clientPrefixes: keycloakNames(values.clientPrefixes),
      excludedClientIds: keycloakNames(values.excludedClientIds),
    },
  };
  applyConnectorScope(body, values);
  if (values.token.trim()) body.token = values.token;
  if (values.clearToken && !body.token) body.clearToken = true;
  return { name: values.name.trim(), body };
}

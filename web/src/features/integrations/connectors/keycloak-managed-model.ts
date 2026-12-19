import { z } from "zod";

/**
 * The clients one Keycloak instance may touch, each pinned by the internal id
 * a rename does not change. These checks mirror the server's so a mistake is
 * named beside the row; the server checks again, and again at call time.
 */
export const maxKeycloakManagedClients = 100;

/** The clients Keycloak creates in every realm: how people reach it at all. */
const refusedClients = [
  "account",
  "account-console",
  "admin-cli",
  "broker",
  "realm-management",
  "security-admin-console",
];

const keycloakUUID =
  /^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$/;

export const keycloakManagedField = z.array(
  z.object({ clientId: z.string(), id: z.string() }),
);

export type KeycloakManagedValue = z.infer<typeof keycloakManagedField>[number];

type Issue = { path: (string | number)[]; message: string };

/** What is wrong with the list, each named at the row and field it sits on. */
export function keycloakManagedIssues(
  managed: KeycloakManagedValue[],
  connectorClient: string,
): Issue[] {
  if (managed.length > maxKeycloakManagedClients) {
    return [{ path: ["managed"], message: "connectors.keycloakManagedTooMany" }];
  }
  const issues: Issue[] = [];
  const ids = new Set<string>();
  const clientIds = new Set<string>();
  managed.forEach((entry, index) => {
    const clientId = entry.clientId.trim();
    const id = entry.id.trim().toLowerCase();
    const at = (field: string, message: string) =>
      issues.push({ path: ["managed", index, field], message });
    if (clientId === "") at("clientId", "connectors.keycloakManagedClientIdRequired");
    else if (refusedClients.includes(clientId) || clientId === connectorClient.trim()) {
      at("clientId", "connectors.keycloakManagedRefused");
    } else if (clientIds.has(clientId)) at("clientId", "connectors.keycloakManagedDuplicate");
    if (!keycloakUUID.test(id)) at("id", "connectors.keycloakManagedIdInvalid");
    else if (ids.has(id)) at("id", "connectors.keycloakManagedDuplicate");
    clientIds.add(clientId);
    ids.add(id);
  });
  return issues;
}

/**
 * The clientIds of the entries a save would add: the ones whose internal id
 * the stored list does not hold. Every active standing approval on a write
 * reaches them from the save on.
 */
export function clientsNotIn(
  managed: KeycloakManagedValue[],
  stored: { id: string }[],
): string[] {
  const held = new Set(stored.map((entry) => entry.id.toLowerCase()));
  return managed
    .filter((entry) => !held.has(entry.id.trim().toLowerCase()))
    .map((entry) => entry.clientId.trim())
    .filter(Boolean);
}

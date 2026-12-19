import type { ConnectorInstance } from "@/features/integrations/api";

/**
 * The reach of one Keycloak instance (NT-021, amendment 1): clientId prefixes
 * in reach, minus exact clientIds excluded. Both are names, one a line. These
 * checks mirror the server's so a mistake is named beside the field; the
 * server checks again, and again at call time.
 */
export const maxKeycloakPrefixes = 10;
export const maxKeycloakExclusions = 100;
const maxKeycloakNameBytes = 255;

const encoder = new TextEncoder();

// Go's unicode.IsControl, which the server applies: C0, DEL and C1.
function hasControlCharacter(name: string): boolean {
  return [...name].some((char) => {
    const code = char.codePointAt(0) ?? 0;
    return code <= 0x1f || (code >= 0x7f && code <= 0x9f);
  });
}

/** One name a line, trimmed; blank lines are no name. */
export function keycloakNames(text: string): string[] {
  return text
    .split("\n")
    .map((line) => line.trim())
    .filter(Boolean);
}

type Issue = { path: string[]; message: string };

/** What is wrong with the reach, each named at the field it sits in. */
export function keycloakReachIssues(prefixes: string, excluded: string): Issue[] {
  return [
    ...listIssues("clientPrefixes", keycloakNames(prefixes), maxKeycloakPrefixes,
      "connectors.keycloakPrefixesTooMany"),
    ...listIssues("excludedClientIds", keycloakNames(excluded), maxKeycloakExclusions,
      "connectors.keycloakExclusionsTooMany"),
  ];
}

function listIssues(field: string, names: string[], limit: number, tooMany: string): Issue[] {
  if (names.length > limit) return [{ path: [field], message: tooMany }];
  const invalid = names.some(
    (name) => hasControlCharacter(name) || encoder.encode(name).length > maxKeycloakNameBytes,
  );
  if (invalid) return [{ path: [field], message: "connectors.keycloakNameInvalid" }];
  // Byte for byte: Keycloak's clientId is case-sensitive.
  if (new Set(names).size !== names.length) {
    return [{ path: [field], message: "connectors.keycloakNameDuplicate" }];
  }
  return [];
}

/**
 * What a save brings into reach against what is stored: the prefixes added
 * and the exclusions removed. Every active standing approval on a write
 * reaches the clients under them from the save on.
 */
export function keycloakWidened(
  values: { clientPrefixes: string; excludedClientIds: string },
  stored: ConnectorInstance | null,
): { prefixes: string[]; unexcluded: string[] } {
  const was = stored?.keycloak;
  const heldPrefixes = new Set(was?.clientPrefixes ?? []);
  const nowExcluded = new Set(keycloakNames(values.excludedClientIds));
  return {
    prefixes: keycloakNames(values.clientPrefixes).filter((prefix) => !heldPrefixes.has(prefix)),
    unexcluded: (was?.excludedClientIds ?? []).filter((name) => !nowExcluded.has(name)),
  };
}

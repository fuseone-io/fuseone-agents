import { describe, expect, it } from "vitest";
import type { ConnectorInstance } from "@/features/integrations/api";
import {
  keycloakInstanceDefaults,
  keycloakInstancePayload,
  keycloakInstanceSchema,
  keycloakTokenIssue,
  type KeycloakInstanceValues,
} from "@/features/integrations/connectors/keycloak-instance-model";
import { keycloakWidened } from "@/features/integrations/connectors/keycloak-reach-model";

const stored: ConnectorInstance = {
  name: "sso",
  connector: "keycloak",
  enabled: true,
  scopeKind: "area",
  company: "acme",
  area: "cx",
  hasToken: true,
  editable: true,
  keycloak: {
    baseUrl: "https://sso.example/auth",
    realm: "customers",
    clientId: "fuseone-agent",
    clientPrefixes: ["portal", "billing-"],
    excludedClientIds: ["billing-core"],
  },
};

function values(patch: Partial<KeycloakInstanceValues> = {}): KeycloakInstanceValues {
  return { ...keycloakInstanceDefaults(stored, "acme", "cx"), ...patch };
}

function issues(patch: Partial<KeycloakInstanceValues>) {
  const result = keycloakInstanceSchema.safeParse(values(patch));
  return result.success ? [] : result.error.issues.map((issue) => issue.message);
}

describe("the keycloak instance model", () => {
  it("round-trips the configuration and never prefills the secret", () => {
    const defaults = values();
    expect(defaults.token).toBe("");
    expect(keycloakInstancePayload(defaults)).toEqual({
      name: "sso",
      body: {
        connector: "keycloak",
        enabled: true,
        scopeKind: "area",
        company: "acme",
        area: "cx",
        keycloak: {
          baseUrl: "https://sso.example/auth",
          realm: "customers",
          clientId: "fuseone-agent",
          clientPrefixes: ["portal", "billing-"],
          excludedClientIds: ["billing-core"],
        },
      },
    });
  });

  it("accepts the base url with and without the legacy context path", () => {
    expect(issues({ baseUrl: "https://sso.example" })).toEqual([]);
    expect(issues({ baseUrl: "http://keycloak.sso.svc:8080/auth" })).toEqual([]);
  });

  it.each([
    ["no scheme", "sso.example/auth"],
    ["a query", "https://sso.example/auth?realm=x"],
    ["a fragment", "https://sso.example/auth#x"],
    ["credentials", "https://admin:pw@sso.example/auth"],
  ])("refuses a base url with %s", (_, baseUrl) => {
    expect(issues({ baseUrl })).toEqual(["connectors.keycloakBaseUrlInvalid"]);
  });

  it.each(["master", "Master", "MASTER"])("refuses the %s realm", (realm) => {
    expect(issues({ realm })).toEqual(["connectors.keycloakRealmMaster"]);
  });

  it.each(["", "a/b", ".", ".."])("refuses the realm %j", (realm) => {
    expect(issues({ realm })).toEqual(["connectors.keycloakRealmInvalid"]);
  });

  it("reads one name a line, trimmed, blank lines dropped", () => {
    const body = keycloakInstancePayload(values({ clientPrefixes: " teste- \n\n portal\r\n", excludedClientIds: "\n" }));
    expect(body.body.keycloak?.clientPrefixes).toEqual(["teste-", "portal"]);
    expect(body.body.keycloak?.excludedClientIds).toEqual([]);
  });

  it("shows a stored reach one name a line", () => {
    expect(values().clientPrefixes).toBe("portal\nbilling-");
    expect(values().excludedClientIds).toBe("billing-core");
  });

  it("accepts a reach that also starts built-in names: those are refused per call", () => {
    expect(issues({ clientPrefixes: "a\nx_y%", excludedClientIds: "" })).toEqual([]);
  });

  it("tells apart two names that differ only in case, as Keycloak does", () => {
    expect(issues({ clientPrefixes: "Portal\nportal" })).toEqual([]);
  });

  it.each([
    ["listed twice", "portal\nportal", "connectors.keycloakNameDuplicate"],
    ["with a control character", "por\ttal", "connectors.keycloakNameInvalid"],
    ["with a C1 control character", "por\u0085tal", "connectors.keycloakNameInvalid"],
    ["past 255 bytes", "é".repeat(128), "connectors.keycloakNameInvalid"],
    ["past ten prefixes", Array.from({ length: 11 }, (_, i) => `app-${i}`).join("\n"), "connectors.keycloakPrefixesTooMany"],
  ])("refuses prefixes %s", (_, clientPrefixes, message) => {
    expect(issues({ clientPrefixes })).toEqual([message]);
  });

  it.each([
    ["listed twice", "core\ncore", "connectors.keycloakNameDuplicate"],
    ["past a hundred", Array.from({ length: 101 }, (_, i) => `core-${i}`).join("\n"), "connectors.keycloakExclusionsTooMany"],
  ])("refuses exclusions %s", (_, excludedClientIds, message) => {
    expect(issues({ excludedClientIds })).toEqual([message]);
  });
});

describe("the keycloak secret", () => {
  it("is required to enable a new instance", () => {
    expect(keycloakTokenIssue(keycloakInstanceDefaults(null, "acme", "cx"), null)).toBe(
      "connectors.tokenRequired",
    );
  });

  it.each([
    ["base url", { baseUrl: "https://sso-new.example/auth" }],
    ["realm", { realm: "partners" }],
    ["connector client", { clientId: "other-agent" }],
  ])("is required again when the %s changes, even disabled", (_, patch) => {
    expect(keycloakTokenIssue(values({ ...patch, enabled: false }), stored)).toBe(
      "connectors.keycloakTokenEndpoint",
    );
    expect(keycloakTokenIssue(values({ ...patch, token: "s3cret" }), stored)).toBeUndefined();
  });

  it("stays stored when only the reach changes, or the address loses a trailing slash", () => {
    expect(keycloakTokenIssue(values({ clientPrefixes: "", excludedClientIds: "" }), stored)).toBeUndefined();
    expect(keycloakTokenIssue(values({ baseUrl: "https://sso.example/auth/" }), stored)).toBeUndefined();
  });
});

describe("what a save brings into reach", () => {
  it("names the prefixes added and the exclusions removed, byte for byte", () => {
    const widened = keycloakWidened(
      values({ clientPrefixes: "portal\nPortal\nteste-", excludedClientIds: "" }),
      stored,
    );
    expect(widened).toEqual({ prefixes: ["Portal", "teste-"], unexcluded: ["billing-core"] });
  });

  it("names a prefix typed in another case than the stored one", () => {
    const capital: ConnectorInstance = { ...stored, keycloak: { ...stored.keycloak!, clientPrefixes: ["Portal"] } };
    expect(keycloakWidened(values({ clientPrefixes: "portal" }), capital).prefixes).toEqual(["portal"]);
  });

  it("names nothing when the reach only narrows", () => {
    expect(keycloakWidened(values({ clientPrefixes: "portal", excludedClientIds: "billing-core\nx" }), stored)).toEqual({
      prefixes: [],
      unexcluded: [],
    });
  });

  it("names every prefix of a new instance", () => {
    const fresh = { ...keycloakInstanceDefaults(null, "acme", "cx"), clientPrefixes: "teste-" };
    expect(keycloakWidened(fresh, null)).toEqual({ prefixes: ["teste-"], unexcluded: [] });
  });
});

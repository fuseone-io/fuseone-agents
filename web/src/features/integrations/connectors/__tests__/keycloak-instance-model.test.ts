import { describe, expect, it } from "vitest";
import type { ConnectorInstance } from "@/features/integrations/api";
import {
  keycloakAddedClients,
  keycloakInstanceDefaults,
  keycloakInstancePayload,
  keycloakInstanceSchema,
  keycloakTokenIssue,
  type KeycloakInstanceValues,
} from "@/features/integrations/connectors/keycloak-instance-model";

const portalID = "6f1c2a8e-3b4d-4e5f-8a9b-0c1d2e3f4a5b";
const billingID = "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d";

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
    managedClients: [{ id: portalID, clientId: "portal" }],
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
          managedClients: [{ id: portalID, clientId: "portal" }],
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

  it("refuses a managed entry whose internal id is not a UUID", () => {
    expect(issues({ managed: [{ clientId: "portal", id: "portal" }] })).toEqual([
      "connectors.keycloakManagedIdInvalid",
    ]);
  });

  it.each(["account", "account-console", "admin-cli", "broker", "realm-management", "security-admin-console", "fuseone-agent"])(
    "refuses to manage %s",
    (clientId) => {
      expect(issues({ managed: [{ clientId, id: billingID }] })).toEqual([
        "connectors.keycloakManagedRefused",
      ]);
    },
  );

  it("refuses a client listed twice, by clientId or by internal id in any case", () => {
    const twiceByName = [{ clientId: "portal", id: portalID }, { clientId: "portal", id: billingID }];
    const twiceByID = [{ clientId: "portal", id: portalID }, { clientId: "billing", id: portalID.toUpperCase() }];
    expect(issues({ managed: twiceByName })).toEqual(["connectors.keycloakManagedDuplicate"]);
    expect(issues({ managed: twiceByID })).toEqual(["connectors.keycloakManagedDuplicate"]);
  });

  it("refuses more than a hundred managed clients", () => {
    const managed = Array.from({ length: 101 }, (_, i) => ({
      clientId: `app-${i}`,
      id: `00000000-0000-4000-8000-${String(i).padStart(12, "0")}`,
    }));
    expect(issues({ managed })).toEqual(["connectors.keycloakManagedTooMany"]);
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

  it("stays stored when only the list changes, or the address loses a trailing slash", () => {
    expect(keycloakTokenIssue(values({ managed: [] }), stored)).toBeUndefined();
    expect(keycloakTokenIssue(values({ baseUrl: "https://sso.example/auth/" }), stored)).toBeUndefined();
  });
});

describe("the clients a save adds", () => {
  it("names the entries the stored list does not hold, by internal id", () => {
    const managed = [
      { clientId: "portal", id: portalID.toUpperCase() },
      { clientId: "billing", id: billingID },
    ];
    expect(keycloakAddedClients(managed, stored)).toEqual(["billing"]);
    expect(keycloakAddedClients(managed, null)).toEqual(["portal", "billing"]);
  });

  it("matches a stored id kept in capitals to the same id typed in lower case", () => {
    const capitals: ConnectorInstance = {
      ...stored,
      keycloak: { ...stored.keycloak!, managedClients: [{ id: portalID.toUpperCase(), clientId: "portal" }] },
    };
    expect(keycloakAddedClients([{ clientId: "portal", id: portalID }], capitals)).toEqual([]);
  });
});

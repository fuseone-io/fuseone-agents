import { describe, expect, it } from "vitest";
import type { ConnectorInstanceDetail } from "@/features/integrations/api";
import { sharedAreasBody } from "@/features/integrations/connectors/shared-areas-model";

const keycloak: ConnectorInstanceDetail = {
  name: "sso", connector: "keycloak", enabled: true, scopeKind: "area", company: "acme", area: "cx",
  hasToken: true, updatedBy: "usr_ana", updatedAt: "2026-12-18T00:00:00Z",
  keycloak: {
    baseUrl: "https://sso.example/auth", realm: "customers", clientId: "fuseone-agent",
    managedClients: [{ id: "6f1c2a8e-3b4d-4e5f-8a9b-0c1d2e3f4a5b", clientId: "portal" }],
  },
  sharedWith: ["fin"],
};

describe("sharedAreasBody", () => {
  // A connector's configuration is sent back whole, whichever connector it
  // is: one left out arrives empty and the server refuses the save.
  it("sends a keycloak instance's configuration back as it was read", () => {
    const body = sharedAreasBody(keycloak, ["fin", "ops"], false);
    expect(body.keycloak).toEqual(keycloak.keycloak);
    expect(body).toMatchObject({ connector: "keycloak", scopeKind: "area", company: "acme", area: "cx" });
    expect(body.sharedWith).toEqual(["fin", "ops"]);
  });

  it("sends nothing that only describes the stored row, and never a token", () => {
    const body = sharedAreasBody(keycloak, [], true);
    for (const key of ["name", "hasToken", "updatedBy", "updatedAt", "token"]) {
      expect(body).not.toHaveProperty(key);
    }
    expect(body.strand).toBe(true);
  });
});

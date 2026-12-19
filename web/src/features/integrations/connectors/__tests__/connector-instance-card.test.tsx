import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { setLocale } from "@/i18n";
import { ConnectorInstanceCard } from "@/features/integrations/connectors/connector-instance-card";
import type { ConnectorInstance } from "@/features/integrations/api";

const evidence: ConnectorInstance = {
  name: "gateway",
  connector: "evidence",
  enabled: true,
  scopeKind: "area",
  company: "acme",
  area: "cyber",
  hasToken: true,
  editable: true,
  evidence: { baseUrl: "https://source.example.com", queries: 2 },
};

describe("ConnectorInstanceCard", () => {
  it("summarises an evidence source with its address and query count", () => {
    render(<ConnectorInstanceCard instance={evidence} />);

    expect(screen.getByText("https://source.example.com")).toBeInTheDocument();
    expect(screen.getByText("2")).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("counts a Cloudflare instance's extra lists beside its block list", () => {
    setLocale("pt-BR");
    render(
      <ConnectorInstanceCard
        instance={{
          ...evidence,
          name: "edge",
          connector: "cloudflare",
          evidence: undefined,
          cloudflare: {
            accountId: "acct1234",
            listId: "block5678",
            protectedRanges: ["198.51.100.0/24", "203.0.113.0/24", "192.0.2.0/24"],
            lists: [
              { name: "partners", listId: "allow9999", role: "allow" },
              { name: "exceptions", listId: "ref1111", role: "reference" },
            ],
          },
        }}
      />,
    );

    expect(screen.getByText("Listas extras")).toBeInTheDocument();
    expect(screen.getByText("2")).toBeInTheDocument();
  });

  it("summarises a Keycloak instance by its realm and how many clients it manages", () => {
    setLocale("pt-BR");
    render(
      <ConnectorInstanceCard
        instance={{
          ...evidence,
          name: "sso",
          connector: "keycloak",
          evidence: undefined,
          keycloak: {
            baseUrl: "https://sso.example/auth",
            realm: "customers",
            clientId: "fuseone-agent",
            managedClients: [
              { id: "6f1c2a8e-3b4d-4e5f-8a9b-0c1d2e3f4a5b", clientId: "portal" },
              { id: "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d", clientId: "billing" },
            ],
          },
        }}
      />,
    );

    expect(screen.getByText("customers")).toBeInTheDocument();
    expect(screen.getByText("Clients gerenciados")).toBeInTheDocument();
    expect(screen.getByText("2")).toBeInTheDocument();
  });
});

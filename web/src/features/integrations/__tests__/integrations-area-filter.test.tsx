import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { IntegrationsPage } from "@/features/integrations/integrations-page";
import { useActiveScope } from "@/features/scope/active-scope";

// Every list under Integrations follows the scope the console is reading,
// as every other screen does: a sibling area's connections are not shown.
const server = (name: string, scope: object) => ({ name, transport: "http", url: `https://${name}.example`, ...scope });
const channel = (name: string, scope: object) => ({ name, kind: "slack", conversations: [], ...scope });
const answers: Record<string, unknown> = {
  "/admin/integrations": {
    mcpServers: [
      server("sales-crm", { scopeKind: "area", company: "acme", area: "sales" }),
      server("ops-pager", { scopeKind: "area", company: "acme", area: "ops" }),
      server("shared-docs", { scopeKind: "installation" }),
    ],
    providers: [
      { name: "sales-llm", kind: "anthropic", scopeKind: "area", company: "acme", area: "sales" },
      { name: "ops-llm", kind: "anthropic", scopeKind: "area", company: "acme", area: "ops" },
    ],
    presets: [],
  },
  "/admin/integrations/connectors/instances": {
    items: [
      { name: "sales-db", connector: "vault", enabled: true, scopeKind: "area", company: "acme", area: "sales", hasToken: true },
      { name: "ops-db", connector: "vault", enabled: true, scopeKind: "area", company: "acme", area: "ops", hasToken: true },
    ],
  },
  "/admin/integrations/connectors/catalog": {
    items: [{
      id: "vault", name: "Vault", category: "secrets", summary: "", maturity: "runtime",
      guarantees: [], caveats: [], operations: [],
    }],
  },
  "/admin/channels": {
    items: [
      channel("sales-slack", { scopeKind: "area", company: "acme", area: "sales" }),
      channel("ops-slack", { scopeKind: "area", company: "acme", area: "ops" }),
    ],
  },
};

function show(section: "connected" | "channels" | "providers" | "connectors") {
  vi.stubGlobal("fetch", async (input: Request | string) => {
    const path = new URL(typeof input === "string" ? input : input.url, "http://localhost").pathname.replace(/^\/api\/v1/, "");
    if (path === "/me") return new Response(null, { status: 404 });
    return Response.json(answers[path] ?? { items: [] });
  });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter><IntegrationsPage section={section} /></MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("integrations under an area", () => {
  beforeEach(() => useActiveScope.setState({ company: "acme", area: "sales" }));
  afterEach(() => {
    vi.unstubAllGlobals();
    useActiveScope.setState({ company: "", area: "" });
  });

  it("lists the area's servers and the inherited ones, not a sibling area's", async () => {
    show("connected");
    expect(await screen.findByText("sales-crm")).toBeInTheDocument();
    expect(screen.getByText("shared-docs")).toBeInTheDocument();
    expect(screen.queryByText("ops-pager")).not.toBeInTheDocument();
  });

  it("lists the area's channels, not a sibling area's", async () => {
    show("channels");
    expect(await screen.findByText("sales-slack")).toBeInTheDocument();
    expect(screen.queryByText("ops-slack")).not.toBeInTheDocument();
  });

  it.each([
    ["providers", "sales-llm", "ops-llm"],
    ["connectors", "sales-db", "ops-db"],
  ] as const)("lists the area's %s, not a sibling area's", async (section, own, sibling) => {
    show(section);
    expect(await screen.findByText(own)).toBeInTheDocument();
    expect(screen.queryByText(sibling)).not.toBeInTheDocument();
  });
});

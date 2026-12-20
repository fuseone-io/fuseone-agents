import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, it, vi, expect } from "vitest";
import { IntegrationsPage } from "@/features/integrations/integrations-page";
import { useActiveScope } from "@/features/scope/active-scope";
import { pathOf, scopeListsRoute } from "@/test/scope-lists-routes";

beforeEach(() => {
  Element.prototype.hasPointerCapture ??= () => false;
  Element.prototype.scrollIntoView ??= () => {};
  useActiveScope.setState({ company: "acme", area: "finance" });
});
afterEach(() => {
  vi.unstubAllGlobals();
  act(() => useActiveScope.setState({ company: "", area: "" }));
});

function show(extra: object, onlyFinance = false) {
  const finance = { company: "acme", area: "finance" };
  const local = { ...finance, name: "local-db", connector: "sql", scopeKind: "area", enabled: true, hasToken: false, editable: true };
  vi.stubGlobal("fetch", async (input: Request | string) => {
    const path = pathOf(input);
    if (path === "/me") return onlyFinance
      ? Response.json({ id: "usr_fin", kind: "user", display: "Fin", grants: [], can: ["provider:write"], configure: [finance], platform: [] })
      : new Response(null, { status: 404 });
    if (path === "/admin/integrations/connectors/instances") return Response.json({ items: [local, extra] });
    return scopeListsRoute("GET", path) ?? Response.json({ items: [] });
  });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter><IntegrationsPage section="connectors" /></MemoryRouter>
    </QueryClientProvider>,
  );
}

it("uses the Vault of the area selected for a new SQL connector", async () => {
  show({
    name: "ops-vault", connector: "vault", enabled: true, scopeKind: "area",
    company: "acme", area: "ops", hasToken: true, editable: true,
    vault: { address: "https://vault.example.com", mount: "kv", allowedPathPrefixes: ["apps/"] },
  });
  const user = userEvent.setup();
  await screen.findByText("local-db");
  expect(screen.queryByText("ops-vault")).toBeNull();
  await user.click(screen.getByRole("button", { name: "Nova instância" }));
  await user.click(await screen.findByRole("menuitem", { name: "Configurar SQL" }));
  await user.click(await screen.findByRole("combobox", { name: "Área" }));
  await user.click(await screen.findByRole("option", { name: "Operações" }));
  expect(screen.getByRole("combobox", { name: "Área" })).toHaveTextContent("Operações");
  expect(screen.queryByText("Nenhum Vault compatível")).toBeNull();
  await user.click(screen.getByRole("combobox", { name: "Instância Vault" }));
  expect(screen.getByRole("option", { name: /ops-vault/ })).toBeEnabled();
});

it("keeps an instance explicitly shared with the curator's only area visible read-only", async () => {
  // The listing names the shared areas the reader configures (NT-020).
  show({
    name: "ops-logs", connector: "elasticsearch", enabled: true, scopeKind: "area",
    company: "acme", area: "ops", hasToken: true, editable: false, sharedWith: ["finance"],
  }, true);
  await screen.findByText("local-db");
  expect(screen.queryByText("ops-logs")).toBeInTheDocument();
  expect(screen.getByText("Compartilhado com sua área")).toBeInTheDocument();
});

it("keeps the company's channel without listing a sibling area's rooms", async () => {
  const room = (id: string, area: string) => ({
    id, enabled: true, scope: { company: "acme", area }, mode: "mentions",
  });
  vi.stubGlobal("fetch", async (input: Request | string) => {
    const path = pathOf(input);
    if (path === "/me") return new Response(null, { status: 404 });
    if (path === "/admin/channels") return Response.json({
      items: [{
        name: "acme-slack", kind: "slack", scopeKind: "company", company: "acme",
        enabled: true, editable: true, hasCredential: true, deliveryMode: "http",
        conversations: [room("C_FINANCE", "finance"), room("C_OPS", "ops")],
      }],
    });
    return Response.json({ items: [] });
  });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter><IntegrationsPage section="channels" /></MemoryRouter>
    </QueryClientProvider>,
  );
  await screen.findByText("acme-slack");
  expect(screen.getByText("C_FINANCE")).toBeInTheDocument();
  expect(screen.queryByText("C_OPS")).toBeNull();
});

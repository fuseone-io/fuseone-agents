import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { integrationKeys, type ConnectorInstance } from "@/features/integrations/api";
import { ConnectorInstanceCard } from "@/features/integrations/connectors/connector-instance-card";
import { ConnectorInstancesPanel } from "@/features/integrations/connectors/connector-instances-panel";
import { pathOf, scopeListsRoute } from "@/test/scope-lists-routes";

// Moving a connector instance to another scope (NT-020, part 2): the
// platform's act, against the revision read when the dialog opened.

type Sent = { ifMatch: string | null; body: Record<string, unknown> };

const edge = {
  name: "edge", connector: "cloudflare", enabled: true, scopeKind: "area", company: "acme", area: "cx",
  hasToken: true, editable: true,
  cloudflare: { accountId: "acct", listId: "list", protectedRanges: ["203.0.113.0/24"] },
} as ConnectorInstance;

beforeEach(() => {
  Element.prototype.hasPointerCapture ??= () => false;
  Element.prototype.scrollIntoView ??= () => {};
});
afterEach(() => vi.unstubAllGlobals());

const problem = (status: number, body: object) =>
  new Response(JSON.stringify({ status, title: "refused", ...body }), {
    status, headers: { "Content-Type": "application/problem+json" },
  });

let reads = 0;
let current = '"v1-read"';

function mount(answers: Response[] = [], client = new QueryClient({ defaultOptions: { queries: { retry: false } } })) {
  const sent: Sent[] = [];
  reads = 0;
  current = '"v1-read"';
  vi.stubGlobal("fetch", async (request: Request) => {
    const path = pathOf(request);
    const listed = scopeListsRoute(request.method, path);
    if (listed) return listed;
    if (request.method === "GET" && path === "/admin/integrations/connectors/instances/edge") {
      reads++;
      // A read takes time, as on a network: an answer in the same tick hides
      // what the screen shows while it is in flight.
      await new Promise((resolve) => setTimeout(resolve, 20));
      return new Response(JSON.stringify(edge), {
        status: 200, headers: { "Content-Type": "application/json", ETag: current },
      });
    }
    sent.push({ ifMatch: request.headers.get("If-Match"), body: await request.json() });
    return answers.shift() ?? new Response(null, { status: 204, headers: { ETag: '"v1-moved"' } });
  });
  render(
    <QueryClientProvider client={client}>
      <ConnectorInstanceCard instance={edge} movable />
    </QueryClientProvider>,
  );
  return sent;
}

// Lets the reads a refusal started land, and the screen render what they bring.
async function settled() {
  await new Promise((resolve) => setTimeout(resolve, 50));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeInTheDocument());
}

async function choose(company: string, area?: string) {
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "Mover para…" }));
  await waitFor(() => expect(screen.getByRole("combobox", { name: "Empresa" })).toBeEnabled());
  await user.click(screen.getByRole("combobox", { name: "Empresa" }));
  await user.click(screen.getByRole("option", { name: company }));
  if (area) {
    await user.click(screen.getByRole("combobox", { name: "Área" }));
    await user.click(screen.getByRole("option", { name: area }));
  }
  return user;
}

describe("moving a connector instance", () => {
  it("moves it to the chosen area, against the revision read", async () => {
    const sent = mount();
    const user = await choose("Acme", "Financeiro");
    await user.click(screen.getByRole("button", { name: "Mover" }));

    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toEqual({ ifMatch: '"v1-read"', body: { scopeKind: "area", company: "acme", area: "finance" } });
  });

  // A revision cached from an earlier opening must not pair with the form
  // while the read the move answers is in flight.
  it("moves against the revision read when it opened, not one cached before", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    client.setQueryData(integrationKeys.connectorInstance(edge), { body: edge, etag: '"v1-cached"' });
    const sent = mount([], client);
    current = '"v1-fresh"';
    const user = await choose("Acme", "Financeiro");
    await user.click(screen.getByRole("button", { name: "Mover" }));

    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]?.ifMatch).toBe('"v1-fresh"');
  });

  it("moves it to the whole company", async () => {
    const sent = mount();
    const user = await choose("Acme");
    await user.click(screen.getByRole("button", { name: "Mover" }));

    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]?.body).toEqual({ scopeKind: "company", company: "acme" });
  });

  it("moves it to the installation", async () => {
    const sent = mount();
    const user = await choose("Toda a instalação");
    await user.click(screen.getByRole("button", { name: "Mover" }));

    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]?.body).toEqual({ scopeKind: "installation" });
  });

  it("lists the agents it would strand, and moves only once told to strand them", async () => {
    const sent = mount([problem(409, {
      type: "fuseone:move-strands-agents", agents: [{ agentId: "triage", company: "acme", area: "cx" }],
    })]);
    const user = await choose("Acme", "Financeiro");
    const before = reads;
    await user.click(screen.getByRole("button", { name: "Mover" }));

    // A refusal reads the instance again; what it said must outlive that read.
    await waitFor(() => expect(reads).toBeGreaterThan(before));
    await settled();
    expect(screen.getByText("triage")).toBeInTheDocument();
    await user.click(screen.getByRole("checkbox", { name: /Mover mesmo assim/ }));
    await user.click(screen.getByRole("button", { name: "Mover" }));
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]?.body).toEqual({ scopeKind: "area", company: "acme", area: "finance", strand: true });
  });

  // Agreeing to strand one target's agents says nothing about another's.
  it("forgets the agreement to strand when the target changes", async () => {
    const sent = mount([problem(409, {
      type: "fuseone:move-strands-agents", agents: [{ agentId: "triage", company: "acme", area: "cx" }],
    })]);
    const user = await choose("Acme", "Financeiro");
    await user.click(screen.getByRole("button", { name: "Mover" }));
    await user.click(await screen.findByRole("checkbox", { name: /Mover mesmo assim/ }));
    await user.click(screen.getByRole("combobox", { name: "Área" }));
    await user.click(screen.getByRole("option", { name: "Toda a empresa" }));
    await user.click(screen.getByRole("button", { name: "Mover" }));

    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]?.body).toEqual({ scopeKind: "company", company: "acme" });
  });

  it("says how many unsettled attempts hold it, and offers no way past them", async () => {
    mount([problem(409, { type: "fuseone:unsettled-attempts", attempts: 2 })]);
    const user = await choose("Acme", "Financeiro");
    const before = reads;
    await user.click(screen.getByRole("button", { name: "Mover" }));

    await waitFor(() => expect(reads).toBeGreaterThan(before));
    await settled();
    expect(screen.getByText(/2 tentativas que a instância deixaria de alcançar/)).toBeVisible();
    expect(screen.queryByRole("checkbox", { name: /Mover mesmo assim/ })).toBeNull();
  });

  it("is offered only to the platform's administration", () => {
    vi.stubGlobal("fetch", async () => new Response(null, { status: 404 }));
    const view = { instances: [edge], isLoading: false, error: null, canConfigure: true };
    const actions = { retry: vi.fn(), create: vi.fn(), edit: vi.fn(), remove: vi.fn() };
    const { rerender } = render(
      <QueryClientProvider client={new QueryClient()}>
        <ConnectorInstancesPanel view={view} actions={actions} />
      </QueryClientProvider>,
    );
    expect(screen.queryByRole("button", { name: "Mover para…" })).toBeNull();
    rerender(
      <QueryClientProvider client={new QueryClient()}>
        <ConnectorInstancesPanel view={{ ...view, canMove: true }} actions={actions} />
      </QueryClientProvider>,
    );
    expect(screen.getByRole("button", { name: "Mover para…" })).toBeInTheDocument();
  });
});

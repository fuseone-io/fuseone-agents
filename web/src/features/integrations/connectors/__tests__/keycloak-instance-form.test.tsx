import { onlineManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render as renderBare, screen, waitFor } from "@testing-library/react";
import type { ReactElement } from "react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ConnectorInstance, ConnectorInstanceDetail } from "@/features/integrations/api";
import { ConnectorEditor } from "@/features/integrations/connectors/connector-editor";
import {
  listedShape,
  type ConnectorInstanceSaveInput,
} from "@/features/integrations/connectors/connector-instance-model";
import { useActiveScope } from "@/features/scope/active-scope";
import { setLocale } from "@/i18n";

const portalID = "6f1c2a8e-3b4d-4e5f-8a9b-0c1d2e3f4a5b";
const billingID = "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d";

const sso: ConnectorInstanceDetail = {
  name: "sso",
  connector: "keycloak",
  enabled: true,
  scopeKind: "area",
  company: "acme",
  area: "platform",
  hasToken: true,
  keycloak: {
    baseUrl: "https://sso.example/auth",
    realm: "customers",
    clientId: "fuseone-agent",
    managedClients: [{ id: portalID, clientId: "portal" }],
  },
  keycloakMandates: { disableClient: 2, enableClient: 0 },
};

const listed: ConnectorInstance = listedShape(sso);

// The console's own defaults (main.tsx): a read stays fresh for five seconds.
const consoleClient = () =>
  new QueryClient({ defaultOptions: { queries: { staleTime: 5_000, retry: false } } });

const render = (ui: ReactElement) =>
  renderBare(
    <QueryClientProvider client={consoleClient()}>
      {ui}
    </QueryClientProvider>,
  );

function editor(instance: ConnectorInstance | null) {
  const save = vi.fn<(input: ConnectorInstanceSaveInput) => Promise<void>>(async () => undefined);
  render(
    <ConnectorEditor connector="keycloak" instance={instance} instances={[]} onClose={vi.fn()} onSave={save} />,
  );
  return save;
}

function storedDetail() {
  vi.stubGlobal("fetch", async () =>
    new Response(JSON.stringify(sso), {
      status: 200,
      headers: { "Content-Type": "application/json", ETag: '"v1-read"' },
    }),
  );
}

// A name used before, in this scope: the mandates on its tools outlive it.
function inheritedMandates(answer: Response | (() => Response | Promise<Response>)) {
  const asked: URL[] = [];
  vi.stubGlobal("fetch", async (input: Request) => {
    const url = new URL(input.url);
    if (url.pathname.endsWith("/keycloak-mandates")) asked.push(url);
    return typeof answer === "function" ? answer() : answer.clone();
  });
  return asked;
}

const inherited = () =>
  new Response(JSON.stringify({ disableClient: 1, enableClient: 1 }), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  });

afterEach(() => {
  vi.unstubAllGlobals();
  onlineManager.setOnline(true);
});

beforeEach(() => {
  setLocale("pt-BR");
  useActiveScope.setState({ company: "acme", area: "platform" });
});

describe("the Keycloak instance editor", () => {
  it("creates an instance with its secret and one managed client", async () => {
    const user = userEvent.setup();
    const save = editor(null);
    await user.type(screen.getByLabelText("Nome da instância"), "sso");
    await user.type(screen.getByLabelText("Endereço do Keycloak"), "https://sso.example");
    await user.type(screen.getByLabelText("Realm"), "customers");
    await user.type(screen.getByLabelText("Client do conector"), "fuseone-agent");
    await user.type(screen.getByLabelText("Segredo do client"), "s3cret");
    await user.click(screen.getByRole("button", { name: "Adicionar client" }));
    await user.type(screen.getByLabelText("clientId do client 1"), "portal");
    await user.type(screen.getByLabelText("Id interno do client 1"), portalID);
    await user.click(screen.getByRole("button", { name: "Salvar" }));
    await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
    const body = save.mock.calls[0]![0].body;
    expect(body.token).toBe("s3cret");
    expect(body.keycloak).toEqual({
      baseUrl: "https://sso.example", realm: "customers", clientId: "fuseone-agent",
      managedClients: [{ id: portalID, clientId: "portal" }],
    });
  });

  it("refuses the master realm beside the field", async () => {
    const user = userEvent.setup();
    const save = editor(null);
    await user.type(screen.getByLabelText("Realm"), "master");
    expect(await screen.findByText("O realm master nunca é gerenciado.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Salvar" }));
    expect(save).not.toHaveBeenCalled();
  });

  it("shows the active standing approvals and names the clients a save adds to their reach", async () => {
    storedDetail();
    const user = userEvent.setup();
    editor(listed);
    expect(
      await screen.findByText(/Aprovações permanentes ativas, contadas ao abrir: 2 em desativar e 0 em reativar/),
    ).toBeInTheDocument();
    expect(screen.queryByText(/passam a alcançar/)).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Adicionar client" }));
    await user.type(screen.getByLabelText("clientId do client 2"), "billing");
    await user.type(screen.getByLabelText("Id interno do client 2"), billingID);
    expect(screen.getByText(/passam a alcançar também: billing/)).toBeInTheDocument();
  });

  it("asks for the secret again when the realm moves, and saves nothing", async () => {
    storedDetail();
    const user = userEvent.setup();
    const save = editor(listed);
    const realm = await screen.findByLabelText("Realm");
    await user.clear(realm);
    await user.type(realm, "partners");
    await user.click(screen.getByRole("button", { name: "Salvar" }));
    expect(
      await screen.findByText("Mudar o endereço, o realm ou o client do conector exige informar o segredo de novo."),
    ).toBeInTheDocument();
    expect(save).not.toHaveBeenCalled();
  });

  it("removes a managed client from what is saved", async () => {
    storedDetail();
    const user = userEvent.setup();
    const save = editor(listed);
    await user.click(await screen.findByRole("button", { name: "Remover o client 1" }));
    await user.click(screen.getByRole("button", { name: "Salvar" }));
    await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
    expect(save.mock.calls[0]![0].body.keycloak?.managedClients).toEqual([]);
    expect(save.mock.calls[0]![0].body.token).toBeUndefined();
  });

  it("counts, before the save, the mandates a recreated name inherits and names the clients they reach", async () => {
    const asked = inheritedMandates(inherited);
    const user = userEvent.setup();
    editor(null);
    await user.type(screen.getByLabelText("Nome da instância"), "sso");
    expect(
      await screen.findByText(/para este nome e escopo, que valem para a instância assim que ela for salva: 1 em desativar e 1 em reativar/),
    ).toBeInTheDocument();
    const last = asked.at(-1)!;
    expect(last.pathname).toBe("/api/v1/admin/integrations/connectors/keycloak-mandates");
    expect(Object.fromEntries(last.searchParams)).toEqual({ name: "sso", scopeKind: "area", company: "acme", area: "platform" });
    await user.click(screen.getByRole("button", { name: "Adicionar client" }));
    await user.type(screen.getByLabelText("clientId do client 1"), "portal");
    await user.type(screen.getByLabelText("Id interno do client 1"), portalID);
    expect(screen.getByText(/passam a alcançar também: portal/)).toBeInTheDocument();
  });

  it("says it could not count, never zero, when the count cannot be read", async () => {
    inheritedMandates(() => new Response(null, { status: 500 }));
    const user = userEvent.setup();
    editor(null);
    await user.type(screen.getByLabelText("Nome da instância"), "sso");
    expect(await screen.findByText(/Não foi possível contar as aprovações permanentes/)).toBeInTheDocument();
    expect(screen.queryByText(/em desativar/)).not.toBeInTheDocument();
  });

  it.each(["SSO x", " sso"])("asks for no count while the name %j is one the form refuses", async (typed) => {
    const asked = inheritedMandates(inherited);
    const user = userEvent.setup();
    editor(null);
    await user.type(screen.getByLabelText("Nome da instância"), typed);
    await new Promise((settle) => setTimeout(settle, 600));
    expect(asked).toEqual([]);
  });

  it("drops a count read for a name the person went on to change", async () => {
    inheritedMandates(inherited);
    const user = userEvent.setup();
    editor(null);
    const name = screen.getByLabelText("Nome da instância");
    await user.type(name, "sso");
    expect(await screen.findByText(/1 em desativar e 1 em reativar/)).toBeInTheDocument();
    await user.type(name, "-old");
    expect(screen.queryByText(/1 em desativar e 1 em reativar/)).not.toBeInTheDocument();
  });

  it("says it could not count, never the cached count, when reading the same name again fails", async () => {
    let failing = false;
    const asked = inheritedMandates(() => (failing ? new Response(null, { status: 500 }) : inherited()));
    const user = userEvent.setup();
    editor(null);
    const name = screen.getByLabelText("Nome da instância");
    await user.type(name, "sso");
    expect(await screen.findByText(/1 em desativar e 1 em reativar/)).toBeInTheDocument();
    failing = true;
    await user.type(name, "x");
    await waitFor(() => expect(asked.at(-1)?.searchParams.get("name")).toBe("ssox"));
    await user.type(name, "{Backspace}");
    await waitFor(() => expect(asked.filter((url) => url.searchParams.get("name") === "sso")).toHaveLength(2));
    expect(await screen.findByText(/Não foi possível contar/)).toBeInTheDocument();
    expect(screen.queryByText(/em desativar/)).not.toBeInTheDocument();
  });


  it("shows no cached count while the same name is read again", async () => {
    let held = false;
    const asked = inheritedMandates(() => (held ? new Promise<Response>(() => {}) : inherited()));
    const user = userEvent.setup();
    editor(null);
    const name = screen.getByLabelText("Nome da instância");
    await user.type(name, "sso");
    expect(await screen.findByText(/1 em desativar e 1 em reativar/)).toBeInTheDocument();
    await user.type(name, "x");
    await waitFor(() => expect(asked.at(-1)?.searchParams.get("name")).toBe("ssox"));
    held = true;
    await user.type(name, "{Backspace}");
    await waitFor(() => expect(asked.filter((url) => url.searchParams.get("name") === "sso")).toHaveLength(2));
    await new Promise((settle) => setTimeout(settle, 50));
    expect(screen.queryByText(/em desativar/)).not.toBeInTheDocument();
  });

  it("shows no cached count when the form reopens offline, until a fresh read answers", async () => {
    inheritedMandates(inherited);
    const client = consoleClient();
    const open = () =>
      renderBare(
        <QueryClientProvider client={client}>
          <ConnectorEditor connector="keycloak" instance={null} instances={[]} onClose={vi.fn()} onSave={vi.fn()} />
        </QueryClientProvider>,
      );
    const user = userEvent.setup();
    const first = open();
    await user.type(screen.getByLabelText("Nome da instância"), "sso");
    expect(await screen.findByText(/1 em desativar e 1 em reativar/)).toBeInTheDocument();
    first.unmount();
    onlineManager.setOnline(false);
    open();
    await user.type(screen.getByLabelText("Nome da instância"), "sso");
    await new Promise((settle) => setTimeout(settle, 600));
    expect(screen.queryByText(/em desativar/)).not.toBeInTheDocument();
    onlineManager.setOnline(true);
    expect(await screen.findByText(/1 em desativar e 1 em reativar/)).toBeInTheDocument();
  });

  it("reads again when the form reopens within the console's five fresh seconds", async () => {
    let held = false;
    const asked = inheritedMandates(() => (held ? new Promise<Response>(() => {}) : inherited()));
    const client = consoleClient();
    const open = () =>
      renderBare(
        <QueryClientProvider client={client}>
          <ConnectorEditor connector="keycloak" instance={null} instances={[]} onClose={vi.fn()} onSave={vi.fn()} />
        </QueryClientProvider>,
      );
    const user = userEvent.setup();
    const first = open();
    await user.type(screen.getByLabelText("Nome da instância"), "sso");
    expect(await screen.findByText(/1 em desativar e 1 em reativar/)).toBeInTheDocument();
    first.unmount();
    held = true;
    open();
    await user.type(screen.getByLabelText("Nome da instância"), "sso");
    await waitFor(() => expect(asked).toHaveLength(2));
    expect(screen.queryByText(/em desativar/)).not.toBeInTheDocument();
  });
});

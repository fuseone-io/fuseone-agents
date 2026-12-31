import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ComponentProps } from "react";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { ConversationForm } from "@/features/channels/conversation-form";
import { conversationDefaults, conversationInput } from "@/features/channels/conversation-form-state";
import { setLocale } from "@/i18n";

/*
Who may ask here (NT-026, delivery 2).

The list restricts and never grants, and the server keeps what is stored when
the field is left out. So the console sends it only when the person changed it:
a list sent unchanged would overwrite whatever another administrator saved
meanwhile, reopening a room or putting back somebody just removed.
*/

type Sent = { method: string; url: string; body?: unknown };
type Listing = "ok" | "fails" | "hangs";

const offered = [
  { id: "usr_ana", display: "Ana" },
  { id: "usr_bob", display: "Bob" },
];

function stubApi(requests: Sent[], listing: Listing = "ok") {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: Request) => {
      const text = input.method !== "GET" ? await input.clone().text() : "";
      requests.push({ method: input.method, url: input.url, body: text ? JSON.parse(text) : undefined });
      if (input.url.includes("/admin/conversation-askers")) {
        if (listing === "hangs") return new Promise<Response>(() => {});
        if (listing === "fails") return answer({ title: "não foi possível ler" }, 500);
        return answer({ items: offered });
      }
      if (input.url.includes("/api/v1/me")) {
        return answer({ id: "usr_admin", display: "Admin", kind: "local", grants: [], can: ["provider:write"] });
      }
      if (input.url.includes("/admin/scopes")) {
        return answer({ items: [{ company: "acme", area: "devops", label: "Devops" }] });
      }
      return answer(input.url.includes("/agents") ? { items: [] } : {});
    }),
  );
}

function answer(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": status === 200 ? "application/json" : "application/problem+json" },
  });
}

type Stored = NonNullable<ComponentProps<typeof ConversationForm>["conversation"]>;

function renderForm(over: Partial<Stored> = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: 5_000 }, mutations: { retry: false } },
  });
  const conversation: Stored = {
    id: "C-alerts",
    label: "#alerts",
    scope: { company: "acme", area: "devops" },
    mode: "mentions",
    wants: ["parked"],
    enabled: true,
    ...over,
  };
  return render(
    <QueryClientProvider client={client}>
      <ConversationForm channel="acme-slack" conversation={conversation} onClose={() => {}} />
    </QueryClientProvider>,
  );
}

function saved(requests: Sent[]) {
  return requests.find((one) => one.method === "PUT")?.body as Record<string, unknown> | undefined;
}

async function save(user: ReturnType<typeof userEvent.setup>, requests: Sent[]) {
  await user.click(screen.getByRole("button", { name: "Salvar" }));
  await waitFor(() => expect(saved(requests)).toBeDefined());
  return saved(requests)!;
}

async function add(user: ReturnType<typeof userEvent.setup>, person: string) {
  const picker = await screen.findByRole("combobox", { name: "Quem pode pedir aqui" });
  await waitFor(() => expect(picker).toBeEnabled());
  await user.click(picker);
  await user.click(await screen.findByRole("option", { name: person }));
}

const askersField = () => screen.queryByRole("combobox", { name: "Quem pode pedir aqui" });

describe("who may ask in a conversation", () => {
  let requests: Sent[];

  beforeAll(() => {
    Element.prototype.hasPointerCapture ??= () => false;
    Element.prototype.setPointerCapture ??= () => {};
    Element.prototype.releasePointerCapture ??= () => {};
    Element.prototype.scrollIntoView ??= () => {};
  });

  beforeEach(() => {
    setLocale("pt-BR");
    requests = [];
    stubApi(requests);
  });
  afterEach(() => vi.unstubAllGlobals());

  it.each(["mentions", "both"] as const)("offers the list where %s starts from a mention", async (mode) => {
    renderForm({ mode, sources: ["bot:B1"], runAs: "usr_bot", agent: "sre" });

    expect(await screen.findByRole("combobox", { name: "Quem pode pedir aqui" })).toBeInTheDocument();
  });

  it.each([
    ["announce", {}],
    ["watch", { sources: ["bot:B1"], runAs: "usr_bot", agent: "sre" }],
    ["ticket", { runAs: "usr_bot", ticket: { openFrom: "linked_users", addressFrom: "bot:B1", patterns: ["x"] } }],
    ["the installation", { scope: { company: "*" }, mode: "announce" }],
  ] as const)("hides the list in %s, and asks for nobody", async (mode, over) => {
    renderForm({ mode: mode === "the installation" ? "announce" : mode, ...over } as Partial<Stored>);

    await screen.findByRole("button", { name: "Salvar" });
    expect(askersField()).not.toBeInTheDocument();
    expect(requests.some((one) => one.url.includes("/admin/conversation-askers"))).toBe(false);
  });

  it("reads an empty list as anybody linked", async () => {
    renderForm();

    expect(await screen.findByText("Qualquer pessoa vinculada pode pedir aqui")).toBeInTheDocument();
  });

  it("sends the list a person changed", async () => {
    const user = userEvent.setup();
    renderForm();

    await add(user, "Ana");

    expect(await save(user, requests)).toMatchObject({ askers: ["usr_ana"] });
  });

  it("sends an empty list once the last person is removed", async () => {
    const user = userEvent.setup();
    renderForm({ askers: ["usr_ana"], restrictedAskers: true });

    await user.click(await screen.findByRole("button", { name: "Remover Ana da lista" }));

    expect(await save(user, requests)).toMatchObject({ askers: [] });
  });

  it.each([
    ["empty", {}],
    ["filled", { askers: ["usr_ana"], restrictedAskers: true }],
  ])("leaves an unchanged %s list out of the save", async (_, over) => {
    const user = userEvent.setup();
    renderForm(over);

    await screen.findByRole("combobox", { name: "Quem pode pedir aqui" });

    expect(await save(user, requests)).not.toHaveProperty("askers");
  });

  it("leaves the list out when a person added and removed the same name", async () => {
    const user = userEvent.setup();
    renderForm({ askers: ["usr_bob"], restrictedAskers: true });

    await add(user, "Ana");
    await user.click(screen.getByRole("button", { name: "Remover Ana da lista" }));

    expect(await save(user, requests)).not.toHaveProperty("askers");
  });

  it("leaves the list out when a person removed somebody and put them back", async () => {
    const user = userEvent.setup();
    renderForm({ askers: ["usr_ana", "usr_bob"], restrictedAskers: true });

    await user.click(await screen.findByRole("button", { name: "Remover Ana da lista" }));
    await add(user, "Ana");

    expect(await save(user, requests)).not.toHaveProperty("askers");
  });

  it("does not offer somebody already on the list", async () => {
    const user = userEvent.setup();
    renderForm({ askers: ["usr_ana"], restrictedAskers: true });

    await add(user, "Bob");
    await user.click(screen.getByRole("combobox", { name: "Quem pode pedir aqui" }));

    expect(screen.queryByRole("option", { name: "Ana" })).not.toBeInTheDocument();
  });

  it("never sends a stored list while the field is hidden", async () => {
    const user = userEvent.setup();
    renderForm({ mode: "watch", sources: ["bot:B1"], runAs: "usr_bot", agent: "sre", askers: ["usr_ana"], restrictedAskers: true });

    await screen.findByRole("button", { name: "Salvar" });

    expect(await save(user, requests)).not.toHaveProperty("askers");
  });

  it("keeps the list out when a changed list is hidden by the mode", async () => {
    const user = userEvent.setup();
    renderForm({ mode: "both", sources: ["bot:B1"], runAs: "usr_bot", agent: "sre" });

    await add(user, "Ana");
    await user.click(screen.getByRole("combobox", { name: "O que inicia runs" }));
    await user.click(await screen.findByRole("option", { name: "Observar mensagens selecionadas" }));

    expect(await save(user, requests)).not.toHaveProperty("askers");
  });

  /*
   * Somebody the picker no longer offers may be disabled, and refused, or
   * enabled with no role here, and still able to ask (Revision 1). The mark
   * says what the console knows and nothing more.
   */
  it("marks a stored entry the picker does not offer and keeps it", async () => {
    const user = userEvent.setup();
    renderForm({ askers: ["usr_gone", "usr_ana"], restrictedAskers: true });

    expect(await screen.findByText("Não oferecido pelo seletor")).toBeInTheDocument();
    await add(user, "Bob");

    expect(await save(user, requests)).toMatchObject({ askers: ["usr_gone", "usr_ana", "usr_bob"] });
  });

  it.each(["fails", "hangs"] as const)("never draws a listing that %s as anybody", async (listing) => {
    stubApi(requests, listing);
    renderForm();

    const picker = await screen.findByRole("combobox", { name: "Quem pode pedir aqui" });

    expect(picker).toBeDisabled();
    expect(screen.queryByText("Qualquer pessoa vinculada pode pedir aqui")).not.toBeInTheDocument();
  });

  it("offers a retry when the listing could not be read", async () => {
    stubApi(requests, "fails");
    renderForm();

    expect(await screen.findByRole("button", { name: /Tentar de novo/ })).toBeEnabled();
  });

  /*
   * A list the editor opened without is never sent, whatever the values say:
   * it would carry only what was added and drop whoever was never shown.
   */
  it("never sends a list the editor was not given", () => {
    const stored = { id: "C-alerts", scope: { company: "acme", area: "devops" }, mode: "mentions" as const, enabled: true, restrictedAskers: true };
    const values = { ...conversationDefaults(stored), askers: ["usr_bob"] };

    expect(conversationInput("acme-slack", values, stored).askers).toBeUndefined();
  });
});

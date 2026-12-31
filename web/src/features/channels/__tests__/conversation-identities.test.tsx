import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import {
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  it,
  vi,
} from "vitest";
import { ConversationForm } from "@/features/channels/conversation-form";
import { setLocale } from "@/i18n";

type Request_ = { method: string; url: string; body?: unknown };

const conversation = {
  id: "C-sec",
  label: "#sec",
  scope: { company: "acme", area: "devops" },
  mode: "mentions" as const,
  wants: ["parked"],
  enabled: true,
};

// What the list read says now: the form's own copy of the conversation is the
// one it was opened with, and a link made from inside it must show at once.
let editable = true;

function channelsRead(identities: unknown[]) {
  return {
    items: [
      {
        name: "acme-slack",
        kind: "slack",
        enabled: true,
        hasCredential: true,
        editable,
        identities: [
          { account: "U-WS", principal: "usr_admin", display: "Security Admin" },
        ],
        conversations: [
          { ...conversation, identities },
          { ...conversation, id: "C-other", label: "#other", identities: [] },
        ],
      },
    ],
    kinds: ["slack"],
  };
}

const lara = { id: "usr_lara", display: "Lara" };
const admin = { id: "usr_admin", display: "Security Admin" };

function stubApi(
  requests: Request_[],
  identities: unknown[] = [],
  people: unknown[] = [lara, admin],
) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: Request) => {
      const url = input.url;
      const method = input.method;
      const text = method !== "GET" ? await input.clone().text() : "";
      requests.push({ method, url, body: text ? JSON.parse(text) : undefined });
      if (method !== "GET") return new Response(null, { status: 204 });
      const body = url.includes("/api/v1/me")
        ? { id: "usr_root", display: "Root", kind: "local", grants: [], can: [] }
        : url.includes("/admin/channels/acme-slack/bindable-people")
          ? { items: people }
          : url.includes("/admin/channels")
            ? channelsRead(identities)
            : { items: [] };
      return new Response(JSON.stringify(body), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }),
  );
}

function renderForm(opened?: typeof conversation) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={client}>
      <ConversationForm
        channel="acme-slack"
        conversation={opened}
        onClose={() => {}}
      />
    </QueryClientProvider>,
  );
}

function section() {
  return screen.getByRole("region", { name: "Contas vinculadas nesta conversa" });
}

describe("linking an account inside one conversation", () => {
  beforeAll(() => {
    Element.prototype.hasPointerCapture ??= () => false;
    Element.prototype.setPointerCapture ??= () => {};
    Element.prototype.releasePointerCapture ??= () => {};
    Element.prototype.scrollIntoView ??= () => {};
  });
  beforeEach(() => {
    setLocale("pt-BR");
    editable = true;
  });
  afterEach(() => vi.unstubAllGlobals());

  /*
   * The link is made at the conversation's own address, never at the
   * connection's: the connection's would let the person ask in every
   * conversation, which is what this section exists not to do.
   */
  it("links the account at the conversation, not at the connection", async () => {
    const requests: Request_[] = [];
    stubApi(requests);
    const user = userEvent.setup();
    renderForm(conversation);

    const here = await screen.findByRole("region", {
      name: "Contas vinculadas nesta conversa",
    });
    await user.type(within(here).getByLabelText("Conta no canal"), "U-LARA");
    await user.click(within(here).getByRole("combobox", { name: "Pessoa" }));
    await user.click(await screen.findByRole("option", { name: "Lara" }));
    await user.click(within(here).getByRole("button", { name: "Vincular" }));

    await waitFor(() =>
      expect(requests.find((one) => one.method === "PUT")).toBeDefined(),
    );
    const put = requests.find((one) => one.method === "PUT");
    expect(new URL(put!.url).pathname).toBe(
      "/api/v1/admin/channels/acme-slack/conversations/C-sec/identities/U-LARA",
    );
    expect(put!.body).toEqual({ principal: "usr_lara" });
  });

  /*
   * Enter in the account box links nothing and saves nothing: the section sits
   * inside the conversation's form, and a stray submit would save the form.
   */
  it("does not save the conversation when Enter is pressed in the account box", async () => {
    const requests: Request_[] = [];
    stubApi(requests);
    const user = userEvent.setup();
    renderForm(conversation);

    const here = await screen.findByRole("region", {
      name: "Contas vinculadas nesta conversa",
    });
    await user.type(within(here).getByLabelText("Conta no canal"), "U-LARA{Enter}");

    expect(requests.filter((one) => one.method !== "GET")).toEqual([]);
  });

  /*
   * The chips come from the list read, so they show this conversation's
   * links and no other: not the connection's, which reach everywhere and are
   * shown on the card, and not a sibling conversation's.
   */
  it("shows this conversation's links and removes one at its own address", async () => {
    const requests: Request_[] = [];
    stubApi(requests, [
      { account: "U-LARA", principal: "usr_lara", display: "Lara", conversation: "C-sec" },
    ]);
    const user = userEvent.setup();
    renderForm(conversation);

    const remove = await within(
      await screen.findByRole("region", { name: "Contas vinculadas nesta conversa" }),
    ).findByRole("button", { name: "Remover" });
    expect(within(section()).getByText("U-LARA")).toBeInTheDocument();
    expect(within(section()).queryByText("U-WS")).toBeNull();

    await user.click(remove);

    await waitFor(() =>
      expect(requests.find((one) => one.method === "DELETE")).toBeDefined(),
    );
    expect(
      new URL(requests.find((one) => one.method === "DELETE")!.url).pathname,
    ).toBe("/api/v1/admin/channels/acme-slack/conversations/C-sec/identities/U-LARA");
  });

  /*
   * A conversation that is not stored yet has no address to link at: the
   * server refuses a link to a conversation it does not have.
   */
  it("is not offered while the conversation is being added", async () => {
    stubApi([]);
    renderForm();

    await screen.findByRole("button", { name: "Salvar" });
    expect(
      screen.queryByRole("region", { name: "Contas vinculadas nesta conversa" }),
    ).toBeNull();
  });

  /*
   * A link lends the person's authority, so two people of one name are told
   * apart by what cannot be shared: the second Ana is the one linked.
   */
  it("tells two people of one name apart and links the one chosen", async () => {
    const requests: Request_[] = [];
    const twins = [
      { id: "usr_ana1", display: "Ana Silva" },
      { id: "usr_ana2", display: "Ana Silva" },
    ];
    stubApi(requests, [], twins);
    const user = userEvent.setup();
    renderForm(conversation);

    const here = await screen.findByRole("region", {
      name: "Contas vinculadas nesta conversa",
    });
    await user.type(within(here).getByLabelText("Conta no canal"), "U-ANA");
    await user.click(within(here).getByRole("combobox", { name: "Pessoa" }));
    await user.click(await screen.findByRole("option", { name: "Ana Silva (usr_ana2)" }));
    await user.click(within(here).getByRole("button", { name: "Vincular" }));

    await waitFor(() =>
      expect(requests.find((one) => one.method === "PUT")?.body).toEqual({
        principal: "usr_ana2",
      }),
    );
  });

  /*
   * A picker that could not be read says so, rather than offering nobody as
   * though nobody could be linked.
   */
  it("says the people could not be read instead of offering nobody", async () => {
    stubApi([]);
    const fetcher = globalThis.fetch;
    vi.stubGlobal("fetch", async (input: Request) =>
      input.url.includes("/bindable-people")
        ? new Response("{}", { status: 503 })
        : fetcher(input),
    );
    renderForm(conversation);

    expect(
      await screen.findByText("Não foi possível ler quem pode ser vinculado."),
    ).toBeInTheDocument();
  });

  /*
   * The picker hides when its list fails to read again, and the person
   * chosen before is no longer on screen: a link sent then would name
   * somebody nobody sees.
   */
  it("does not link a person the failed picker no longer shows", async () => {
    const requests: Request_[] = [];
    stubApi(requests, [
      { account: "U-OLD", principal: "usr_admin", display: "Security Admin", conversation: "C-sec" },
    ]);
    const user = userEvent.setup();
    renderForm(conversation);
    const here = await screen.findByRole("region", { name: "Contas vinculadas nesta conversa" });
    await user.click(within(here).getByRole("combobox", { name: "Pessoa" }));
    await user.click(await screen.findByRole("option", { name: "Lara" }));

    failPeople();
    await user.click(within(here).getByRole("button", { name: "Remover" }));
    await screen.findByText("Não foi possível ler quem pode ser vinculado.");
    await user.type(within(here).getByLabelText("Conta no canal"), "U-NEW");

    expect(within(here).getByRole("button", { name: "Vincular" })).toBeDisabled();
  });

  /*
   * A connection the caller only inherits shows no links and takes none, and
   * the people who may be linked on it are not theirs to read.
   */
  it("asks nobody who may be linked on a connection the caller only inherits", async () => {
    const requests: Request_[] = [];
    editable = false;
    stubApi(requests);
    renderForm(conversation);

    await waitFor(() =>
      expect(requests.some((one) => one.url.includes("/admin/channels"))).toBe(true),
    );
    await screen.findByRole("button", { name: "Salvar" });
    expect(requests.filter((one) => one.url.includes("/bindable-people"))).toEqual([]);
    expect(screen.queryByRole("region", { name: "Contas vinculadas nesta conversa" })).toBeNull();
  });
});

// From here on the people cannot be read; everything else answers as before.
function failPeople() {
  const fetcher = globalThis.fetch;
  vi.stubGlobal("fetch", async (input: Request) =>
    input.url.includes("/bindable-people")
      ? new Response("{}", { status: 503 })
      : fetcher(input),
  );
}

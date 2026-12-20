import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ComponentProps } from "react";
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

function stubApi(
  options: {
    can?: string[];
    agents?: unknown[];
    requests?: { method: string; url: string; body?: unknown }[];
  } = {},
) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: Request) => {
      const url = input instanceof Request ? input.url : String(input);
      const method = input instanceof Request ? input.method : "GET";
      if (options.requests) {
        const text =
          input instanceof Request && method !== "GET"
            ? await input.clone().text()
            : "";
        options.requests.push({
          method,
          url,
          body: text ? JSON.parse(text) : undefined,
        });
      }
      const body = url.includes("/api/v1/me")
        ? {
            id: "usr_opsbot",
            display: "Ops Bot",
            kind: "local",
            // company:write is authority over the installation only when it
            // is held there (NT-019): a grant at "*" says so.
            grants: (options.can ?? []).includes("company:write")
              ? [{ company: "*", area: "", role: "admin" }]
              : [],
            can: options.can ?? [],
          }
        : url.includes("/available")
          ? { items: [] }
          : url.includes("/admin/scopes")
            ? {
                items: [
                  { company: "acme", area: "devops", label: "Devops" },
                  { company: "acme", area: "ops", label: "Ops" },
                ],
              }
            : url.includes("/admin/people")
              ? {
                  items: [
                    { id: "usr_opsbot", display: "Ops Bot" },
                    { id: "usr_admin", display: "Security Admin" },
                  ],
                }
              : url.includes("/agents")
                ? {
                    items: options.agents ?? [
                      {
                        agentId: "troubleshooting-sre",
                        name: "Troubleshooting SRE",
                      },
                    ],
                  }
                : {};
      return new Response(JSON.stringify(body), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }),
  );
}

function renderForm(
  conversation?: ComponentProps<typeof ConversationForm>["conversation"],
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });

  return render(
    <QueryClientProvider client={client}>
      <ConversationForm
        channel="acme-slack"
        conversation={conversation}
        onClose={() => {}}
      />
    </QueryClientProvider>,
  );
}

const sre = {
  agentId: "troubleshooting-sre",
  name: "Troubleshooting SRE",
  triggers: [{ type: "channel" }],
};

const mentionsConversation = {
  id: "C-alerts",
  label: "#alerts",
  scope: { company: "acme", area: "devops" },
  mode: "mentions" as const,
  wants: ["parked"],
  enabled: true,
};

function saved(requests: { method: string; body?: unknown }[]) {
  return requests.find((one) => one.method === "PUT")?.body;
}

describe("conversation configuration", () => {
  beforeAll(() => {
    Element.prototype.hasPointerCapture ??= () => false;
    Element.prototype.setPointerCapture ??= () => {};
    Element.prototype.releasePointerCapture ??= () => {};
    Element.prototype.scrollIntoView ??= () => {};
  });

  beforeEach(() => {
    vi.restoreAllMocks();
    setLocale("pt-BR");
    stubApi();
  });
  afterEach(() => vi.unstubAllGlobals());

  /*
   * Sending the card privately as well is a choice about who sees a run's
   * facts, so it is offered where the events are chosen and only where parked
   * runs are among them. A conversation that is never told a run stopped
   * cannot tell anybody privately either, and offering the option there would
   * be a switch that does nothing.
   */
  it("offers private approvals only where parked runs are announced", async () => {
    const user = userEvent.setup();
    renderForm({
      ...mentionsConversation,
      wants: ["parked"],
    });

    expect(
      await screen.findByText("Também avisar em particular quem pode decidir"),
    ).toBeInTheDocument();

    await user.click(screen.getByText("Esperando uma decisão"));

    expect(
      screen.queryByText("Também avisar em particular quem pode decidir"),
    ).not.toBeInTheDocument();
  });

  /*
   * Turning off the event takes the private card with it, on the way out and
   * not only on the way back. The field disappears when parked is unchecked
   * and its value does not, so a request could say one thing while the server
   * stores another — and the console would show it off after the next read,
   * with nothing saying why.
   */
  it("drops the private approval choice when parked stops being announced", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests });
    const user = userEvent.setup();
    renderForm({
      ...mentionsConversation,
      wants: ["parked", "failed"],
      directApprovals: true,
    });

    await user.click(await screen.findByText("Esperando uma decisão"));
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    await waitFor(() => expect(saved(requests)).toBeDefined());
    expect(saved(requests)).toMatchObject({ directApprovals: false });
  });

  /*
   * A room for agent notices only is one step (NT-022): it starts nothing and
   * hears about no run, so the shortcut sets both and saves exactly that.
   */
  it("makes a room that only takes agent notices in one step", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests });
    const user = userEvent.setup();
    renderForm({ ...mentionsConversation, wants: ["parked", "failed"] });

    await user.click(await screen.findByRole("button", { name: "Só avisos de agentes" }));
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    await waitFor(() => expect(saved(requests)).toBeDefined());
    expect(saved(requests)).toMatchObject({ mode: "announce", wants: ["notice"] });
  });

  /*
   * Turning a room to notices only keeps what limits them: the agent it is
   * bound to, the one agent that may post there, and the people a notice may
   * call. Dropping either on save would widen the room without saying so.
   */
  it("keeps the bound agent and allowed mentions when a room turns to notices only", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests });
    const user = userEvent.setup();
    renderForm({ ...mentionsConversation, agent: "troubleshooting-sre", allowedMentions: [{ id: "U0123ABCD", label: "Ana" }] });

    await user.click(await screen.findByRole("button", { name: "Só avisos de agentes" }));
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    await waitFor(() => expect(saved(requests)).toBeDefined());
    expect(saved(requests)).toMatchObject({
      mode: "announce", wants: ["notice"], agent: "troubleshooting-sre",
      allowedMentions: [{ id: "U0123ABCD", label: "Ana" }],
    });
  });

  /*
   * Before saving, a notice room says who may post in it: its agent when it is
   * bound to one, otherwise every agent in the scope granted the notice tool.
   */
  it("names the agents that may post in a notice room before it is saved", async () => {
    stubApi({ agents: [
      { agentId: "fraud-sentinel", name: "Fraud Sentinel", tools: ["$fuseone.notify"] },
      { agentId: "kb-writer", name: "KB Writer", tools: ["kb.search"] },
    ] });
    renderForm({ ...mentionsConversation, mode: "announce", wants: ["notice"] });

    expect(await screen.findByText("Podem postar aqui: Fraud Sentinel.")).toBeInTheDocument();
  });

  it("names only the bound agent when a notice room is bound to one", async () => {
    stubApi({ agents: [
      { agentId: "fraud-sentinel", name: "Fraud Sentinel", tools: ["$fuseone.notify"] },
      { agentId: "patch-bot", name: "Patch Bot", tools: ["$fuseone.notify"] },
    ] });
    renderForm({ ...mentionsConversation, mode: "announce", wants: ["notice"], agent: "patch-bot" });

    expect(await screen.findByText("Podem postar aqui: Patch Bot.")).toBeInTheDocument();
  });

  /*
   * Only an agent granted the notice tool can post. A room bound to one that
   * was not says that nobody will, rather than naming an agent that cannot.
   */
  it("names nobody when the bound agent is not granted notices", async () => {
    stubApi({ agents: [{ agentId: "kb-writer", name: "KB Writer", tools: ["kb.search"] }] });
    renderForm({ ...mentionsConversation, mode: "announce", wants: ["notice"], agent: "kb-writer" });

    expect(await screen.findByText("O agente vinculado não tem a ferramenta de avisos, então ninguém vai postar aqui.")).toBeInTheDocument();
  });

  it("names who may post in a room that also takes mentions", async () => {
    stubApi({ agents: [
      { agentId: "troubleshooting-sre", name: "Troubleshooting SRE", tools: ["$fuseone.notify"], triggers: [{ type: "channel" }] },
    ] });
    renderForm({ ...mentionsConversation, wants: ["parked", "notice"] });

    expect(await screen.findByText("Podem postar aqui: Troubleshooting SRE.")).toBeInTheDocument();
  });

  it("says a room for the whole installation takes notices from every company", async () => {
    stubApi({ can: ["company:write"] });
    renderForm({ ...mentionsConversation, scope: { company: "*", area: "" }, mode: "announce", wants: ["notice"] });

    expect(await screen.findByText(/qualquer agente de qualquer empresa com a ferramenta de avisos/)).toBeInTheDocument();
  });

  /*
   * Binding the agent that may post notices narrows every announcement the
   * room hears to that agent's runs, and that is said before saving.
   */
  it("warns that binding the notice agent narrows the room's other announcements", async () => {
    stubApi({ agents: [{ agentId: "fraud-sentinel", name: "Fraud Sentinel", tools: ["$fuseone.notify"] }] });
    renderForm({ ...mentionsConversation, mode: "announce", wants: ["notice", "finished"], agent: "fraud-sentinel" });

    expect(await screen.findByText(/os outros anúncios desta sala também ficam só com os runs desse agente/)).toBeInTheDocument();
  });

  it("sends the private approval choice when a conversation is saved", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests });
    const user = userEvent.setup();
    renderForm({ ...mentionsConversation, wants: ["parked"] });

    await user.click(
      await screen.findByText("Também avisar em particular quem pode decidir"),
    );
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    await waitFor(() => expect(saved(requests)).toBeDefined());
    expect(saved(requests)).toMatchObject({ directApprovals: true });
  });

  /*
   * A conversation that only reports offers nothing about starting runs.
   *
   * The predicate deciding that was a denylist — anything that is not "watch"
   * takes mentions — so a mode whose whole purpose is to start nothing would
   * have shown the mention fields and offered to configure an inbound path the
   * server refuses.
   */
  it("offers nothing about starting runs for a conversation that only reports", async () => {
    renderForm({ ...mentionsConversation, mode: "announce" });

    expect(await screen.findByText(/O que avisar/)).toBeInTheDocument();
    expect(
      screen.queryByText("Incluir contexto da thread"),
    ).not.toBeInTheDocument();
    expect(screen.queryByText("Ler anexos de texto")).not.toBeInTheDocument();
    expect(
      screen.queryByText("Fontes Slack permitidas"),
    ).not.toBeInTheDocument();
    expect(screen.queryByText("Rodar como")).not.toBeInTheDocument();
  });

  it("explains an empty Slack listing instead of leaving a picker with no choices", async () => {
    renderForm();

    expect(
      await screen.findByText(/O Slack não retornou nenhum canal/),
    ).toBeInTheDocument();
    expect(screen.getByPlaceholderText("C0123ABCDEF")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /Tentar de novo/ }),
    ).toBeEnabled();
  });

  it("shows the watch rule only when selected", async () => {
    const user = userEvent.setup();
    renderForm();

    expect(await screen.findByText(/O que avisar/)).toBeInTheDocument();
    // The agent belongs to the conversation whatever starts its runs; the
    // principal and the sources belong to watched messages alone.
    expect(screen.getByText("Agente desta conversa")).toBeInTheDocument();
    expect(
      screen.queryByText("Fontes Slack permitidas"),
    ).not.toBeInTheDocument();
    expect(screen.queryByText("Rodar como")).not.toBeInTheDocument();

    await user.click(
      screen.getByRole("combobox", { name: /O que inicia runs/ }),
    );
    await user.click(
      await screen.findByRole("option", {
        name: "Observar mensagens selecionadas",
      }),
    );

    expect(screen.getByText("Agente desta conversa")).toBeInTheDocument();
    expect(screen.getByText("Fontes Slack permitidas")).toBeInTheDocument();
    expect(screen.getByText("Rodar como")).toBeInTheDocument();
  });

  /*
   * A conversation that only takes mentions may still say which agent it is
   * for, and that is what lets somebody mention the bot without naming one.
   * Optional here and only here: a watched message carries no text to read a
   * name out of.
   */
  it("binds an agent to a conversation that only takes mentions", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests, agents: [sre] });
    const user = userEvent.setup();
    renderForm(mentionsConversation);

    const picker = await screen.findByRole("combobox", {
      name: /Agente desta conversa/,
    });
    expect(within(picker).getByText(/Nenhum/)).toBeInTheDocument();
    await user.click(picker);
    await user.click(await screen.findByRole("option", { name: sre.name }));
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    await waitFor(() => expect(saved(requests)).toBeDefined());
    expect(saved(requests)).toMatchObject({
      mode: "mentions",
      agent: sre.agentId,
    });
    // The principal is the watched half and must not travel with a mention.
    expect(saved(requests)).not.toHaveProperty("runAs");
  });

  /*
   * An agent is only startable in the scope it is published in, so one chosen
   * for another scope is a configuration the server refuses — and the person
   * finds out on save, having been shown a name the whole time.
   */
  it("clears the agent when the conversation moves to another scope", async () => {
    stubApi({ agents: [sre] });
    const user = userEvent.setup();
    renderForm({ ...mentionsConversation, agent: sre.agentId });

    const picker = await screen.findByRole("combobox", {
      name: /Agente desta conversa/,
    });
    await waitFor(() =>
      expect(within(picker).getByText(sre.name)).toBeInTheDocument(),
    );

    await user.click(screen.getByRole("combobox", { name: "Contexto" }));
    await user.click(await screen.findByRole("option", { name: "Ops" }));

    expect(within(picker).getByText(/Nenhum/)).toBeInTheDocument();
  });

  it("only offers agents that declared the Conversation trigger for watched messages", async () => {
    stubApi({
      agents: [
        { agentId: "internal-only", name: "Internal only", triggers: [] },
        {
          agentId: "troubleshooting-sre",
          name: "Troubleshooting SRE",
          triggers: [{ type: "channel" }],
        },
      ],
    });
    const user = userEvent.setup();
    renderForm({
      id: "C-alerts",
      label: "#alerts",
      scope: { company: "acme", area: "devops" },
      mode: "watch",
      sources: ["B0123ALERT"],
      agent: "",
      runAs: "usr_opsbot",
      wants: ["parked"],
      enabled: true,
    });

    await user.click(
      await screen.findByRole("combobox", { name: /Agente desta conversa/ }),
    );

    expect(
      await screen.findByRole("option", { name: "Troubleshooting SRE" }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("option", { name: "Internal only" }),
    ).not.toBeInTheDocument();
  });

  it("only offers the caller as runAs unless they administer identities", async () => {
    const user = userEvent.setup();
    renderForm();

    await user.click(
      await screen.findByRole("combobox", { name: /O que inicia runs/ }),
    );
    await user.click(
      await screen.findByRole("option", {
        name: "Observar mensagens selecionadas",
      }),
    );

    await user.click(
      await screen.findByRole("combobox", { name: /Rodar como/ }),
    );

    expect(
      await screen.findByRole("option", { name: "Ops Bot" }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("option", { name: "Security Admin" }),
    ).not.toBeInTheDocument();
    expect(
      screen.getByText(/Administradores de identidade podem delegar/),
    ).toBeInTheDocument();
  });

  it("lets identity administrators choose another runAs principal", async () => {
    stubApi({ can: ["identity:write"] });
    const user = userEvent.setup();
    renderForm();

    await user.click(
      await screen.findByRole("combobox", { name: /O que inicia runs/ }),
    );
    await user.click(
      await screen.findByRole("option", {
        name: "Observar mensagens selecionadas",
      }),
    );

    await user.click(
      await screen.findByRole("combobox", { name: /Rodar como/ }),
    );

    expect(
      await screen.findByRole("option", { name: "Ops Bot" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("option", { name: "Security Admin" }),
    ).toBeInTheDocument();
  });

  it("edits an existing conversation instead of creating a second one", async () => {
    renderForm({
      id: "C-alerts",
      label: "#alerts",
      scope: { company: "acme", area: "devops" },
      mode: "watch",
      sources: ["B0123ALERT", "A0123APP"],
      agent: "troubleshooting-sre",
      runAs: "usr_opsbot",
      wants: ["parked", "failed", "finished"],
      enabled: true,
    });

    expect(await screen.findByText("Editar conversa")).toBeInTheDocument();
    const id = screen.getByDisplayValue("C-alerts");
    expect(id).toBeDisabled();
    expect(await screen.findByLabelText("Fontes Slack permitidas")).toHaveValue(
      "B0123ALERT\nA0123APP",
    );
    expect(
      screen.getByText(/Para apontar outro canal Slack/),
    ).toBeInTheDocument();
  });

  it("sends the mention thread context choice when a conversation is saved", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests });
    const user = userEvent.setup();
    renderForm({
      id: "C-alerts",
      label: "#alerts",
      scope: { company: "acme", area: "devops" },
      mode: "mentions",
      threadContext: false,
      wants: ["parked", "failed"],
      enabled: true,
    });

    expect(await screen.findByText("Editar conversa")).toBeInTheDocument();
    await user.click(screen.getByText("Incluir contexto da thread"));
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    await waitFor(() =>
      expect(requests.some((r) => r.method === "PUT")).toBe(true),
    );
    const put = requests.find((r) => r.method === "PUT");
    expect(put?.body).toMatchObject({
      company: "acme",
      area: "devops",
      mode: "mentions",
      threadContext: true,
      // Nobody switched it on, and nothing on screen did either.
      attachments: false,
    });
  });

  it("sends the attachments choice for a watching conversation", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests });
    const user = userEvent.setup();
    renderForm({
      id: "C-alerts",
      label: "#alerts",
      scope: { company: "acme", area: "devops" },
      mode: "watch",
      sources: ["U0123OPS"],
      agent: "troubleshooting-sre",
      runAs: "usr_opsbot",
      wants: ["parked", "failed"],
      enabled: true,
    });

    expect(await screen.findByText("Editar conversa")).toBeInTheDocument();
    await user.click(screen.getByText("Ler anexos de texto"));
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    await waitFor(() =>
      expect(requests.some((r) => r.method === "PUT")).toBe(true),
    );
    expect(requests.find((r) => r.method === "PUT")?.body).toMatchObject({
      mode: "watch",
      attachments: true,
    });
  });

  it("keeps a stored attachments choice when the conversation is saved untouched", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests });
    const user = userEvent.setup();
    renderForm({ ...mentionsConversation, attachments: true });

    expect(await screen.findByText("Editar conversa")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    await waitFor(() =>
      expect(requests.some((r) => r.method === "PUT")).toBe(true),
    );
    expect(requests.find((r) => r.method === "PUT")?.body).toMatchObject({
      attachments: true,
    });
  });

  it("does not send attachments for a conversation that only reports", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests });
    const user = userEvent.setup();
    renderForm({ ...mentionsConversation, attachments: true });

    await user.click(
      await screen.findByRole("combobox", { name: /O que inicia runs/ }),
    );
    await user.click(await screen.findByRole("option", { name: "Só relata" }));
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    await waitFor(() =>
      expect(requests.some((r) => r.method === "PUT")).toBe(true),
    );
    expect(requests.find((r) => r.method === "PUT")?.body).toMatchObject({
      mode: "announce",
      attachments: false,
    });
  });

  it("can keep mentions and watched messages enabled together", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests });
    const user = userEvent.setup();
    renderForm({
      id: "C-alerts",
      label: "#alerts",
      scope: { company: "acme", area: "devops" },
      mode: "both",
      threadContext: false,
      sources: ["B0123ALERT", "A0123APP"],
      agent: "troubleshooting-sre",
      runAs: "usr_opsbot",
      wants: ["parked", "failed"],
      enabled: true,
    });

    expect(
      await screen.findByText("Agente desta conversa"),
    ).toBeInTheDocument();
    expect(screen.getByText("Fontes Slack permitidas")).toBeInTheDocument();
    await user.click(screen.getByText("Incluir contexto da thread"));
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    await waitFor(() =>
      expect(requests.some((r) => r.method === "PUT")).toBe(true),
    );
    const put = requests.find((r) => r.method === "PUT");
    expect(put?.body).toMatchObject({
      company: "acme",
      area: "devops",
      mode: "both",
      threadContext: true,
      sources: ["B0123ALERT", "A0123APP"],
      agent: "troubleshooting-sre",
      runAs: "usr_opsbot",
    });
  });

  it("round-trips the complete governed ticket rule", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests, agents: [sre] });
    const user = userEvent.setup();
    renderForm({
      id: "C-api-access",
      label: "#api-access",
      scope: { company: "acme", area: "devops" },
      mode: "ticket",
      agent: sre.agentId,
      runAs: "usr_opsbot",
      ticket: {
        openFrom: "linked_users",
        addressFrom: "app:A0123TICKET",
        patterns: ["\\bapi[ -]?key\\b", "\\bchave de api\\b"],
      },
      wants: ["parked", "failed"],
      enabled: true,
    });

    expect(
      await screen.findByText("Padrões para abrir ticket"),
    ).toBeInTheDocument();
    expect(screen.getByLabelText("Fonte que endereça aprovadores")).toHaveValue(
      "app:A0123TICKET",
    );
    expect(screen.getByLabelText("Padrões para abrir ticket")).toHaveValue(
      "\\bapi[ -]?key\\b\n\\bchave de api\\b",
    );
    expect(
      screen.queryByText("Incluir contexto da thread"),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByText("Fontes Slack permitidas"),
    ).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Salvar" }));
    await waitFor(() => expect(saved(requests)).toBeDefined());
    expect(saved(requests)).toMatchObject({
      mode: "ticket",
      agent: sre.agentId,
      runAs: "usr_opsbot",
      ticket: {
        openFrom: "linked_users",
        addressFrom: "app:A0123TICKET",
        patterns: ["\\bapi[ -]?key\\b", "\\bchave de api\\b"],
      },
      threadContext: false,
    });
    expect(saved(requests)).not.toHaveProperty("sources");
  });

  /*
   * The channel where a form bot writes the root and the team that owns the
   * request is named later, in the thread. The mark admits the thread; the
   * root stays the request, so the console has to carry whose root it is.
   */
  it("round-trips a marked-thread rule and refuses one with no root source", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests, agents: [sre] });
    const user = userEvent.setup();
    renderForm({
      id: "C-help",
      label: "#dev-platform-help",
      scope: { company: "acme", area: "devops" },
      mode: "ticket",
      agent: sre.agentId,
      runAs: "usr_opsbot",
      ticket: {
        openFrom: "marked_threads",
        rootFrom: "bot:B0BSR3BMU3V",
        addressFrom: "bot:B0BSVG877GW",
        patterns: ["\\[team-sre\\]"],
      },
      wants: ["parked", "failed"],
      enabled: true,
    });

    expect(
      await screen.findByLabelText("Fonte que posta a raiz"),
    ).toHaveValue("bot:B0BSR3BMU3V");
    await user.click(screen.getByRole("button", { name: "Salvar" }));
    await waitFor(() => expect(saved(requests)).toBeDefined());
    expect(saved(requests)).toMatchObject({
      ticket: {
        openFrom: "marked_threads",
        rootFrom: "bot:B0BSR3BMU3V",
        addressFrom: "bot:B0BSVG877GW",
        patterns: ["\\[team-sre\\]"],
      },
    });

    await user.clear(screen.getByLabelText("Fonte que posta a raiz"));
    await user.click(screen.getByRole("button", { name: "Salvar" }));
    expect(
      await screen.findByText(/Informe a fonte exata da raiz/),
    ).toBeInTheDocument();
  });

  // Switching policies must not leave the other one's field behind: a stored
  // root source under `linked_users` is a rule the server refuses.
  it("drops the root source when the ticket opens from a human root", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests, agents: [sre] });
    const user = userEvent.setup();
    renderForm({
      id: "C-help",
      scope: { company: "acme", area: "devops" },
      mode: "ticket",
      agent: sre.agentId,
      runAs: "usr_opsbot",
      ticket: {
        openFrom: "marked_threads",
        rootFrom: "bot:B0BSR3BMU3V",
        addressFrom: "bot:B0BSVG877GW",
        patterns: ["\\[team-sre\\]"],
      },
      enabled: true,
    });

    await user.click(
      await screen.findByRole("combobox", { name: "Como o ticket abre" }),
    );
    await user.click(
      await screen.findByRole("option", { name: "Mensagem raiz de uma pessoa" }),
    );
    await user.click(screen.getByRole("button", { name: "Salvar" }));
    await waitFor(() => expect(saved(requests)).toBeDefined());
    expect(saved(requests)).toMatchObject({
      ticket: { openFrom: "linked_users" },
    });
    expect((saved(requests) as { ticket: Record<string, unknown> }).ticket)
      .not.toHaveProperty("rootFrom");
  });

  /*
   * The room where the answer is written. Picked from the conversations the
   * bot can already reach, because a ticket pointed at a room it cannot post
   * in is a ticket nobody can decide.
   */
  it("carries the review room and refuses the ticket's own conversation", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests, agents: [sre] });
    const user = userEvent.setup();
    renderForm({
      id: "C-help",
      scope: { company: "acme", area: "devops" },
      mode: "ticket",
      agent: sre.agentId,
      runAs: "usr_opsbot",
      ticket: {
        openFrom: "marked_threads",
        rootFrom: "bot:B0BSR3BMU3V",
        addressFrom: "bot:B0BSVG877GW",
        reviewIn: "C-agents",
        patterns: ["\\[team-sre\\]"],
      },
      enabled: true,
    });

    await waitFor(() =>
      expect(screen.getByLabelText("Sala de revisão")).toHaveValue("C-agents"),
    );
    await user.click(screen.getByRole("button", { name: "Salvar" }));
    await waitFor(() => expect(saved(requests)).toBeDefined());
    expect(saved(requests)).toMatchObject({ ticket: { reviewIn: "C-agents" } });

    await user.clear(screen.getByLabelText("Sala de revisão"));
    await user.type(screen.getByLabelText("Sala de revisão"), "C-help");
    await user.click(screen.getByRole("button", { name: "Salvar" }));
    expect(
      await screen.findByText(/A sala de revisão é outra conversa/),
    ).toBeInTheDocument();
  });

  // The emoji a team already uses to say a chamado is done, typed the way
  // people type emoji.
  it("carries the closing emoji and takes the colons off", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests, agents: [sre] });
    const user = userEvent.setup();
    renderForm({
      id: "C-help",
      scope: { company: "acme", area: "devops" },
      mode: "ticket",
      agent: sre.agentId,
      runAs: "usr_opsbot",
      ticket: {
        openFrom: "marked_threads",
        rootFrom: "bot:B0BSR3BMU3V",
        addressFrom: "bot:B0BSVG877GW",
        closesOn: ["white_check_mark"],
        patterns: ["\\[team-sre\\]"],
      },
      enabled: true,
    });

    const field = await screen.findByLabelText("Emoji que encerra o chamado");
    expect(field).toHaveValue("white_check_mark");
    await user.clear(field);
    await user.type(field, ":heavy_check_mark: :white_check_mark:");
    await user.click(screen.getByRole("button", { name: "Salvar" }));
    await waitFor(() => expect(saved(requests)).toBeDefined());
    expect(saved(requests)).toMatchObject({
      ticket: { closesOn: ["heavy_check_mark", "white_check_mark"] },
    });
  });

  it("refuses ticket patterns beyond the server's bounded contract", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests, agents: [sre] });
    const user = userEvent.setup();
    renderForm({
      ...mentionsConversation,
      mode: "ticket",
      agent: sre.agentId,
      runAs: "usr_opsbot",
      ticket: {
        openFrom: "linked_users",
        addressFrom: "app:A0123TICKET",
        patterns: Array.from({ length: 9 }, (_, i) => `pattern-${i}`),
      },
    });

    await user.click(screen.getByRole("button", { name: "Salvar" }));
    expect(
      await screen.findByText(/Informe de 1 a 8 padrões RE2/),
    ).toBeInTheDocument();
    expect(saved(requests)).toBeUndefined();
  });
  /*
   * A room that hears every company is the authority above them all.
   *
   * The server refuses it from anybody else, so offering the option to a
   * curator of one company would be a control that answers 403 — and the
   * console already knows: "company:write" is announced only when it was
   * granted at the installation.
   */
  it("offers the whole installation only to whoever governs it", async () => {
    const user = userEvent.setup();
    stubApi({ can: ["provider:write"] });
    renderForm();

    await user.click(await screen.findByRole("combobox", { name: "Contexto" }));

    expect(
      screen.queryByRole("option", { name: "A instalação inteira" }),
    ).not.toBeInTheDocument();
    expect(
      await screen.findByRole("option", { name: "Devops" }),
    ).toBeInTheDocument();
  });

  /*
   * Nothing inbound is offered for the installation, and nothing inbound is
   * asked of the server either.
   *
   * Listing agents there is a read almost nobody may do, so leaving the query
   * on would paint an error over a field that is not even shown.
   */
  it("asks nothing about starting runs for the whole installation", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ can: ["company:write"], requests });
    const user = userEvent.setup();
    renderForm();

    await user.click(await screen.findByRole("combobox", { name: "Contexto" }));
    await user.click(
      await screen.findByRole("option", { name: "A instalação inteira" }),
    );

    await waitFor(() =>
      expect(
        screen.queryByRole("combobox", { name: /O que inicia runs/ }),
      ).not.toBeInTheDocument(),
    );
    expect(screen.queryByText("Agente desta conversa")).not.toBeInTheDocument();
    expect(
      screen.queryByText("Incluir contexto da thread"),
    ).not.toBeInTheDocument();
    expect(requests.filter((one) => one.url.includes("/agents?"))).toHaveLength(
      0,
    );
  });

  /*
   * What is saved says what the platform will do. The mode field is hidden
   * rather than set, so a request that carried its old value would store a
   * conversation claiming an inbound path the server strips — and the console
   * would disagree with itself on the next read.
   */
  it("saves a conversation for the whole installation as one that only reports", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ can: ["company:write"], requests });
    const user = userEvent.setup();
    renderForm({ ...mentionsConversation, threadContext: true });

    await user.click(await screen.findByRole("combobox", { name: "Contexto" }));
    await user.click(
      await screen.findByRole("option", { name: "A instalação inteira" }),
    );
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    await waitFor(() => expect(saved(requests)).toBeDefined());
    expect(saved(requests)).toMatchObject({
      company: "*",
      mode: "announce",
      threadContext: false,
    });
    expect(saved(requests)).not.toHaveProperty("area");
    expect(saved(requests)).not.toHaveProperty("agent");
  });
  /*
   * "Only reports" is a mode any conversation may take, and taking it drops
   * the agent — a binding on a conversation that starts nothing is a field
   * stored and never read. The mode picker stays, because a room set to report
   * has to be able to become one that answers again.
   */
  it("drops the bound agent when a conversation is set to only report", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests, agents: [sre] });
    const user = userEvent.setup();
    renderForm({ ...mentionsConversation, agent: "troubleshooting-sre" });

    await user.click(
      await screen.findByRole("combobox", { name: /O que inicia runs/ }),
    );
    await user.click(await screen.findByRole("option", { name: "Só relata" }));

    expect(screen.queryByText("Agente desta conversa")).not.toBeInTheDocument();
    expect(
      screen.getByRole("combobox", { name: /O que inicia runs/ }),
    ).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Salvar" }));
    await waitFor(() => expect(saved(requests)).toBeDefined());
    expect(saved(requests)).toMatchObject({ mode: "announce" });
    expect(saved(requests)).not.toHaveProperty("agent");
  });
  /*
   * A half-written watch rule must not trap somebody in the form.
   *
   * The mode field is hidden for the installation and the request says
   * "announce", but the schema went on validating the mode still sitting in
   * the form: an incomplete watch draft failed on sources, an agent and a
   * principal — three fields the screen was no longer showing — and the save
   * did nothing, with nothing to fix and nowhere to fix it.
   */
  it("saves an unfinished watch draft once the installation is picked", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ can: ["company:write"], requests });
    const user = userEvent.setup();
    renderForm({ ...mentionsConversation, mode: "watch" });

    await user.click(await screen.findByRole("combobox", { name: "Contexto" }));
    await user.click(
      await screen.findByRole("option", { name: "A instalação inteira" }),
    );
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    await waitFor(() => expect(saved(requests)).toBeDefined());
    expect(saved(requests)).toMatchObject({ company: "*", mode: "announce" });
  });
  /*
   * A conversation this console cannot draw is not offered for editing.
   *
   * Its mode came from a newer version, and the platform keeps it: a mode
   * nothing here can name starts nothing. The form would fill every field with
   * this console's idea of the nearest value and write that back on save,
   * which is how a room that started nothing becomes one anybody can start
   * runs from by typing in it.
   */
  it("refuses to edit a conversation whose mode came from a newer version", async () => {
    renderForm({ ...mentionsConversation, mode: "a-future-mode" });

    expect(await screen.findByText(/a-future-mode/)).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Salvar" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("combobox", { name: "Contexto" }),
    ).not.toBeInTheDocument();
  });
  /*
   * Drift is announced unless somebody says otherwise.
   *
   * It is in the platform's own defaults for a reason: it fires rarely, and an
   * agent that quietly stopped holding its corrections is precisely what nobody
   * thinks to go and ask about. The console offered no way to ask for it and
   * always sent its own list, so the default was unreachable from the screen
   * while every text on it said otherwise.
   */
  it("announces drift by default, and lets it be turned off", async () => {
    const requests: { method: string; url: string; body?: unknown }[] = [];
    stubApi({ requests });
    const user = userEvent.setup();
    renderForm(mentionsConversation);

    // An existing conversation keeps what it was configured with.
    expect(
      await screen.findByRole("checkbox", { name: "Fora do combinado" }),
    ).not.toBeChecked();

    await user.click(
      screen.getByRole("checkbox", { name: "Fora do combinado" }),
    );
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    await waitFor(() => expect(saved(requests)).toBeDefined());
    expect((saved(requests) as { wants: string[] }).wants).toContain("drifted");
  });

  it("starts a new conversation with drift among the events", async () => {
    stubApi();
    renderForm();

    expect(
      await screen.findByRole("checkbox", { name: "Fora do combinado" }),
    ).toBeChecked();
  });
  /*
   * A conversation asking for a notice this console cannot name is not offered
   * for editing either.
   *
   * The name is in no checkbox, so the form would show a conversation asking
   * for less than it asks for — and save exactly that, dropping a subscription
   * a newer version configured, silently.
   */
  it("refuses to edit a conversation that asks for an unknown event", async () => {
    renderForm({
      ...mentionsConversation,
      wants: ["parked", "a-future-event"],
    });

    expect(await screen.findByText(/a-future-event/)).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Salvar" }),
    ).not.toBeInTheDocument();
  });
});

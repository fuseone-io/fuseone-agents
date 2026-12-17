import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ConversationForm } from "@/features/channels/conversation-form";
import { conversationDefaults, conversationInput, type Conversation } from "@/features/channels/conversation-form-state";
import { parseAllowedMentions } from "@/features/channels/allowed-mentions";
import { setLocale } from "@/i18n";

const api = vi.hoisted(() => ({ mutateAsync: vi.fn() }));

vi.mock("@/features/channels/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/features/channels/api")>()),
  useSaveConversation: () => ({ mutateAsync: api.mutateAsync, isPending: false }),
  useChannelConversations: () => ({ data: { items: [] } }),
}));
vi.mock("@/features/agents/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/features/agents/api")>()),
  useAgentsForScope: () => ({ data: { items: [] } }),
}));
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

beforeEach(() => {
  setLocale("pt-BR");
  api.mutateAsync.mockReset();
  api.mutateAsync.mockResolvedValue(undefined);
});

const stored: Conversation = {
  id: "C07", enabled: true, scope: { company: "acme", area: "ops" }, mode: "mentions", wants: ["parked"],
  allowedMentions: [{ id: "S0123ABCDEF", label: "Time CSIRT" }, { id: "U07ANA001" }],
};

function open(conversation: Conversation = stored) {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ConversationForm channel="acme-slack" conversation={conversation} onClose={vi.fn()} />
    </QueryClientProvider>,
  );
  return screen.queryByLabelText("Quem o agente pode marcar");
}

const save = () => userEvent.click(screen.getByRole("button", { name: /salvar/i }));

describe("whom an agent may mention in a conversation", () => {
  it("shows the stored list and saves it as it was when something else changes", async () => {
    expect(open()).toHaveValue("S0123ABCDEF Time CSIRT\nU07ANA001");
    await save();
    expect(api.mutateAsync.mock.calls[0]?.[0].allowedMentions).toEqual(stored.allowedMentions);
  });

  // Without it nobody learns what to ask the agent for.
  it("says what the agent writes to mention somebody", () => {
    open();
    expect(screen.getByText(/o agente escreve \{\{mention:ID\}\}/)).toBeInTheDocument();
  });

  it("refuses what is not an id, and saves nothing", async () => {
    const field = open()!;
    await userEvent.clear(field);
    await userEvent.type(field, "@csirt");
    await save();
    expect(await screen.findByText(/Cada linha começa com o ID/)).toBeInTheDocument();
    expect(api.mutateAsync).not.toHaveBeenCalled();
  });

  // Where no answer arrives the list would do nothing.
  it("is offered only where an agent's answer arrives", () => {
    expect(open({ ...stored, mode: "announce", wants: ["parked"] })).toBeNull();
  });

  it("is offered where finished runs are announced", () => {
    expect(open({ ...stored, mode: "announce", wants: ["finished"] })).not.toBeNull();
  });

  // Hidden, it must neither be sent nor hold the form on an error nobody sees.
  it("sends no list from a conversation that says no answers", () => {
    const values = { ...conversationDefaults({ ...stored, mode: "announce" }), allowedMentions: "@csirt" };
    expect(conversationInput("acme-slack", values).allowedMentions).toBeUndefined();
  });
});

describe("reading the list as typed", () => {
  it("reads an id and the rest of the line as its name", () => {
    expect(parseAllowedMentions(" S0123ABCDEF  Time CSIRT \n\nU07ANA001")).toEqual([
      { id: "S0123ABCDEF", label: "Time CSIRT" }, { id: "U07ANA001" },
    ]);
  });

  it.each(["here", "C0AUQGQ5CUT", "<!subteam^S0123ABCDEF>", "S0123ABCDEF\nS0123ABCDEF"])("refuses %s", (typed) => {
    expect(parseAllowedMentions(typed)).toBeNull();
  });
});

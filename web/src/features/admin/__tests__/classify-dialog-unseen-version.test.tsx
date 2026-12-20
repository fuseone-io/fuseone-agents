import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ClassifyDialog } from "@/features/admin/classify-dialog";
import type { Tool } from "@/features/admin/api";
import { json } from "@/test/revised-routes";

/*
  A ruling judges every version the dialog showed. An effect the person chose
  while it showed one, by hand or from the platform's suggestion, is not
  recorded for a version that appeared after: it is cleared, and chosen again
  for both. Where the form starts is nobody's choice, and stays.
*/

beforeEach(() => {
  Element.prototype.hasPointerCapture ??= () => false;
  Element.prototype.scrollIntoView ??= () => {};
});
afterEach(() => vi.unstubAllGlobals());

const definition = (digest: string) => ({
  digest, description: digest, inputSchema: "{}", firstSeenAt: "2026-12-01T00:00:00Z",
});

const listed: Tool = {
  toolId: "acme.lookup", server: "acme", effect: "unknown", untrusted: true, digest: "a", stale: true,
  suggested: { effect: "read", untrusted: true, why: "Lists records." },
  rulings: [{ level: "platform", scope: { company: "*", area: "" }, effect: "write", untrusted: true, inForce: true }],
};

/** Opens the dialog; the comparison answers when `reveal` is called. */
function openPending() {
  const bodies: unknown[] = [];
  let answer: (said: Response) => void = () => {};
  const comparison = new Promise<Response>((resolve) => { answer = resolve; });
  vi.stubGlobal("fetch", async (input: Request) => {
    if (input.method !== "GET") {
      bodies.push(await input.clone().json().catch(() => null));
      return new Response(null, { status: 204 });
    }
    return (await comparison).clone();
  });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <ClassifyDialog tool={listed} tools={[]} onClose={vi.fn()} />
    </QueryClientProvider>,
  );
  const reveal = () => answer(json({ offered: definition("a"), others: [definition("b")] }));
  return { bodies, reveal };
}

const record = () => screen.getByRole("button", { name: "Registrar classificação" });
const effectField = () => screen.getByLabelText("O que esta ferramenta faz com o mundo");

describe("an effect chosen before another version appeared", () => {
  it("from the platform's suggestion, is cleared and not recorded", async () => {
    const { bodies, reveal } = openPending();
    await userEvent.click(await screen.findByRole("button", { name: "Usar a sugestão" }));
    reveal();
    expect(await screen.findByText(/Apareceu outra versão desta ferramenta/)).toBeInTheDocument();
    expect(record()).toBeDisabled();
    expect(bodies).toEqual([]);
  });

  it("by hand, is cleared, and chosen again it judges both versions", async () => {
    const user = userEvent.setup();
    const { bodies, reveal } = openPending();
    await user.click(effectField());
    await user.click(screen.getByRole("option", { name: /^leitura/i }));
    reveal();
    expect(await screen.findByText(/Apareceu outra versão desta ferramenta/)).toBeInTheDocument();
    expect(record()).toBeDisabled();
    await user.click(effectField());
    await user.click(screen.getByRole("option", { name: /^leitura/i }));
    await user.click(record());
    expect(bodies[0]).toMatchObject({ effect: "read", alsoJudged: ["b"] });
  });
});

it("clears a choice on A and B when a refetch now offers A and C", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const bodies: unknown[] = [];
  let other = "version-b";
  vi.stubGlobal("fetch", async (input: Request) => {
    if (input.method === "GET") {
      return json({ judged: definition("old"), offered: definition("a"), others: [definition(other)] });
    }
    bodies.push(await input.clone().json());
    return new Response(null, { status: 204 });
  });
  render(
    <QueryClientProvider client={client}>
      <ClassifyDialog tool={listed} tools={[]} onClose={vi.fn()} />
    </QueryClientProvider>,
  );
  const user = userEvent.setup();
  await screen.findByText(/version-b/);
  await user.click(effectField());
  await user.click(screen.getByRole("option", { name: /^leitura/i }));
  expect(record()).toBeEnabled();
  other = "version-c";
  await client.invalidateQueries({ queryKey: ["admin", "definition"] });
  await screen.findByText(/version-c/);
  await user.click(record());
  expect(bodies).toEqual([]);
  expect(record()).toBeDisabled();
  expect(screen.getByText(/Apareceu outra versão/)).toBeInTheDocument();
});

it("preserves a chosen effect when versions reorder and disappear", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const bodies: unknown[] = [];
  let others = ["version-b", "version-c"];
  vi.stubGlobal("fetch", async (input: Request) => {
    if (input.method === "GET") {
      return json({ judged: definition("old"), offered: definition("a"), others: others.map(definition) });
    }
    bodies.push(await input.clone().json());
    return new Response(null, { status: 204 });
  });
  render(
    <QueryClientProvider client={client}>
      <ClassifyDialog tool={listed} tools={[]} onClose={vi.fn()} />
    </QueryClientProvider>,
  );
  const user = userEvent.setup();
  await screen.findByText(/version-c/);
  await user.click(effectField());
  await user.click(screen.getByRole("option", { name: /^leitura/i }));
  others = ["version-c", "version-b"];
  await client.invalidateQueries({ queryKey: ["admin", "definition"] });
  await screen.findByText(/version-c/);
  expect(record()).toBeEnabled();
  others = ["version-c"];
  await client.invalidateQueries({ queryKey: ["admin", "definition"] });
  await screen.findByText(/2 versões diferentes/);
  expect(record()).toBeEnabled();
  await user.click(record());
  expect(bodies[0]).toMatchObject({ effect: "read", alsoJudged: ["version-c"] });
});

it.each(["pointer", "keyboard", "space", "touch", "click only"] as const)("clears an explicit choice of the prefilled effect by %s", async (by) => {
  const user = userEvent.setup();
  const { bodies, reveal } = openPending();
  await user.click(effectField());
  const selected = screen.getByRole("option", { name: /^escrita/i });
  expect(selected).toHaveAttribute("data-state", "checked");
  expect(selected).toHaveFocus();
  const activate = {
    pointer: () => user.click(selected),
    keyboard: () => user.keyboard("{Enter}"),
    space: () => user.keyboard(" "),
    touch: () => user.pointer({ keys: "[TouchA]", target: selected }),
    // A click can activate the item without preceding pointer or key events.
    "click only": () => fireEvent.click(selected, { detail: 0 }),
  };
  await activate[by]();
  expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  expect(record()).toBeDisabled();
  reveal();
  await screen.findByText(/2 versões diferentes/);
  await user.click(record());
  expect(bodies).toEqual([]);
  expect(record()).toBeDisabled();
  expect(screen.getByText(/Apareceu outra versão/)).toBeInTheDocument();
});

it("keeps the prefill if the person dismisses the effect menu without choosing", async () => {
  const user = userEvent.setup();
  const { bodies, reveal } = openPending();
  await user.click(effectField());
  await user.keyboard("{Escape}");
  reveal();
  await screen.findByText(/2 versões diferentes/);
  await user.click(record());
  expect(bodies[0]).toMatchObject({ effect: "write", alsoJudged: ["b"] });
});

it("keeps the prefill when typeahead uses Space as part of a search before Escape", async () => {
  const user = userEvent.setup();
  const { bodies, reveal } = openPending();
  await user.click(effectField());
  const selected = screen.getByRole("option", { name: /^escrita/i });
  expect(selected).toHaveFocus();
  await user.keyboard("escrita ");
  expect(screen.getByRole("listbox")).toBeInTheDocument();
  await user.keyboard("{Escape}");
  reveal();
  await screen.findByText(/2 versões diferentes/);
  await user.click(record());
  expect(bodies[0]).toMatchObject({ effect: "write", alsoJudged: ["b"] });
});

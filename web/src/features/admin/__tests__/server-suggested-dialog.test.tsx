import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ClassifyDialog } from "@/features/admin/classify-dialog";
import type { Tool } from "@/features/admin/api";
import { json } from "@/test/revised-routes";

afterEach(() => vi.unstubAllGlobals());

const definition = (digest: string) => ({
  digest, description: digest, inputSchema: "{}", firstSeenAt: "2026-12-01T00:00:00Z",
});

/** A tool whose ruling went stale, listed with one version and the server's word. */
const listed: Tool = {
  toolId: "acme.lookup", server: "acme", effect: "unknown", untrusted: true, digest: "a", stale: true,
  serverSuggested: { effect: "read", untrusted: true, hint: "readOnly" },
  rulings: [{
    level: "platform", scope: { company: "*", area: "" }, effect: "write", untrusted: true, inForce: true,
  }],
};

function open(comparison: Promise<Response>) {
  const bodies: unknown[] = [];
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
  return bodies;
}

const record = () => screen.getByRole("button", { name: "Registrar classificação" });
const useIt = () => screen.findByRole("button", { name: "Usar a sugestão" });

describe("a suggestion from the tool's own server (NT-024)", () => {
  it("says whose word it is and records it like any ruling", async () => {
    const bodies = open(Promise.resolve(json({ offered: definition("a") })));
    expect(await screen.findByText(/O servidor descreve esta ferramenta como/)).toBeInTheDocument();
    expect(screen.getByText(/palavra do próprio servidor/)).toBeInTheDocument();
    await userEvent.click(await useIt());
    await userEvent.click(record());
    expect(bodies[0]).toMatchObject({ effect: "read", untrusted: true });
  });

  it("is not offered once the comparison shows another version", async () => {
    open(Promise.resolve(json({ offered: definition("a"), others: [definition("b")] })));
    await screen.findByText(/2 versões diferentes/);
    expect(screen.queryByText(/O servidor descreve esta ferramenta como/)).toBeNull();
  });

  // The reviewer's sequence: filled from the server's word while the list
  // showed one version, and then the comparison reveals another.
  it("is not applied to a version that appeared after it filled the form", async () => {
    let answer: (said: Response) => void = () => {};
    const bodies = open(new Promise<Response>((resolve) => { answer = resolve; }));
    await userEvent.click(await useIt());
    answer(json({ offered: definition("a"), others: [definition("b")] }));
    expect(await screen.findByText(/Apareceu outra versão desta ferramenta/)).toBeInTheDocument();
    expect(record()).toBeDisabled();
    expect(bodies).toEqual([]);
  });
});

it("lets the curator choose read independently after another version appeared", async () => {
  Element.prototype.hasPointerCapture ??= () => false;
  Element.prototype.scrollIntoView ??= () => {};
  let answer: (said: Response) => void = () => {};
  const bodies = open(new Promise<Response>((resolve) => { answer = resolve; }));
  const user = userEvent.setup();
  await user.click(await useIt());
  answer(json({ offered: definition("a"), others: [definition("b")] }));
  expect(await screen.findByText(/Apareceu outra versão/)).toBeInTheDocument();
  expect(record()).toBeDisabled();
  await user.click(screen.getByLabelText("O que esta ferramenta faz com o mundo"));
  await user.click(screen.getByRole("option", { name: /^leitura/i }));
  expect(record()).toBeEnabled();
  await user.click(record());
  expect(bodies[0]).toMatchObject({ effect: "read", alsoJudged: ["b"] });
});

it("removes the server hint from the ruling summary when a second definition appears", async () => {
  open(Promise.resolve(json({
    judged: definition("previous"), offered: definition("a"), others: [definition("b")],
  })));
  await screen.findByText(/2 versões diferentes/);
  expect(screen.queryByText(/O servidor diz que é somente leitura/)).toBeNull();
  expect(screen.queryByRole("button", { name: "Usar a sugestão" })).toBeNull();
});

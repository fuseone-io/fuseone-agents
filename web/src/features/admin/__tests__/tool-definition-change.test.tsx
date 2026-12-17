import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ClassifyDialog } from "@/features/admin/classify-dialog";
import type { Tool } from "@/features/admin/api";
import type { components } from "@/lib/api/schema.gen";
import { json } from "@/test/revised-routes";

type Definitions = components["schemas"]["ToolDefinitions"];

afterEach(() => vi.unstubAllGlobals());

const definition = (description: string, schema: object) => ({
  digest: description,
  description,
  inputSchema: JSON.stringify(schema),
  firstSeenAt: "2026-12-01T00:00:00Z",
});

type Answer = Definitions | Response | Promise<Response>;

const listed = (over: Partial<Tool> = {}): Tool => ({
  toolId: "crm.lookup", server: "crm", effect: "unknown", untrusted: true, digest: "now", stale: true,
  // What was ruled before, so the form opens filled in and ready to record.
  rulings: [{
    level: "platform", scope: { company: "*", area: "" }, effect: "read", untrusted: false, inForce: true,
  }],
  ...over,
});

/** The dialog over a tool, with the definitions at the network. */
function open(over: Partial<Tool>, answer: Answer, onClose = vi.fn()) {
  const asked: string[] = [];
  const written: string[] = [];
  const bodies: unknown[] = [];
  vi.stubGlobal("fetch", async (input: Request) => {
    const url = new URL(input.url, "http://x");
    if (input.method !== "GET") {
      written.push(`${input.method} ${url.pathname}`);
      bodies.push(await input.clone().json().catch(() => null));
      return new Response(null, { status: 204 });
    }
    asked.push(url.pathname + url.search);
    const said = await answer;
    return said instanceof Response ? said.clone() : json(said);
  });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <ClassifyDialog tool={listed(over)} tools={[]} onClose={onClose} />
    </QueryClientProvider>,
  );
  return { asked, written, bodies };
}

const conflict = () => json({ title: "The tool changed", status: 409 }, 409);
const record = () => screen.queryByRole("button", { name: "Registrar classificação" });
const effect = () => screen.queryByLabelText("O que esta ferramenta faz com o mundo");

const change = () => screen.findByRole("region", { name: "O que mudou desde a classificação" });

describe("reviewing a ruling its tool outgrew", () => {
  it("shows the argument the server added, and that the description is the same", async () => {
    const { asked } = open({}, {
      judged: definition("Look up", { properties: { id: { type: "string" } } }),
      offered: definition("Look up", { properties: { id: { type: "string" }, force: { type: "boolean" } } }),
    });
    const region = await change();
    expect(await within(region).findByText(/"force"/)).toBeInTheDocument();
    expect(within(region).getByText(/"force"/).closest("ins")).not.toBeNull();
    expect(within(region).getByText("A descrição é a mesma.")).toBeInTheDocument();
    expect(asked[0]).toMatch(/\/admin\/tools\/crm\.lookup\/definition\?offered=now$/);
  });

  it("shows both descriptions when the wording moved", async () => {
    open({}, { judged: definition("Look up", {}), offered: definition("Look up and close", {}) });
    const region = await change();
    expect(within(region).getByText("Look up").closest("del")).not.toBeNull();
    expect(within(region).getByText("Look up and close").closest("ins")).not.toBeNull();
    expect(within(region).getByText("Os argumentos são os mesmos.")).toBeInTheDocument();
  });

  // Two workers given two versions: both are read, and one ruling settles both.
  it("shows every version in use and rules on the ones it showed", async () => {
    const { bodies } = open({ alsoOffered: ["listed before"] }, {
      judged: definition("Look up", {}),
      offered: definition("Look up faster", {}),
      others: [definition("Look up and close", {})],
    });
    const region = await change();
    expect(await within(region).findByText(/2 versões diferentes/)).toBeInTheDocument();
    expect(within(region).getByText("Look up faster").closest("ins")).not.toBeNull();
    expect(within(region).getByText("Look up and close").closest("ins")).not.toBeNull();
    await userEvent.click(record()!);
    expect(bodies[0]).toMatchObject({ digest: "now", alsoJudged: ["Look up and close"] });
  });

  it("says it cannot compare when the judged definition was never kept", async () => {
    open({}, { offered: definition("Look up", {}) });
    expect(within(await change()).getByText(/não foi guardada/)).toBeInTheDocument();
  });

  it("compares nothing when the tool is no longer the one on the form, and leads back to the list", async () => {
    const onClose = vi.fn();
    const { asked } = open({}, conflict(), onClose);
    expect(await screen.findByText("Este formulário é sobre uma definição que não vale mais")).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "O que mudou desde a classificação" })).toBeNull();
    expect(asked).toHaveLength(1);
    await userEvent.click(screen.getByRole("button", { name: "Voltar para a lista" }));
    expect(onClose).toHaveBeenCalled();
  });

  it("asks nothing for a tool whose ruling still holds", () => {
    const { asked } = open({ stale: false, effect: "read" }, {});
    expect(asked).toEqual([]);
    expect(screen.queryByRole("region", { name: "O que mudou desde a classificação" })).toBeNull();
  });
});

/*
Somebody reviewed the same definition first. The server takes any ruling on the
definition on offer, so nothing but this form stands between its older answers
and the review that was just recorded.
*/
describe("recording from a form the comparison did not confirm", () => {
  it("offers no way to write once the comparison is refused", async () => {
    const { written } = open({}, conflict());
    await screen.findByText("Este formulário é sobre uma definição que não vale mais");

    expect(record()).toBeNull();
    expect(effect()).toBeNull();
    for (const button of screen.getAllByRole("button")) {
      if (button.isConnected) await userEvent.click(button);
    }
    expect(written).toEqual([]);
  });

  it("records nothing while the comparison has not answered, nor when its answer is the refusal", async () => {
    let answer: (said: Response) => void = () => {};
    const { written } = open({}, new Promise<Response>((resolve) => { answer = resolve; }));
    expect(effect()).toHaveTextContent(/leitura/i);
    expect(record()).toBeDisabled();
    await userEvent.click(record()!);
    // Withdrawing the ceiling writes over the review just the same.
    expect(screen.queryByRole("button", { name: /retirar|remover/i })).toBeNull();

    answer(conflict());
    await screen.findByText("Este formulário é sobre uma definição que não vale mais");
    expect(record()).toBeNull();
    expect(written).toEqual([]);
  });

  it("records nothing when the comparison failed, and lets it be asked again", async () => {
    const { written } = open({}, json({ title: "down", status: 500 }, 500));
    await screen.findByRole("button", { name: /tentar/i }, { timeout: 4000 });
    expect(record()).toBeDisabled();
    expect(written).toEqual([]);
  });

  it("records once the change was shown", async () => {
    const { written } = open({}, { judged: definition("Look up", {}), offered: definition("Look up and close", {}) });
    await change();
    await userEvent.click(record()!);
    expect(written).toEqual(["PUT /api/v1/admin/tools/crm.lookup/classification"]);
  });

  // The console keeps reads for a few seconds. A form reopened within them has
  // to ask again: that is when somebody else's review may have been recorded.
  it("asks again when the form is reopened, rather than trusting what it heard before", async () => {
    let reviewed = false;
    const written: string[] = [];
    vi.stubGlobal("fetch", async (input: Request) => {
      if (input.method !== "GET") written.push(input.method);
      return reviewed
        ? conflict()
        : json({ judged: definition("Look up", {}), offered: definition("Look up and close", {}) });
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 60_000 } } });
    const dialog = (tool: Tool | null) => (
      <QueryClientProvider client={client}>
        <ClassifyDialog tool={tool} tools={[]} onClose={vi.fn()} />
      </QueryClientProvider>
    );
    const one = listed();
    const { rerender } = render(dialog(one));
    await change();
    rerender(dialog(null));
    reviewed = true;
    rerender(dialog(one));

    expect(record()).toBeDisabled();
    await screen.findByText("Este formulário é sobre uma definição que não vale mais");
    expect(record()).toBeNull();
    expect(written).toEqual([]);
  });

  it("does not wait for a comparison on a tool that has none to make", () => {
    open({ stale: false, effect: "read" }, {});
    expect(record()).toBeEnabled();
  });
});

/*
A tool nobody ever ruled on, offered in two versions from the start. It is not
stale, so it once opened like any other and each version took its own review.
*/
describe("the first ruling on a tool offered in two versions", () => {
  const fresh = (over: Partial<Tool> = {}) => ({
    stale: false, rulings: undefined, alsoOffered: ["listed before"],
    suggested: { effect: "read" as const, untrusted: false, why: "known server" }, ...over,
  });
  const both = {
    offered: definition("Look up", { properties: { id: { type: "string" } } }),
    others: [definition("Look up and close", { properties: { id: { type: "string" } } })],
  };
  const answer = async () => userEvent.click(screen.getByRole("button", { name: /sugest/i }));
  const versions = () => screen.findByRole("region", { name: "Versões em uso" });

  it("shows both versions and records one ruling about the two", async () => {
    const { bodies } = open(fresh(), both);
    const region = await versions();
    expect(within(region).getByText(/2 versões diferentes/)).toBeInTheDocument();
    expect(within(region).getByText(/"id"/)).toBeInTheDocument();
    expect(within(region).getByText("Look up and close").closest("ins")).not.toBeNull();
    // Nothing was classified before, so nothing is missing from the record.
    expect(within(region).queryByText(/não foi guardada/)).toBeNull();
    await answer();
    await userEvent.click(record()!);
    expect(bodies).toHaveLength(1);
    expect(bodies[0]).toMatchObject({ digest: "now", effect: "read", alsoJudged: ["Look up and close"] });
  });

  it("records nothing before both versions were shown", async () => {
    const { written } = open(fresh(), new Promise<Response>(() => {}));
    await answer();
    expect(record()).toBeDisabled();
    await userEvent.click(record()!);
    expect(written).toEqual([]);
  });

  it("offers no way to write once somebody else ruled first", async () => {
    const { written } = open(fresh(), conflict());
    await screen.findByText("Este formulário é sobre uma definição que não vale mais");
    expect(record()).toBeNull();
    expect(written).toEqual([]);
  });

  it("does not wait for a comparison on a tool offered in one version", async () => {
    const { asked, bodies } = open(fresh({ alsoOffered: undefined }), new Promise<Response>(() => {}));
    await answer();
    expect(record()).toBeEnabled();
    await userEvent.click(record()!);
    expect(bodies[0]).not.toHaveProperty("alsoJudged");
    expect(asked.filter((url) => url.includes("/definition"))).toEqual([]);
  });
});

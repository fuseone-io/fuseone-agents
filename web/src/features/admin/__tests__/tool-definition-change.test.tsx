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

/** The dialog over a tool, with the definitions at the network. */
function open(over: Partial<Tool>, answer: Definitions | Response, onClose = vi.fn()) {
  const asked: string[] = [];
  vi.stubGlobal("fetch", async (input: Request | string) => {
    const url = new URL(typeof input === "string" ? input : input.url, "http://x");
    asked.push(url.pathname + url.search);
    return answer instanceof Response ? answer.clone() : json(answer);
  });
  const tool: Tool = {
    toolId: "crm.lookup", server: "crm", effect: "unknown", untrusted: true, digest: "now", stale: true, ...over,
  };
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <ClassifyDialog tool={tool} tools={[]} onClose={onClose} />
    </QueryClientProvider>,
  );
  return asked;
}

const change = () => screen.findByRole("region", { name: "O que mudou desde a classificação" });

describe("reviewing a ruling its tool outgrew", () => {
  it("shows the argument the server added, and that the description is the same", async () => {
    const asked = open({}, {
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

  it("says it cannot compare when the judged definition was never kept", async () => {
    open({}, { offered: definition("Look up", {}) });
    expect(within(await change()).getByText(/não foi guardada/)).toBeInTheDocument();
  });

  it("compares nothing when the tool is no longer the one on the form, and leads back to the list", async () => {
    const onClose = vi.fn();
    const asked = open({}, json({ title: "The tool changed", status: 409 }, 409), onClose);
    expect(await screen.findByText("Este formulário é sobre uma definição que não vale mais")).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "O que mudou desde a classificação" })).toBeNull();
    expect(asked).toHaveLength(1);
    await userEvent.click(screen.getByRole("button", { name: "Voltar para a lista" }));
    expect(onClose).toHaveBeenCalled();
  });

  it("asks nothing for a tool whose ruling still holds", () => {
    const asked = open({ stale: false, effect: "read" }, {});
    expect(asked).toEqual([]);
    expect(screen.queryByRole("region", { name: "O que mudou desde a classificação" })).toBeNull();
  });
});

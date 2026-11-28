import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Tool } from "@/features/admin/api";
import { BulkClassifyDialog } from "@/features/admin/bulk-classify-dialog";

/*
Classifying many tools with one confirmation: pick them by name or by what is
waiting, say once what they do, and see on the button how many and as what
before it is pressed. Each tool's suggestion can be accepted in one go too.
*/

const api = vi.hoisted(() => ({ mutateAsync: vi.fn() }));

vi.mock("@/features/admin/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/features/admin/api")>();
  return { ...actual, useClassifyTools: () => ({ mutateAsync: api.mutateAsync, isPending: false }) };
});

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

function tool(toolId: string, overrides: Partial<Tool> = {}): Tool {
  return { toolId, server: "dpg", effect: "unknown", untrusted: false, digest: `sha:${toolId}`, ...overrides };
}

const tools = [
  tool("dpg.get_table", { suggested: { effect: "read", why: "reads a table" } }),
  tool("dpg.list_tables"),
  tool("dpg.delete_table", { suggested: { effect: "destructive", why: "drops a table" } }),
  tool("dpg.get_owner", { effect: "read" }),
];

function open() {
  return render(<BulkClassifyDialog open onClose={vi.fn()} tools={tools} offerOf={() => "platform"} />);
}

function sent() {
  return api.mutateAsync.mock.calls.at(-1)?.[0];
}

describe("the bulk classification", () => {
  beforeEach(() => {
    Element.prototype.hasPointerCapture ??= () => false;
    Element.prototype.scrollIntoView ??= () => {};
    api.mutateAsync.mockReset();
    api.mutateAsync.mockResolvedValue(undefined);
  });

  it("starts on what is waiting, and narrows by name", async () => {
    const user = userEvent.setup();
    open();
    const list = screen.getByRole("list", { name: /ferramentas/i });
    expect(within(list).getAllByRole("checkbox")).toHaveLength(3);
    await user.type(screen.getByLabelText("Filtrar pelo nome"), "get_*");
    expect(within(list).getAllByRole("checkbox")).toHaveLength(1);
  });

  it("classifies the tools picked as one effect, saying how many and as what", async () => {
    const user = userEvent.setup();
    open();
    await user.type(screen.getByLabelText("Filtrar pelo nome"), "*_table*");
    await user.click(screen.getByRole("checkbox", { name: /selecionar todas as mostradas \(3\)/i }));
    await user.click(screen.getByRole("button", { name: "Classificar 3 como leitura" }));

    expect(sent().map((r: { toolId: string }) => r.toolId)).toEqual(["dpg.get_table", "dpg.list_tables", "dpg.delete_table"]);
    expect(sent()[0]).toEqual({ toolId: "dpg.get_table", effect: "read", untrusted: false, digest: "sha:dpg.get_table" });
  });

  it("accepts each picked tool's own suggestion", async () => {
    const user = userEvent.setup();
    open();
    await user.click(screen.getByRole("checkbox", { name: /selecionar todas as mostradas \(3\)/i }));
    await user.click(screen.getByRole("button", { name: "Aceitar as sugestões (2)" }));

    expect(sent().map((r: { toolId: string; effect: string }) => [r.toolId, r.effect])).toEqual([
      ["dpg.get_table", "read"], ["dpg.delete_table", "destructive"],
    ]);
  });

  it("offers nothing to press with nothing picked", () => {
    open();
    expect(screen.getByRole("button", { name: "Classificar 0 como leitura" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Aceitar as sugestões (0)" })).toBeDisabled();
  });
});

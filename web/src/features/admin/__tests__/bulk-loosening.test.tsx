import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Tool, ToolRuling } from "@/features/admin/api";
import { BulkClassifyDialog } from "@/features/admin/bulk-classify-dialog";
import { batchFor, loosened } from "@/features/admin/bulk-classify-model";

/*
Reclassifying everything a server changed, in one go, turned issue creation
and message sending from write into read. The batch names what it would loosen
and waits for somebody to say so.
*/

const api = vi.hoisted(() => ({ mutateAsync: vi.fn() }));

vi.mock("@/features/admin/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/features/admin/api")>();
  return { ...actual, useClassifyTools: () => ({ mutateAsync: api.mutateAsync, isPending: false }) };
});

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

function ruled(toolId: string, effect: ToolRuling["effect"], overrides: Partial<Tool> = {}): Tool {
  return {
    toolId, server: "jira", effect: "unknown", untrusted: true, stale: true, digest: `sha:${toolId}`,
    rulings: [{ level: "platform", scope: { company: "*", area: "" }, effect, untrusted: true, inForce: true }],
    ...overrides,
  };
}

const create = ruled("jira.create", "write");
const search = ruled("jira.search", "read");
const platform = () => "platform" as const;

describe("a batch that loosens a ruling", () => {
  beforeEach(() => {
    Element.prototype.hasPointerCapture ??= () => false;
    Element.prototype.scrollIntoView ??= () => {};
    api.mutateAsync.mockReset();
    api.mutateAsync.mockResolvedValue(undefined);
  });

  it("finds only what would get a weaker effect than it was ruled", () => {
    const tools = [create, search, ruled("jira.wipe", "destructive")];
    const to = (effect: "read" | "write" | "destructive") =>
      loosened(tools, batchFor(tools, { effect, untrusted: true }, platform)).map((one) => one.toolId);
    expect(to("read")).toEqual(["jira.create", "jira.wipe"]);
    expect(to("write")).toEqual(["jira.wipe"]);
    expect(to("destructive")).toEqual([]);
  });

  it("is not sent until the person says those tools really are weaker", async () => {
    const user = userEvent.setup();
    render(<BulkClassifyDialog open onClose={vi.fn()} tools={[create, search]} offerOf={platform} />);
    await user.click(screen.getByRole("checkbox", { name: /selecionar todas as mostradas/i }));
    await user.click(screen.getByLabelText("Efeito"));
    await user.click(screen.getByRole("option", { name: "leitura" }));
    await user.click(screen.getByRole("button", { name: "Classificar 2 como leitura" }));

    expect(api.mutateAsync).not.toHaveBeenCalled();
    const asked = screen.getByRole("alertdialog");
    expect(asked).toHaveTextContent("jira.create");
    expect(asked).not.toHaveTextContent("jira.search");

    await user.click(screen.getByRole("button", { name: "Afrouxar e classificar" }));
    expect(api.mutateAsync).toHaveBeenCalledOnce();
  });

  it("records nothing when the person goes back", async () => {
    const user = userEvent.setup();
    render(<BulkClassifyDialog open onClose={vi.fn()} tools={[create]} offerOf={platform} />);
    await user.click(screen.getByRole("checkbox", { name: /selecionar todas as mostradas/i }));
    await user.click(screen.getByLabelText("Efeito"));
    await user.click(screen.getByRole("option", { name: "leitura" }));
    await user.click(screen.getByRole("button", { name: "Classificar 1 como leitura" }));
    await user.click(screen.getByRole("button", { name: "Voltar" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(api.mutateAsync).not.toHaveBeenCalled();
  });

  it("rules on every version in use", () => {
    const [sent] = batchFor([ruled("jira.create", "write", { alsoOffered: ["sha:other"] })], { effect: "write", untrusted: true }, platform);
    expect(sent?.alsoJudged).toEqual(["sha:other"]);
  });
});

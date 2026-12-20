import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Tool } from "@/features/admin/api";
import { BulkClassifyDialog } from "@/features/admin/bulk-classify-dialog";
import { suggestionBatch } from "@/features/admin/bulk-classify-model";

/*
Accepting a server's own word in bulk (NT-024). A wrong `read` runs a write
without approval and a wrong `write` turns a call denied by default into one a
person can approve, so every batch that carries the server's word lists it and
waits — first classification included, which the loosening check never sees.
*/

const api = vi.hoisted(() => ({ mutateAsync: vi.fn() }));

vi.mock("@/features/admin/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/features/admin/api")>();
  return { ...actual, useClassifyTools: () => ({ mutateAsync: api.mutateAsync, isPending: false }) };
});

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const waiting = (toolId: string, over: Partial<Tool>): Tool => ({
  toolId, server: "acme", effect: "unknown", untrusted: true, digest: `sha:${toolId}`, ...over,
});
const said = (effect: "read" | "write" | "destructive", hint: "readOnly" | "notDestructive" | "destructive") =>
  ({ serverSuggested: { effect, untrusted: true, hint } });

const lookup = waiting("acme.lookup", said("read", "readOnly"));
const update = waiting("acme.update", said("write", "notDestructive"));
const wipe = waiting("acme.wipe", said("destructive", "destructive"));
const known = waiting("github.merge", { suggested: { effect: "destructive", why: "Merges." } });
const platform = () => "platform" as const;

async function acceptAll(tools: Tool[]) {
  const user = userEvent.setup();
  render(<BulkClassifyDialog open onClose={vi.fn()} tools={tools} offerOf={platform} />);
  await user.click(screen.getByRole("checkbox", { name: /selecionar todas as mostradas/i }));
  await user.click(screen.getByRole("button", { name: /Aceitar as sugestões/ }));
  return user;
}

describe("a batch carrying a server's own word", () => {
  beforeEach(() => {
    api.mutateAsync.mockReset();
    api.mutateAsync.mockResolvedValue(undefined);
  });

  it("accepts it as untrusted and with no undo", () => {
    const batch = suggestionBatch([lookup], platform);
    expect(batch).toEqual([expect.objectContaining({ toolId: "acme.lookup", effect: "read", untrusted: true })]);
    expect(batch[0]?.compensatedBy).toBeUndefined();
  });

  it("is not sent until the person confirms, even when nothing was classified before", async () => {
    const user = await acceptAll([lookup, update, wipe]);
    const confirm = await screen.findByRole("alertdialog");
    expect(api.mutateAsync).not.toHaveBeenCalled();
    expect(within(confirm).getByText(/palavra do próprio servidor/)).toBeInTheDocument();
    await user.click(within(confirm).getByRole("button", { name: "Classificar pela palavra do servidor" }));
    expect(api.mutateAsync).toHaveBeenCalledOnce();
  });

  it("singles out the tools it would let through without a block", async () => {
    await acceptAll([lookup, update, wipe]);
    const confirm = await screen.findByRole("alertdialog");
    const row = (id: string) => within(confirm).getByText(id).closest("li") as HTMLElement;
    expect(within(row("acme.lookup")).getByText("passa sem bloqueio")).toBeInTheDocument();
    expect(within(row("acme.update")).getByText("passa sem bloqueio")).toBeInTheDocument();
    expect(within(row("acme.wipe")).queryByText("passa sem bloqueio")).toBeNull();
  });

  it("asks nothing for the platform's own suggestions", async () => {
    await acceptAll([known]);
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(api.mutateAsync).toHaveBeenCalledOnce();
  });

  it("says in the list whose word each suggestion is", () => {
    render(<BulkClassifyDialog open onClose={vi.fn()} tools={[lookup]} offerOf={platform} />);
    expect(screen.getByText(/O servidor diz que é somente leitura/)).toBeInTheDocument();
  });

  it("asks about the loosening first, then about the server's word, then sends", async () => {
    const ruledWrite = waiting("acme.lookup", {
      ...said("read", "readOnly"), stale: true,
      rulings: [{ level: "platform", scope: { company: "*", area: "" }, effect: "write", untrusted: true, inForce: true }],
    });
    const user = await acceptAll([ruledWrite]);
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Afrouxar e classificar" }));
    const second = await screen.findByRole("alertdialog");
    expect(within(second).getByText(/palavra do próprio servidor/)).toBeInTheDocument();
    expect(api.mutateAsync).not.toHaveBeenCalled();
    await user.click(within(second).getByRole("button", { name: "Classificar pela palavra do servidor" }));
    expect(api.mutateAsync).toHaveBeenCalledOnce();
  });
});

describe("a catalogue refreshed during confirmation", () => {
  beforeEach(() => {
    api.mutateAsync.mockReset();
    api.mutateAsync.mockResolvedValue(undefined);
  });

  // The refreshed row can omit the hints while keeping the same digest,
  // for instance when a worker on the older release publishes it.
  async function refreshAfterAccepting(first: Tool, rest: Tool[] = []) {
    const user = userEvent.setup();
    const show = (row: Tool) => (
      <BulkClassifyDialog open onClose={vi.fn()} tools={[row, ...rest]} offerOf={platform} />
    );
    const { rerender } = render(show(first));
    await user.click(screen.getByRole("checkbox", { name: /selecionar todas as mostradas/i }));
    await user.click(screen.getByRole("button", { name: /Aceitar as sugestões/ }));
    await screen.findByRole("alertdialog");
    rerender(show({ ...first, serverSuggested: undefined }));
    return user;
  }

  it("does not send the server's read on confirmation of the loosening alone", async () => {
    const user = await refreshAfterAccepting({
      ...lookup, stale: true,
      rulings: [{ level: "platform", scope: { company: "*", area: "" }, effect: "write", untrusted: true, inForce: true }],
    });
    const loosen = screen.queryByRole("button", { name: "Afrouxar e classificar" });
    if (loosen) await user.click(loosen);
    expect(api.mutateAsync).not.toHaveBeenCalled();
  });

  it("lists and sends the batch as it was when accepted, even after a hint disappears", async () => {
    const user = await refreshAfterAccepting(lookup, [update]);
    const dialog = screen.getByRole("alertdialog");
    expect(within(dialog).getByText(lookup.toolId)).toBeInTheDocument();
    expect(within(dialog).getByText(update.toolId)).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Classificar pela palavra do servidor" }));
    const sent = api.mutateAsync.mock.calls[0]?.[0] ?? [];
    expect(sent.map((ruling: { toolId: string }) => ruling.toolId)).toEqual([lookup.toolId, update.toolId]);
  });
});

it("shows the suggestion a ruled tool still contributes to an accept-suggestions batch", async () => {
  const user = userEvent.setup();
  const tool: Tool = {
    ...lookup, effect: "write",
    rulings: [{ level: "platform", scope: { company: "*", area: "" }, effect: "write", untrusted: true, inForce: true }],
  };
  render(<BulkClassifyDialog open onClose={vi.fn()} tools={[tool]} offerOf={platform} />);
  await user.click(screen.getByRole("switch", { name: "Só as que aguardam classificação" }));
  await user.click(screen.getByRole("checkbox", { name: /selecionar todas as mostradas/i }));
  expect(screen.getByRole("button", { name: /Aceitar as sugestões/ })).toBeEnabled();
  expect(screen.queryByText(/O servidor diz que é somente leitura/)).toBeInTheDocument();
});

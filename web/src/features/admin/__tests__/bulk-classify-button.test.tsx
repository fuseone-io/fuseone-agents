import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import type { Tool } from "@/features/admin/api";
import { BulkClassifyButton } from "@/features/admin/bulk-classify-button";

vi.mock("@/features/admin/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/features/admin/api")>();
  return { ...actual, useClassifyTools: () => ({ mutateAsync: vi.fn(), isPending: false }) };
});

const tools: Tool[] = [
  { toolId: "dpg.get_table", server: "dpg", effect: "unknown", untrusted: false },
  { toolId: "dpg.drop_table", server: "dpg", effect: "unknown", untrusted: false },
];

// Only the tools the caller may rule on reach the bulk classification, and
// with none the door is not shown at all.
describe("the bulk classification's door", () => {
  it("opens on the tools the caller may rule on", async () => {
    const user = userEvent.setup();
    render(<BulkClassifyButton tools={tools} offerOf={(tool) => (tool.toolId === "dpg.get_table" ? "owner" : null)} />);
    await user.click(screen.getByRole("button", { name: "Classificar em massa" }));
    expect(screen.getByText("dpg.get_table")).toBeInTheDocument();
    expect(screen.queryByText("dpg.drop_table")).not.toBeInTheDocument();
  });

  it("is not shown when the caller may rule on none", () => {
    render(<BulkClassifyButton tools={tools} offerOf={() => null} />);
    expect(screen.queryByRole("button", { name: "Classificar em massa" })).not.toBeInTheDocument();
  });
});

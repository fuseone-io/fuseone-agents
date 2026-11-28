import { describe, expect, it } from "vitest";
import type { Tool } from "@/features/admin/api";
import { batchFor, matching, suggestionBatch } from "@/features/admin/bulk-classify-model";

/*
What a bulk classification picks and sends. A name filter, with * standing
for anything, picks tools the way people name them (get_*, *_delete); waiting
picks the ones the Gate refuses today. What is sent is one ruling per tool, at
the level each may be ruled at, about the definition the screen showed.
*/

function tool(toolId: string, overrides: Partial<Tool> = {}): Tool {
  return { toolId, server: "dpg", effect: "unknown", untrusted: false, digest: `sha:${toolId}`, ...overrides };
}

const tools = [
  tool("dpg.get_table"),
  tool("dpg.list_tables"),
  tool("dpg.delete_table"),
  tool("dpg.get_owner", { effect: "read" }),
  tool("dpg.drop_cache", { effect: "write", stale: true }),
];

describe("which tools a filter picks", () => {
  it.each([
    ["get_*", false, ["dpg.get_table", "dpg.get_owner"]],
    ["*_table", false, ["dpg.get_table", "dpg.delete_table"]],
    ["TABLE", false, ["dpg.get_table", "dpg.list_tables", "dpg.delete_table"]],
    ["", true, ["dpg.get_table", "dpg.list_tables", "dpg.delete_table", "dpg.drop_cache"]],
    ["get_*", true, ["dpg.get_table"]],
  ])("%j, waiting only %s", (query, waitingOnly, want) => {
    expect(matching(tools, { query, waitingOnly }).map((t) => t.toolId)).toEqual(want);
  });

  // The server's prefix is not part of the name people filter by.
  it("matches the name the server gave, not the server's prefix", () => {
    expect(matching(tools, { query: "dpg*", waitingOnly: false })).toEqual([]);
  });
});

describe("what a bulk classification sends", () => {
  it("is one ruling per tool, about the definition shown, at the level each takes", () => {
    const offer = (t: Pick<Tool, "toolId">) => (t.toolId === "dpg.get_table" ? "owner" : "platform");
    expect(batchFor(tools.slice(0, 2), { effect: "read", untrusted: true }, offer)).toEqual([
      { toolId: "dpg.get_table", effect: "read", untrusted: true, digest: "sha:dpg.get_table", level: "owner" },
      { toolId: "dpg.list_tables", effect: "read", untrusted: true, digest: "sha:dpg.list_tables" },
    ]);
  });

  // As the single ruling reads a suggestion: what it leaves unsaid about the
  // output is the safe answer, untrusted, and the undo it names is kept.
  it("accepts each tool's own suggestion whole, and leaves out a tool with none", () => {
    const suggested = [
      tool("dpg.get_table", { suggested: { effect: "read", untrusted: false, why: "reads" } }),
      tool("dpg.create_issue", { suggested: { effect: "write", compensatedBy: "dpg.update_issue", why: "opens one" } }),
      tool("dpg.list_tables"),
    ];
    expect(suggestionBatch(suggested, () => "platform")).toEqual([
      { toolId: "dpg.get_table", effect: "read", untrusted: false, digest: "sha:dpg.get_table" },
      { toolId: "dpg.create_issue", effect: "write", untrusted: true, compensatedBy: "dpg.update_issue", digest: "sha:dpg.create_issue" },
    ]);
  });
});

import type { Tool, WithheldTool } from "@/features/admin/api";

export function waitingFor(tools: Tool[]): Tool[] {
  return tools.filter(
    (tool) => tool.effect === "unknown" || tool.stale === true,
  );
}

/**
 * The queue ordered by how many runs each tool was withheld from, most first
 * (NT-023), keeping the catalogue's order among equals. Without counts the
 * order is the catalogue's.
 */
export function byWithheld(
  tools: Tool[],
  withheld: Map<string, WithheldTool>,
): Tool[] {
  const runs = (tool: Tool) => withheld.get(tool.toolId)?.runs ?? 0;
  return [...tools].sort((a, b) => runs(b) - runs(a));
}

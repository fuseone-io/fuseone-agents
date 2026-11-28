import type { components } from "@/lib/api/schema.gen";
import type { Effect, Tool } from "@/features/admin/api";
import type { RulingOffer } from "@/features/admin/classify-offer";
import { waitingFor } from "@/features/admin/waiting-tools";

export type BatchRuling = components["schemas"]["BatchRuling"];

/** What picks tools for a bulk classification. */
export type BulkFilter = { query: string; waitingOnly: boolean };

/**
 * The tools a filter picks, in the order given.
 *
 * The query matches the name the server gave the tool, case aside, with `*`
 * standing for anything: `get_*`, `*_delete`. Without a `*` it matches
 * anywhere in the name. Waiting only keeps the tools the Gate refuses today,
 * unclassified or overtaken by a new definition.
 */
export function matching(tools: Tool[], filter: BulkFilter): Tool[] {
  const pool = filter.waitingOnly ? waitingFor(tools) : tools;
  const query = filter.query.trim().toLowerCase();
  if (query === "") return pool;
  const pattern = query.includes("*")
    ? new RegExp(`^${query.split("*").map(escape).join(".*")}$`)
    : null;
  return pool.filter((tool) => {
    const name = serverName(tool).toLowerCase();
    return pattern ? pattern.test(name) : name.includes(query);
  });
}

/** The ruling chosen once, for every tool picked. */
export type BulkRuling = { effect: Effect; untrusted: boolean };

/** Whose ruling a tool takes, as the console offers it (classifyOffer). */
export type OfferOf = (tool: Pick<Tool, "toolId" | "scope">) => RulingOffer | null;

/**
 * One ruling per tool, about the definition the screen showed, at the level
 * the caller may rule at: an owner's where that is all they may record, else
 * the platform's, which is what a ruling with no level is.
 */
export function batchFor(tools: Tool[], ruling: BulkRuling, offerOf: OfferOf): BatchRuling[] {
  return tools.map((tool) => one(tool, ruling, offerOf));
}

/** Each tool's own suggestion, accepted; a tool with none is left out. */
export function suggestionBatch(tools: Tool[], offerOf: OfferOf): BatchRuling[] {
  return tools.flatMap((tool) =>
    tool.suggested
      ? [one(tool, { effect: tool.suggested.effect, untrusted: tool.suggested.untrusted === true }, offerOf)]
      : [],
  );
}

function one(tool: Tool, ruling: BulkRuling, offerOf: OfferOf): BatchRuling {
  const out: BatchRuling = { toolId: tool.toolId, effect: ruling.effect, untrusted: ruling.untrusted };
  if (tool.digest) out.digest = tool.digest;
  if (offerOf(tool) === "owner") out.level = "owner";
  return out;
}

// The name the server gave: the platform's prefix is not part of it.
function serverName(tool: Pick<Tool, "toolId" | "server">) {
  const prefix = `${tool.server}.`;
  return tool.toolId.startsWith(prefix) ? tool.toolId.slice(prefix.length) : tool.toolId;
}

function escape(part: string) {
  return part.replace(/[.+?^${}()|[\]\\]/g, "\\$&");
}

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

/** The most rulings one batch holds; the API refuses more. */
export const MAX_BATCH = 200;

/**
 * The ruling chosen once, for every tool picked. No effect is the form not yet
 * answered: nothing defaults to read.
 */
export type BulkRuling = { effect: Effect | null; untrusted: boolean };

/** A bulk ruling with its effect chosen, the only kind that can be sent. */
export type ChosenRuling = { effect: Effect; untrusted: boolean; compensatedBy?: string };

/** Whose ruling a tool takes, as the console offers it (classifyOffer). */
export type OfferOf = (tool: Pick<Tool, "toolId" | "scope">) => RulingOffer | null;

/**
 * One ruling per tool, about the definition the screen showed, at the level
 * the caller may rule at: an owner's where that is all they may record, else
 * the platform's, which is what a ruling with no level is.
 */
export function batchFor(tools: Tool[], ruling: ChosenRuling, offerOf: OfferOf): BatchRuling[] {
  return tools.map((tool) => one(tool, ruling, offerOf));
}

/**
 * Each tool's own suggestion, accepted whole, as the single ruling reads one:
 * the output untrusted unless the suggestion says otherwise, and the undo it
 * names kept. A tool with none is left out.
 */
export function suggestionBatch(tools: Tool[], offerOf: OfferOf): BatchRuling[] {
  return tools.flatMap((tool) => {
    const s = tool.suggested;
    if (s) return [one(tool, { effect: s.effect, untrusted: s.untrusted ?? true, compensatedBy: s.compensatedBy }, offerOf)];
    // The server's own word (NT-024): always untrusted, never an undo.
    const word = tool.serverSuggested;
    return word ? [one(tool, { effect: word.effect, untrusted: true }, offerOf)] : [];
  });
}

/** A ruling a batch would make on a server's own word, and whether it would let calls through. */
export type ServerWorded = { toolId: string; effect: Effect; passes: boolean };

/**
 * The rulings of an accepted-suggestions batch that rest on a server's word
 * alone (NT-024). `read` and `write` are the effects the Gate lets through
 * without a block: a wrong `read` runs a write without approval, and a wrong
 * `write` makes a call denied by default one a person can approve.
 */
export function serverWorded(tools: Tool[], rulings: BatchRuling[]): ServerWorded[] {
  const byId = new Map(tools.map((tool) => [tool.toolId, tool]));
  return rulings.flatMap((ruling) => {
    const tool = byId.get(ruling.toolId);
    if (!tool || tool.suggested || !tool.serverSuggested) return [];
    const effect = ruling.effect;
    return [{ toolId: ruling.toolId, effect, passes: effect === "read" || effect === "write" }];
  });
}

function one(tool: Tool, ruling: ChosenRuling, offerOf: OfferOf): BatchRuling {
  const out: BatchRuling = { toolId: tool.toolId, effect: ruling.effect, untrusted: ruling.untrusted };
  if (ruling.compensatedBy) out.compensatedBy = ruling.compensatedBy;
  if (tool.digest) out.digest = tool.digest;
  if (tool.alsoOffered?.length) out.alsoJudged = tool.alsoOffered;
  if (offerOf(tool) === "owner") out.level = "owner";
  return out;
}

/** A tool a batch would give a weaker effect than somebody ruled. */
export type Loosened = { toolId: string; from: Effect; to: Effect };

const STRENGTH: Record<Effect, number> = { read: 0, write: 1, destructive: 2, financial: 2 };

/**
 * What a batch would loosen: read from the rulings and not from the tool's own
 * effect, which is unknown for exactly the tools a bulk ruling is made about,
 * the ones a new definition overtook.
 */
export function loosened(tools: Tool[], batch: BatchRuling[]): Loosened[] {
  const byId = new Map(tools.map((tool) => [tool.toolId, tool]));
  return batch.flatMap(({ toolId, effect: to, level = "platform" }) => {
    const rulings = byId.get(toolId)?.rulings ?? [];
    const from = (rulings.find((one) => one.level === level) ?? rulings.find((one) => one.inForce))?.effect;
    return from && STRENGTH[to] < STRENGTH[from] ? [{ toolId, from, to }] : [];
  });
}

// The name the server gave: the platform's prefix is not part of it.
function serverName(tool: Pick<Tool, "toolId" | "server">) {
  const prefix = `${tool.server}.`;
  return tool.toolId.startsWith(prefix) ? tool.toolId.slice(prefix.length) : tool.toolId;
}

function escape(part: string) {
  return part.replace(/[.+?^${}()|[\]\\]/g, "\\$&");
}

import type { TFunction } from "i18next";
import type {
  ConnectorInstance,
  ConnectorInstanceDetail,
  ConnectorInstanceInput,
} from "@/features/integrations/api";
import type { ShareableArea } from "@/features/integrations/connectors/shared-areas-api";
import type { StrandedAgent } from "@/features/integrations/mcp/move-refusal";
import { inheritedFrom } from "@/features/integrations/scope/scope-label";
import { ApiError } from "@/lib/api/client";
import { problemMessage } from "@/lib/api/problem-message";

/**
 * Why a connector instance is listed read-only: a row of another area is
 * listed only because it is shared with the caller's (NT-020); anything else
 * is inherited, as for every other integration.
 */
export function listedFrom(instance: ConnectorInstance) {
  return instance.scopeKind === "area" ? "connectors.sharedFromArea" : inheritedFrom(instance);
}

/** Whether an instance offers "areas with access": stored at an area, and not a Vault, which is never shared. */
export function sharingOffered(instance: ConnectorInstance) {
  return instance.editable && instance.scopeKind === "area" && instance.connector !== "vault";
}

/**
 * The PUT that changes only the areas: the stored detail sent back as it was
 * read, which the server answers as unchanged, with the list. No token, so
 * the stored one is kept.
 *
 * Everything but the fields that only describe the stored row is copied, so a
 * connector added later travels without anyone remembering to list it here.
 */
export function sharedAreasBody(
  detail: ConnectorInstanceDetail,
  sharedWith: string[],
  strand: boolean,
): ConnectorInstanceInput {
  const stored: ConnectorInstanceInput = { ...detail };
  for (const key of rowOnly) delete (stored as Record<string, unknown>)[key];
  return { ...stored, sharedWith, ...(strand ? { strand: true } : {}) };
}

/** Fields of a detail that describe the stored row and are no part of a write. */
const rowOnly = ["name", "hasToken", "updatedBy", "updatedAt"] as const;

/** What the choice offers: the registered siblings, then any stored area no longer among them, by id. */
export function areaChoices(offered: ShareableArea[], stored: string[]): ShareableArea[] {
  const known = new Set(offered.map((a) => a.area));
  return [...offered, ...stored.filter((area) => !known.has(area)).map((area) => ({ area }))];
}

/** Writes the areas the form chose; a refusal is thrown, to be read by shareRefusal. */
export type SharedAreasSaver = (values: { sharedWith: string[]; strand: boolean }) => Promise<void>;

/** What a refused write says: the agents it would strand, or one message. */
export function shareRefusal(
  problem: unknown,
  t: TFunction,
): { stranded: StrandedAgent[] } | { message: string } {
  if (problem instanceof ApiError) {
    const body = problem.problem as
      | { type?: string; agents?: StrandedAgent[]; attempts?: number }
      | undefined;
    if (body?.type === "fuseone:move-strands-agents") return { stranded: body.agents ?? [] };
    if (body?.type === "fuseone:unsettled-attempts") {
      return { message: t("connectors.shared.unsettled", { count: body.attempts ?? 0 }) };
    }
    if (problem.status === 412) return { message: t("connectors.shared.stale") };
  }
  return { message: problemMessage(problem, t) };
}

import type { TFunction } from "i18next";
import type { ConnectorScopeKind } from "@/features/integrations/api";
import type { StrandedAgent } from "@/features/integrations/mcp/move-refusal";
import { ApiError } from "@/lib/api/client";
import { problemMessage } from "@/lib/api/problem-message";

export type ConnectorMoveTarget = { scopeKind: ConnectorScopeKind; company?: string; area?: string };

const INSTALLATION = "*";

/** The target a company and area choice names: the installation, a company, or one of its areas. */
export function moveTarget(choice: { company: string; area: string }): ConnectorMoveTarget {
  if (choice.company === INSTALLATION) return { scopeKind: "installation" };
  if (choice.area === "") return { scopeKind: "company", company: choice.company };
  return { scopeKind: "area", company: choice.company, area: choice.area };
}

/** Where a choice reads on screen. */
export function targetPath(choice: { company: string; area: string }, t: TFunction) {
  if (choice.company === INSTALLATION) return t("connectors.scope.installation");
  return choice.area ? `${choice.company}/${choice.area}` : choice.company;
}

/** What a refused move says: the agents it would strand, to decide on, or one message. */
export function connectorMoveRefusal(
  problem: unknown,
  t: TFunction,
): { stranded: StrandedAgent[] } | { message: string } {
  if (problem instanceof ApiError) {
    const body = problem.problem as
      | { type?: string; agents?: StrandedAgent[]; attempts?: number }
      | undefined;
    if (body?.type === "fuseone:move-strands-agents") return { stranded: body.agents ?? [] };
    if (body?.type === "fuseone:unsettled-attempts") {
      return { message: t("connectors.move.unsettled", { count: body.attempts ?? 0 }) };
    }
    if (problem.status === 412) return { message: t("connectors.move.stale") };
  }
  return { message: problemMessage(problem, t) };
}

import { useTranslation } from "react-i18next";
import type { WithheldTool } from "@/features/admin/api";

/**
 * How many runs a waiting tool was withheld from, and whose (NT-023).
 *
 * Nothing when it was withheld from none: a tool nobody's agent asked for is
 * still work, but not urgent work, and an empty count says so by its absence.
 * The wording is "withheld from", never "needed by": planning held the tool
 * back from those runs, and whether each one would have used it is not known.
 */
export function WithheldLine({ withheld }: { withheld?: WithheldTool }) {
  const { t } = useTranslation();
  if (!withheld || typeof withheld.runs !== "number" || withheld.runs <= 0) {
    return null;
  }
  const more = withheld.agentCount - withheld.agents.length;
  const agents =
    withheld.agents.join(", ") + (more > 0 ? ` +${more}` : "");
  return (
    <div className="truncate text-xs text-warning">
      {t("admin.withheldRuns", { count: withheld.runs })}
      {agents && ` · ${agents}`}
    </div>
  );
}

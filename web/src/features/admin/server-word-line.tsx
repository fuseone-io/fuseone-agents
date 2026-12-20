import { useTranslation } from "react-i18next";
import { TriangleAlert } from "lucide-react";
import type { Tool } from "@/features/admin/api";

/**
 * A disagreement is always visible. The bulk list also shows every server
 * suggestion the batch can accept. In the dialog, RulingSuggestions handles
 * suggestions because it knows which definitions the comparison found.
 */
export function ServerWordLine({
  tool,
  showSuggestion = tool.effect === "unknown" || tool.stale === true,
}: {
  tool: Tool;
  showSuggestion?: boolean;
}) {
  const { t } = useTranslation();
  if (tool.serverDisagrees) {
    return (
      <span className="flex items-center gap-1 text-xs font-normal text-warning">
        <TriangleAlert className="size-3 shrink-0" aria-hidden />
        {t("admin.serverDisagrees", { hint: t(`admin.serverHint.${tool.serverDisagrees.hint}`) })}
      </span>
    );
  }
  if (!showSuggestion || tool.suggested || !tool.serverSuggested) return null;
  return (
    <span className="block text-xs font-normal text-muted-foreground">
      {t("mcp.serverSays", { hint: t(`admin.serverHint.${tool.serverSuggested.hint}`) })}
    </span>
  );
}

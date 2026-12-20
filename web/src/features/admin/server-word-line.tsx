import { useTranslation } from "react-i18next";
import { TriangleAlert } from "lucide-react";
import type { Tool } from "@/features/admin/api";

/**
 * What a tool's own server says about it, in one line (NT-024). On a ruled
 * tool, only when it now says something stricter than the ruling: a note for
 * whoever reviews it, which changes nothing. On a tool still waiting, what it
 * says, unless the platform's own suggestion is there.
 */
export function ServerWordLine({ tool }: { tool: Tool }) {
  const { t } = useTranslation();
  if (tool.serverDisagrees) {
    return (
      <span className="flex items-center gap-1 text-xs font-normal text-warning">
        <TriangleAlert className="size-3 shrink-0" aria-hidden />
        {t("admin.serverDisagrees", { hint: t(`admin.serverHint.${tool.serverDisagrees.hint}`) })}
      </span>
    );
  }
  const waiting = tool.effect === "unknown" || tool.stale === true;
  if (!waiting || tool.suggested || !tool.serverSuggested) return null;
  return (
    <span className="block text-xs font-normal text-muted-foreground">
      {t("mcp.serverSays", { hint: t(`admin.serverHint.${tool.serverSuggested.hint}`) })}
    </span>
  );
}

import { useTranslation } from "react-i18next";
import { TriangleAlert } from "lucide-react";
import type { Tool } from "@/features/admin/api";
import { SuggestedRuling } from "@/features/admin/suggested-ruling";
import { ServerSuggestedRuling } from "@/features/admin/server-suggested-ruling";

/**
 * The suggestion the dialog can offer: the platform's when it has one, else
 * the server's own word (NT-024) — and that one only while a single version
 * of the tool is in view. With another version on offer the server's word
 * may describe the one not shown, and a ruling judges them all. An effect
 * chosen before another version appeared was cleared: the dialog says so, in
 * place of any suggestion, until the person chooses again.
 */
export function RulingSuggestions({
  tool,
  otherVersions,
  withdrawn,
  onPlatform,
  onServer,
}: {
  tool: Tool;
  otherVersions: number;
  withdrawn: boolean;
  onPlatform: () => void;
  onServer: () => void;
}) {
  const { t } = useTranslation();
  if (withdrawn) {
    return (
      <p role="alert" className="flex items-start gap-2 text-xs text-warning">
        <TriangleAlert className="mt-0.5 size-3.5 shrink-0" aria-hidden />
        {t("admin.otherVersionAppeared")}
      </p>
    );
  }
  if (tool.suggested) return <SuggestedRuling suggested={tool.suggested} onAccept={onPlatform} />;
  if (!tool.serverSuggested || otherVersions > 0) return null;
  return <ServerSuggestedRuling suggested={tool.serverSuggested} onAccept={onServer} />;
}

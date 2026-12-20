import { useTranslation } from "react-i18next";
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Mono } from "@/components/shared/mono";
import { EffectBadge } from "@/features/admin/effect-badge";
import type { Tool } from "@/features/admin/api";

/**
 * The tools a bulk classification may pick, each with a box, and one box for
 * every tool shown. What a tool is now, and what is suggested for it, sit
 * beside its name so nobody picks blind.
 */
export function BulkToolList({
  tools,
  picked,
  onPick,
}: {
  tools: Tool[];
  picked: Set<string>;
  onPick: (next: Set<string>) => void;
}) {
  const { t } = useTranslation();
  const all = tools.length > 0 && tools.every((tool) => picked.has(tool.toolId));

  function toggle(toolId: string, on: boolean) {
    const next = new Set(picked);
    if (on) next.add(toolId);
    else next.delete(toolId);
    onPick(next);
  }

  if (tools.length === 0) {
    return <p className="text-xs text-muted-foreground">{t("admin.bulk.none")}</p>;
  }
  return (
    <div className="space-y-2">
      <div className="flex items-center gap-2">
        <Checkbox
          id="bulk-all"
          checked={all}
          onCheckedChange={(on) => onPick(on === true ? new Set(tools.map((tool) => tool.toolId)) : new Set())}
        />
        <Label htmlFor="bulk-all">{t("admin.bulk.selectShown", { count: tools.length })}</Label>
      </div>
      <ScrollArea className="h-72 rounded-lg border">
        <ul aria-label={t("admin.bulk.tools")} className="divide-y">
          {tools.map((tool) => (
            <li key={tool.toolId} className="flex items-start gap-2 px-3 py-2">
              <Checkbox
                id={`bulk-${tool.toolId}`}
                className="mt-0.5"
                checked={picked.has(tool.toolId)}
                onCheckedChange={(on) => toggle(tool.toolId, on === true)}
              />
              <Label htmlFor={`bulk-${tool.toolId}`} className="min-w-0 flex-1 flex-col items-start gap-0.5">
                <Mono className="block truncate">{tool.toolId}</Mono>
                {tool.suggested && (
                  <span className="text-xs font-normal text-muted-foreground">
                    {t("mcp.suggests", { effect: t(`effect.${tool.suggested.effect}`) })} · {tool.suggested.why}
                  </span>
                )}
                {!tool.suggested && tool.serverSuggested && (
                  <span className="text-xs font-normal text-muted-foreground">
                    {t("mcp.serverSays", { hint: t(`admin.serverHint.${tool.serverSuggested.hint}`) })}
                  </span>
                )}
              </Label>
              <EffectBadge effect={tool.effect} stale={tool.stale} />
            </li>
          ))}
        </ul>
      </ScrollArea>
    </div>
  );
}

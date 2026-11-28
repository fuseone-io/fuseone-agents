import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import type { Effect } from "@/features/admin/api";
import { MAX_BATCH, type BulkRuling } from "@/features/admin/bulk-classify-model";

const EFFECTS: Effect[] = ["read", "write", "destructive", "financial"];

/**
 * What the picked tools are said to do, chosen once, and the two ways to say
 * it: the same effect for all, or each tool's own suggestion. Each button says
 * how many tools it rules on, and as what, before it is pressed.
 */
export function BulkActions({
  ruling,
  onRuling,
  counts,
  pending,
  actions,
}: {
  ruling: BulkRuling;
  onRuling: (next: BulkRuling) => void;
  /** How many tools are picked, and how many of those carry a suggestion. */
  counts: { picked: number; suggested: number };
  pending: boolean;
  actions: { apply: () => void; acceptSuggestions: () => void };
}) {
  const { t } = useTranslation();
  const { picked, suggested } = counts;
  const tooMany = picked > MAX_BATCH;
  return (
    <div className="space-y-2">
      {tooMany && <p className="text-xs text-danger">{t("admin.bulk.tooMany", { max: MAX_BATCH })}</p>}
      <div className="flex flex-wrap items-end gap-3">
        <div className="space-y-1">
          <Label htmlFor="bulk-effect">{t("admin.effect")}</Label>
          <Select value={ruling.effect ?? ""} onValueChange={(effect) => onRuling({ ...ruling, effect: effect as Effect })}>
            <SelectTrigger id="bulk-effect" className="w-44">
              <SelectValue placeholder={t("admin.bulk.chooseEffect")} />
            </SelectTrigger>
            <SelectContent>
              {EFFECTS.map((effect) => (
                <SelectItem key={effect} value={effect}>{t(`effect.${effect}`)}</SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className="flex items-center gap-2 pb-2">
          <Switch id="bulk-untrusted" checked={ruling.untrusted}
            onCheckedChange={(untrusted) => onRuling({ ...ruling, untrusted })} />
          <Label htmlFor="bulk-untrusted">{t("admin.untrusted")}</Label>
        </div>
        <div className="ml-auto flex flex-wrap gap-2">
          <Button type="button" variant="outline" disabled={pending || tooMany || suggested === 0} onClick={actions.acceptSuggestions}>
            {t("admin.bulk.acceptSuggestions", { count: suggested })}
          </Button>
          <Button type="button" disabled={pending || tooMany || picked === 0 || ruling.effect === null} onClick={actions.apply}>
            {ruling.effect === null
              ? t("admin.bulk.chooseEffect")
              : t("admin.bulk.apply", { count: picked, effect: t(`effect.${ruling.effect}`) })}
          </Button>
        </div>
      </div>
    </div>
  );
}

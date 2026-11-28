import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import type { Effect } from "@/features/admin/api";
import type { BulkRuling } from "@/features/admin/bulk-classify-model";

const EFFECTS: Effect[] = ["read", "write", "destructive", "financial"];

/**
 * What the picked tools are said to do, chosen once, and the two ways to say
 * it: the same effect for all, or each tool's own suggestion. Each button says
 * how many tools it rules on, and as what, before it is pressed.
 */
export function BulkActions({
  ruling,
  onRuling,
  picked,
  suggested,
  pending,
  onApply,
  onAcceptSuggestions,
}: {
  ruling: BulkRuling;
  onRuling: (next: BulkRuling) => void;
  picked: number;
  suggested: number;
  pending: boolean;
  onApply: () => void;
  onAcceptSuggestions: () => void;
}) {
  const { t } = useTranslation();
  return (
    <div className="flex flex-wrap items-end gap-3">
      <div className="space-y-1">
        <Label htmlFor="bulk-effect">{t("admin.effect")}</Label>
        <Select value={ruling.effect} onValueChange={(effect) => onRuling({ ...ruling, effect: effect as Effect })}>
          <SelectTrigger id="bulk-effect" className="w-44">
            <SelectValue />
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
        <Button type="button" variant="outline" disabled={pending || suggested === 0} onClick={onAcceptSuggestions}>
          {t("admin.bulk.acceptSuggestions", { count: suggested })}
        </Button>
        <Button type="button" disabled={pending || picked === 0} onClick={onApply}>
          {t("admin.bulk.apply", { count: picked, effect: t(`effect.${ruling.effect}`) })}
        </Button>
      </div>
    </div>
  );
}

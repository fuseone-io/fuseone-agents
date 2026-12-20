import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import type { Effect } from "@/features/admin/api";
import type { Ruling } from "@/features/admin/classify-fields";

/** The four things a tool can do to the world, most restrictive last. */
const EFFECTS: Effect[] = ["read", "write", "destructive", "financial"];

/** What the tool does to the world: the answer every ruling gives. */
export function EffectField({
  ruling,
  onChange,
}: {
  ruling: Ruling;
  /** `chosen` when the person picked the effect, even the one already shown. */
  onChange: (ruling: Ruling, chosen?: boolean) => void;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const reselecting = useRef(false);

  // Radix skips onValueChange for the current value. Count the activation
  // only when Radix closes the menu in the same event. During a search,
  // for example, Space extends the search and Escape can follow it.
  const activating = (effect: Effect) => {
    if (effect !== ruling.effect) return;
    reselecting.current = true;
    queueMicrotask(() => {
      reselecting.current = false;
    });
  };

  const changeOpen = (next: boolean) => {
    if (!next && reselecting.current) onChange(ruling, true);
    reselecting.current = false;
    setOpen(next);
  };

  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor="effect">{t("admin.whatItDoes")}</Label>
      <Select
        open={open}
        onOpenChange={changeOpen}
        value={ruling.effect}
        onValueChange={(v) => onChange({ ...ruling, effect: v as Effect })}
      >
        <SelectTrigger id="effect">
          {/* A real placeholder, so an unchosen effect looks unchosen. */}
          <SelectValue placeholder={t("admin.chooseAnEffect")} />
        </SelectTrigger>
        <SelectContent>
          {EFFECTS.map((effect) => (
            <SelectItem
              key={effect}
              value={effect}
              onPointerUp={() => activating(effect)}
              onClick={() => activating(effect)}
              onKeyDown={(event) => {
                if (event.key === "Enter" || event.key === " ") activating(effect);
              }}
            >
              {t(`effect.${effect}`)} — {t(`admin.effectHint.${effect}`)}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  );
}

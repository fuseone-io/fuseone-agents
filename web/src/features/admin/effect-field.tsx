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
  // Radix reports no change when the selected item is picked again, yet
  // picking it is a choice: the form must know, or an effect it started with
  // passes for one the person made over versions they had not seen (NT-024).
  // Leaving the menu with Escape picks nothing, and says nothing.
  const pickedAgain = (effect: Effect) => effect === ruling.effect && onChange(ruling, true);

  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor="effect">{t("admin.whatItDoes")}</Label>
      <Select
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
              onPointerUp={() => pickedAgain(effect)}
              onKeyDown={(event) => {
                if (event.key === "Enter" || event.key === " ") pickedAgain(effect);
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

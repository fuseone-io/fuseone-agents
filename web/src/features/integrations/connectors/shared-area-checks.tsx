import { useFormContext } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { Checkbox } from "@/components/ui/checkbox";
import { FormControl, FormField, FormItem, FormLabel } from "@/components/ui/form";
import type { ShareableArea } from "@/features/integrations/connectors/shared-areas-api";
import { areaChoices } from "@/features/integrations/connectors/shared-areas-model";
import type { SharedAreasValues } from "@/features/integrations/connectors/shared-areas-form";

/** One checkbox per area the instance may be shared with, plus any stored one no longer registered. */
export function SharedAreaChecks({
  offered,
  stored,
  onChanged,
}: {
  offered: ShareableArea[];
  stored: string[];
  onChanged: () => void;
}) {
  const { t } = useTranslation();
  const form = useFormContext<SharedAreasValues>();
  const choices = areaChoices(offered, stored);
  if (choices.length === 0) {
    return <p className="text-sm text-muted-foreground">{t("connectors.shared.noAreas")}</p>;
  }
  return (
    <FormField
      control={form.control}
      name="sharedWith"
      render={({ field }) => (
        <div className="grid gap-2">
          {choices.map((choice) => (
            <FormItem key={choice.area} className="flex items-center gap-2">
              <FormControl>
                <Checkbox
                  checked={field.value.includes(choice.area)}
                  onCheckedChange={(on) => {
                    onChanged();
                    field.onChange(
                      on === true
                        ? [...field.value, choice.area]
                        : field.value.filter((area) => area !== choice.area),
                    );
                  }}
                />
              </FormControl>
              <FormLabel className="font-normal">
                <span className="font-mono">{choice.area}</span>
                {choice.label && choice.label !== choice.area ? ` · ${choice.label}` : ""}
              </FormLabel>
            </FormItem>
          ))}
        </div>
      )}
    />
  );
}

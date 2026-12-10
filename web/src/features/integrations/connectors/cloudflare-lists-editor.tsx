import { Plus } from "lucide-react";
import { useFieldArray, useFormContext } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import type { CloudflareInstanceValues } from "@/features/integrations/connectors/cloudflare-instance-model";
import { CloudflareListRow } from "@/features/integrations/connectors/cloudflare-list-row";
import { maxCloudflareLists } from "@/features/integrations/connectors/cloudflare-lists-model";

/**
 * The lists of the account the instance reads besides its block list, and
 * writes when their role is allow. A new row starts as a reference list: it
 * only reads until somebody decides it should be written.
 */
export function CloudflareListsEditor() {
  const { t } = useTranslation();
  const { control, formState } = useFormContext<CloudflareInstanceValues>();
  const rows = useFieldArray({ control, name: "lists" });
  // The array's own refusal, past sixteen, has no row to sit beside.
  const tooMany = formState.errors.lists?.message ?? formState.errors.lists?.root?.message;
  return (
    <section className="grid gap-2">
      <div className="flex items-center justify-between gap-3">
        <div>
          <h5 className="text-sm font-medium">{t("connectors.cloudflareLists")}</h5>
          <p className="text-xs text-muted-foreground">{t("connectors.cloudflareListsHint")}</p>
        </div>
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={rows.fields.length >= maxCloudflareLists}
          onClick={() =>
            rows.append({ name: "", listId: "", role: "reference", minPrefixV4: 0, minPrefixV6: 0 })
          }
        >
          <Plus className="size-4" aria-hidden />
          {t("connectors.cloudflareAddList")}
        </Button>
      </div>
      {tooMany && (
        <p role="alert" className="text-sm text-destructive">
          {t(tooMany)}
        </p>
      )}
      {rows.fields.map((row, index) => (
        <CloudflareListRow key={row.id} index={index} onRemove={() => rows.remove(index)} />
      ))}
    </section>
  );
}

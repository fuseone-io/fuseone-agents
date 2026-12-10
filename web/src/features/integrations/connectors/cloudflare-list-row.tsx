import { Trash2 } from "lucide-react";
import { useFormContext, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from "@/components/ui/form";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import type { CloudflareInstanceValues } from "@/features/integrations/connectors/cloudflare-instance-model";

type RowField = "name" | "listId" | "minPrefixV4" | "minPrefixV6";

/** One extra list: how tools name it, its id, its role, and for an allow list
 * the narrowest range a partner may be given. */
export function CloudflareListRow({ index, onRemove }: { index: number; onRemove: () => void }) {
  const { t } = useTranslation();
  const { control } = useFormContext<CloudflareInstanceValues>();
  const role = useWatch({ control, name: `lists.${index}.role` });
  const number = index + 1;
  return (
    <div className="grid gap-2 rounded-lg border p-3">
      <div className="grid items-start gap-2 sm:grid-cols-[1fr_1fr_auto]">
        <RowText index={index} field="name" label={t("connectors.cloudflareListName", { number })} />
        <RowText index={index} field="listId" label={t("connectors.cloudflareListIdOf", { number })} />
        <Button
          type="button"
          size="icon"
          variant="ghost"
          className="sm:mt-6"
          onClick={onRemove}
          aria-label={t("connectors.cloudflareRemoveList", { number })}
        >
          <Trash2 className="size-4" aria-hidden />
        </Button>
      </div>
      <div className="grid items-start gap-2 sm:grid-cols-3">
        <FormField
          control={control}
          name={`lists.${index}.role`}
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t("connectors.cloudflareListRole", { number })}</FormLabel>
              <Select value={field.value} onValueChange={(next) => next && field.onChange(next)}>
                <FormControl>
                  <SelectTrigger className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                </FormControl>
                <SelectContent>
                  <SelectItem value="reference">{t("connectors.cloudflareRoleReference")}</SelectItem>
                  <SelectItem value="allow">{t("connectors.cloudflareRoleAllow")}</SelectItem>
                </SelectContent>
              </Select>
            </FormItem>
          )}
        />
        {role === "allow" && (
          <>
            <RowText index={index} field="minPrefixV4" number label={t("connectors.cloudflareListMinV4", { number })} />
            <RowText index={index} field="minPrefixV6" number label={t("connectors.cloudflareListMinV6", { number })} />
            <p className="text-xs text-muted-foreground sm:col-span-3">{t("connectors.cloudflareListPrefixHint")}</p>
          </>
        )}
      </div>
    </div>
  );
}

function RowText({ index, field: name, label, number = false }: { index: number; field: RowField; label: string; number?: boolean }) {
  const { control } = useFormContext<CloudflareInstanceValues>();
  return (
    <FormField
      control={control}
      name={`lists.${index}.${name}`}
      render={({ field }) => (
        <FormItem>
          <FormLabel>{label}</FormLabel>
          <FormControl>
            <Input {...field} value={number && field.value === 0 ? "" : field.value} type={number ? "number" : "text"} min={number ? 0 : undefined} autoComplete="off" className="font-mono" />
          </FormControl>
          <FormMessage />
        </FormItem>
      )}
    />
  );
}

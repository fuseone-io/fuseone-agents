import { useFormContext } from "react-hook-form";
import { useTranslation } from "react-i18next";
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from "@/components/ui/form";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import type { CloudflareInstanceValues } from "@/features/integrations/connectors/cloudflare-instance-model";
import { CloudflareListsEditor } from "@/features/integrations/connectors/cloudflare-lists-editor";
import { CloudflareTextField } from "@/features/integrations/connectors/cloudflare-text-field";

/** The block list, its guards, the extra lists and the token. */
export function CloudflareFields({ hasToken }: { hasToken: boolean }) {
  const { t } = useTranslation();
  const { control } = useFormContext<CloudflareInstanceValues>();
  return (
    <div className="grid gap-4">
      <div className="grid gap-3 sm:grid-cols-2">
        <CloudflareTextField
          name="accountId"
          label={t("connectors.cloudflareAccountId")}
          description={t("connectors.cloudflareIdsHint")}
        />
        <CloudflareTextField
          name="listId"
          label={t("connectors.cloudflareListId")}
          description={t("connectors.cloudflareIdsHint")}
        />
      </div>
      <CloudflareTextField
        name="baseUrl"
        label={t("connectors.cloudflareBaseUrl")}
        description={t("connectors.cloudflareBaseUrlHint")}
      />
      <FormField
        control={control}
        name="protectedRanges"
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t("connectors.protectedRanges")}</FormLabel>
            <FormControl>
              <Textarea {...field} className="min-h-24 font-mono" />
            </FormControl>
            <FormDescription>{t("connectors.protectedRangesHint")}</FormDescription>
            <FormMessage />
          </FormItem>
        )}
      />
      <CloudflareTextField
        name="maxBlocksPerDay"
        type="number"
        label={t("connectors.maxBlocksPerDay")}
        description={t("connectors.maxBlocksPerDayHint")}
      />
      <CloudflareListsEditor />
      <CloudflareTextField
        name="maxEntries"
        type="number"
        label={t("connectors.cloudflareMaxEntries")}
        description={t("connectors.cloudflareMaxEntriesHint")}
      />
      <CloudflareTextField
        name="token"
        type="password"
        label={t("connectors.cloudflareToken")}
        description={hasToken ? t("connectors.tokenKept") : t("connectors.tokenNew")}
      />
      {hasToken && (
        <FormField
          control={control}
          name="clearToken"
          render={({ field }) => (
            <FormItem className="flex items-center justify-between rounded-lg border p-3">
              <FormLabel className="m-0">{t("connectors.clearToken")}</FormLabel>
              <FormControl>
                <Switch checked={field.value} onCheckedChange={field.onChange} />
              </FormControl>
            </FormItem>
          )}
        />
      )}
    </div>
  );
}

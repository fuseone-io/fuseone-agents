import type { UseFormReturn } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { Checkbox } from "@/components/ui/checkbox";
import { FormField, FormItem, FormMessage } from "@/components/ui/form";
import type { ConversationValues } from "@/features/channels/conversation-form-model";

/**
 * Whether the text files that come with an ask travel with it.
 *
 * Like the thread context, not authority but a decision about how much
 * untrusted text reaches the run input and the model — for watched messages
 * too, where a shared file is what opens the run.
 */
export function ConversationAttachmentsField({
  form,
}: {
  form: UseFormReturn<ConversationValues>;
}) {
  const { t } = useTranslation();

  return (
    <FormField
      control={form.control}
      name="attachments"
      render={({ field }) => (
        <FormItem className="rounded-md border bg-muted/30 p-3">
          <label className="flex items-start gap-2 text-sm">
            <Checkbox
              checked={field.value}
              onCheckedChange={(on) => field.onChange(Boolean(on))}
            />
            <span className="grid gap-1">
              <span className="font-medium">{t("channels.attachments")}</span>
              <span className="text-muted-foreground">
                {t("channels.attachmentsExplains")}
              </span>
            </span>
          </label>
          <FormMessage />
        </FormItem>
      )}
    />
  );
}

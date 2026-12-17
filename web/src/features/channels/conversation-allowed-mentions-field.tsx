import type { UseFormReturn } from "react-hook-form";
import { useTranslation } from "react-i18next";
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from "@/components/ui/form";
import { Textarea } from "@/components/ui/textarea";
import type { ConversationValues } from "@/features/channels/conversation-form-model";

/** What an agent writes to call somebody, as the server reads it. */
const MARKER = "{{mention:ID}}";

/**
 * Whom an agent's answer may call here.
 *
 * A list rather than a switch: an agent reads text strangers wrote, and with
 * mentions simply on any of them could have the bot call anybody.
 */
export function ConversationAllowedMentionsField({ form }: { form: UseFormReturn<ConversationValues> }) {
  const { t } = useTranslation();
  return (
    <FormField
      control={form.control}
      name="allowedMentions"
      render={({ field }) => (
        <FormItem>
          <FormLabel>{t("channels.allowedMentions")}</FormLabel>
          <FormControl>
            <Textarea {...field} className="font-mono text-xs" placeholder={t("channels.allowedMentionsPlaceholder")} />
          </FormControl>
          <FormDescription>{t("channels.allowedMentionsExplains", { marker: MARKER })}</FormDescription>
          <FormMessage />
        </FormItem>
      )}
    />
  );
}

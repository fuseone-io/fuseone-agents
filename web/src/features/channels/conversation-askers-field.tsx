import type { UseFormReturn } from "react-hook-form";
import { useTranslation } from "react-i18next";
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
} from "@/components/ui/form";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { useEligibleAskers } from "@/features/channels/api";
import { askerName } from "@/features/channels/asker-names";
import { ConversationAskersList } from "@/features/channels/conversation-askers-list";
import type { ConversationValues } from "@/features/channels/conversation-form-model";

/**
 * Who may ask an agent here by mentioning the bot (NT-026).
 *
 * The list restricts and never grants: somebody on it still needs a linked,
 * enabled account. People are added from those eligible in the conversation's
 * scope, read only while this field is shown, and removed one by one. Whether
 * the save sends the list is decided elsewhere, by whether it changed.
 *
 * Changing is offered only from a list that is known and current: one the
 * editor opened without, or one being read again, could be saved short of
 * somebody it was never shown.
 */
export function ConversationAskersField({
  form,
  scope,
  unread,
}: {
  form: UseFormReturn<ConversationValues>;
  scope: string;
  /** The conversation restricts who may ask and this editor was not given the list. */
  unread: boolean;
}) {
  const { t } = useTranslation();
  const [company = "", area = ""] = scope.split("/");
  const people = useEligibleAskers(company, area, true);
  const askers = form.watch("askers");
  const offered = people.data?.items ?? [];
  const choosable = offered.filter((one) => !askers.includes(one.id));
  const current = people.isSuccess && !people.isFetching;
  const setAskers = (next: string[]) => form.setValue("askers", next, { shouldDirty: true });

  return (
    <FormField
      control={form.control}
      name="askers"
      render={() => (
        <FormItem>
          <FormLabel>{t("channels.askers")}</FormLabel>
          <Select
            value=""
            disabled={unread || !current}
            onValueChange={(id) => setAskers([...askers, id])}
          >
            <FormControl>
              <SelectTrigger className="max-w-full">
                <SelectValue placeholder={t("channels.askersAdd")} />
              </SelectTrigger>
            </FormControl>
            <SelectContent>
              {choosable.map((person) => (
                <SelectItem key={person.id} value={person.id}>
                  {askerName(offered, person.id)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <ConversationAskersList
            people={people}
            askers={askers}
            unread={unread}
            onRemove={(id) => setAskers(askers.filter((one) => one !== id))}
          />
          <FormDescription>{t("channels.askersExplains")}</FormDescription>
        </FormItem>
      )}
    />
  );
}

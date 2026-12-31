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
import { ConversationAskersList } from "@/features/channels/conversation-askers-list";
import type { ConversationValues } from "@/features/channels/conversation-form-model";

/**
 * Who may ask an agent here by mentioning the bot (NT-026).
 *
 * The list restricts and never grants: somebody on it still needs a linked,
 * enabled account. People are added from those eligible in the conversation's
 * scope, read only while this field is shown, and removed one by one. Whether
 * the save sends the list is decided elsewhere, by whether it changed.
 */
export function ConversationAskersField({
  form,
  scope,
}: {
  form: UseFormReturn<ConversationValues>;
  scope: string;
}) {
  const { t } = useTranslation();
  const [company = "", area = ""] = scope.split("/");
  const people = useEligibleAskers(company, area, true);
  const askers = form.watch("askers");
  const choosable = (people.data?.items ?? []).filter((one) => !askers.includes(one.id));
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
            disabled={!people.isSuccess}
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
                  {person.display || person.id}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <ConversationAskersList
            people={people}
            askers={askers}
            onRemove={(id) => setAskers(askers.filter((one) => one !== id))}
          />
          <FormDescription>{t("channels.askersExplains")}</FormDescription>
        </FormItem>
      )}
    />
  );
}

import type { UseFormReturn } from "react-hook-form";
import { useTranslation } from "react-i18next";
import {
  FormControl,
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
import { useAgentsForScope } from "@/features/channels/api";
import type { ConversationValues } from "@/features/channels/conversation-form-model";
import { NoticePosters } from "@/features/channels/notice-posters";

const ANY_AGENT = "__any__";
const NOTIFY = "$fuseone.notify";

/**
 * Which agent may post in a room that takes notices but starts nothing
 * (NT-022), and, before anything is saved, who that comes to: the bound agent,
 * or every agent in the scope granted the notice tool.
 */
export function ConversationNoticeAgentField({
  form,
  scope,
}: {
  form: UseFormReturn<ConversationValues>;
  scope: string;
}) {
  const { t } = useTranslation();
  const agents = useAgentsForScope(scope);
  const all = agents.data?.items ?? [];
  const bound = form.watch("agent");
  const granted = all.filter((agent) => agent.tools?.includes(NOTIFY) || agent.agentId === bound);
  const posters = granted.filter((agent) => !bound || agent.agentId === bound);

  return (
    <FormField
      control={form.control}
      name="agent"
      render={({ field }) => (
        <FormItem>
          <FormLabel>{t("channels.noticeAgent")}</FormLabel>
          <Select
            onValueChange={(picked) => field.onChange(picked === ANY_AGENT ? "" : picked)}
            value={field.value || ANY_AGENT}
            disabled={!scope || agents.isLoading}
          >
            <FormControl>
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
            </FormControl>
            <SelectContent>
              <SelectItem value={ANY_AGENT}>{t("channels.anyNoticeAgent")}</SelectItem>
              {granted.map((agent) => (
                <SelectItem key={agent.agentId} value={agent.agentId}>
                  {agent.name || agent.agentId}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <NoticePosters
            names={posters.map((agent) => agent.name || agent.agentId)}
            loading={agents.isLoading}
            failed={agents.isError}
          />
        </FormItem>
      )}
    />
  );
}

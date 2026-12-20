import type { UseFormReturn } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { useAgentsForScope } from "@/features/channels/api";
import type { ConversationValues } from "@/features/channels/conversation-form-model";
import { INSTALLATION_SCOPE } from "@/features/channels/conversation-scope-field";
import { NoticePosters } from "@/features/channels/notice-posters";

const NOTIFY = "$fuseone.notify";

/**
 * Who may post in a room that takes agent notices, said before it is saved
 * (NT-022), whatever else the room does. An agent counts only if it is
 * granted the notice tool; a bound agent narrows it to that one, and also
 * narrows every other announcement the room hears, which is said too.
 */
export function ConversationNoticeReach({
  form,
  scope,
}: {
  form: UseFormReturn<ConversationValues>;
  scope: string;
}) {
  const { t } = useTranslation();
  if (scope === INSTALLATION_SCOPE) {
    return <p className="text-sm text-muted-foreground">{t("channels.noticeReachInstallation")}</p>;
  }
  return <ScopedNoticeReach form={form} scope={scope} />;
}

function ScopedNoticeReach({ form, scope }: { form: UseFormReturn<ConversationValues>; scope: string }) {
  const { t } = useTranslation();
  const agents = useAgentsForScope(scope);
  const bound = form.watch("agent");
  const others = form.watch("wants").some((event) => event !== "notice");
  const granted = (agents.data?.items ?? []).filter((agent) => agent.tools?.includes(NOTIFY));
  const posters = granted.filter((agent) => !bound || agent.agentId === bound);
  return (
    <div className="grid gap-1">
      <NoticePosters
        names={posters.map((agent) => agent.name || agent.agentId)}
        lacking={Boolean(bound) && posters.length === 0}
        loading={agents.isLoading}
        failed={agents.isError}
      />
      {bound && others && (
        <p className="text-sm text-muted-foreground">{t("channels.noticeNarrows")}</p>
      )}
    </div>
  );
}

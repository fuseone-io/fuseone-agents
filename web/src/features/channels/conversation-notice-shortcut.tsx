import { Megaphone } from "lucide-react";
import type { UseFormReturn } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import type { ConversationValues } from "@/features/channels/conversation-form-model";

/**
 * A room for agent notices, in one step, and what taking them means (NT-022).
 *
 * The shortcut starts nothing and hears about no run: it sets the mode and the
 * events together, because a person asking for "only notices" should not have
 * to know that is two fields. The warning sits beside the choice because it is
 * the one thing an administrator must know before ticking it: an agent posts
 * here for real, even one still in Copilot.
 */
export function ConversationNoticeShortcut({
  form,
}: {
  form: UseFormReturn<ConversationValues>;
}) {
  const { t } = useTranslation();
  const takesNotices = form.watch("wants").includes("notice");

  const onlyNotices = () => {
    form.setValue("mode", "announce", { shouldDirty: true });
    form.setValue("wants", ["notice"], { shouldDirty: true, shouldValidate: true });
  };

  return (
    <div className="grid gap-2">
      <Button type="button" variant="outline" size="sm" className="justify-self-start" onClick={onlyNotices}>
        <Megaphone className="size-3.5" aria-hidden />
        {t("channels.onlyNotices")}
      </Button>
      {takesNotices && (
        <p className="rounded-md border bg-muted/30 p-3 text-xs text-muted-foreground">
          {t("channels.noticeExplains")}
        </p>
      )}
    </div>
  );
}

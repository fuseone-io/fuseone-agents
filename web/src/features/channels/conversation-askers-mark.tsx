import { useTranslation } from "react-i18next";
import { Badge } from "@/components/ui/badge";
import type { Conversation } from "@/features/channels/channel-model";

/**
 * Says a room only some people may ask in (NT-026).
 *
 * The list is given only to whoever may change the conversation, so they read
 * how many are on it and anybody else the mark alone. Names are in the editor,
 * where the picker is already loaded: reading them per row would be a request
 * per conversation.
 */
export function ConversationAskersMark({ conversation }: { conversation: Conversation }) {
  const { t } = useTranslation();
  if (!conversation.restrictedAskers) return null;
  return (
    <Badge variant="outline" className="ml-2 text-2xs">
      {conversation.askers
        ? t("channels.askersRestrictedCount", { count: conversation.askers.length })
        : t("channels.askersRestricted")}
    </Badge>
  );
}

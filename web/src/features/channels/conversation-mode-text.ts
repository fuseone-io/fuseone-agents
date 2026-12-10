import type { TFunction } from "i18next";
import type { Conversation } from "@/features/channels/channel-model";
import { knownMode } from "@/features/channels/conversation-form-model";

/**
 * What a conversation does, as the listing says it: the mode, the agent it
 * starts, and each choice about what travels with an ask or who is told.
 */
export function conversationModeText(
  conversation: Conversation,
  t: TFunction,
): string {
  const threadContext = conversation.threadContext
    ? ` · ${t("channels.threadContextShort")}`
    : "";
  const files = conversation.attachments
    ? ` · ${t("channels.attachmentsShort")}`
    : "";
  // Shown wherever it is on, whatever starts the runs: it says a run's facts
  // reach people privately, which is not something a listing should keep quiet.
  const direct = conversation.directApprovals
    ? ` · ${t("channels.directApprovalsShort")}`
    : "";
  // Shown wherever it was configured, not only where it is required. A mention
  // in a bound conversation starts that agent without naming it, so a listing
  // that hid the binding would hide the reason the channel behaves as it does.
  const agent = conversation.agent ? ` · ${conversation.agent}` : "";
  // A mode this console cannot name is printed as it is stored. Reading it as
  // "mentions" would tell somebody the room starts runs, which is the one thing
  // an unknown mode is guaranteed not to do.
  return !knownMode(conversation.mode)
    ? conversation.mode
    : conversation.mode === "announce"
      ? `${t("channels.modeAnnounce")}${direct}`
      : conversation.mode === "ticket"
        ? `${t("channels.modeTicket")}${agent || " · -"}${direct}`
        : conversation.mode === "watch"
          ? `${t("channels.modeWatch")}${agent || " · -"}${files}${direct}`
          : conversation.mode === "both"
            ? `${t("channels.modeBoth")}${agent || " · -"}${threadContext}${files}${direct}`
            : `${t("channels.modeMentions")}${agent}${threadContext}${files}${direct}`;
}

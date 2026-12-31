import type { UseFormReturn } from "react-hook-form";
import { PropertiesSheetBody } from "@/components/shared/properties-sheet";
import { saysAnswers } from "@/features/channels/allowed-mentions";
import { ConversationAllowedMentionsField } from "@/features/channels/conversation-allowed-mentions-field";
import { ConversationAskersField } from "@/features/channels/conversation-askers-field";
import { ConversationAgentField } from "@/features/channels/conversation-agent-field";
import { ConversationNoticeAgentField } from "@/features/channels/conversation-notice-agent-field";
import { ConversationNoticeReach } from "@/features/channels/conversation-notice-reach";
import {
  startsFromMentions,
  startsTickets,
  startsFromWatch,
  type ConversationMode,
  type ConversationValues,
} from "@/features/channels/conversation-form-model";
import { ConversationIdField } from "@/features/channels/conversation-id-field";
import { ConversationModeField } from "@/features/channels/conversation-mode-field";
import { ConversationScopeField } from "@/features/channels/conversation-scope-field";
import { ConversationAttachmentsField } from "@/features/channels/conversation-attachments-field";
import { ConversationThreadContextField } from "@/features/channels/conversation-thread-context-field";
import { ConversationTicketFields } from "@/features/channels/conversation-ticket-fields";
import { ConversationWantsField } from "@/features/channels/conversation-wants-field";
import { ConversationWatchFields } from "@/features/channels/conversation-watch-fields";

export function ConversationFormFields({
  form,
  channel,
  existing,
  mode,
  scope,
  reportsOnly,
  startsNothing,
  unreadAskers,
}: {
  form: UseFormReturn<ConversationValues>;
  channel: string;
  existing: boolean;
  mode: ConversationMode;
  scope: string;
  reportsOnly: boolean;
  startsNothing: boolean;
  unreadAskers: boolean;
}) {
  return (
    <PropertiesSheetBody className="space-y-4">
      <ConversationIdField form={form} channel={channel} existing={existing} />
      <ConversationScopeField form={form} channel={channel} />
      <ConversationWantsField form={form} />
      {!reportsOnly && <ConversationModeField form={form} mode={mode} />}
      {!startsNothing && (
        <ConversationAgentField form={form} mode={mode} scope={scope} />
      )}
      {startsNothing && !reportsOnly && form.watch("wants").includes("notice") && (
        <ConversationNoticeAgentField form={form} scope={scope} />
      )}
      {form.watch("wants").includes("notice") && (
        <ConversationNoticeReach form={form} scope={scope} />
      )}
      {!reportsOnly && startsFromMentions(mode) && (
        <ConversationAskersField form={form} scope={scope} unread={unreadAskers} />
      )}
      {!reportsOnly && startsFromMentions(mode) && (
        <ConversationThreadContextField form={form} />
      )}
      {!reportsOnly && startsFromWatch(mode) && (
        <ConversationWatchFields form={form} />
      )}
      {!reportsOnly && (startsFromMentions(mode) || startsFromWatch(mode)) && (
        <ConversationAttachmentsField form={form} />
      )}
      {saysAnswers({ scope, mode, wants: form.watch("wants") }) && (
        <ConversationAllowedMentionsField form={form} />
      )}
      {!reportsOnly && startsTickets(mode) && (
        <ConversationTicketFields form={form} channel={channel} />
      )}
    </PropertiesSheetBody>
  );
}

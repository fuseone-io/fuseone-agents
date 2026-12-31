import {
  EVENTS_BY_DEFAULT,
  knownEvent,
  knownMode,
  knownTicketPolicy,
  marksThreads,
  splitSources,
  splitClosingEmoji,
  splitTicketPatterns,
  startsFromMentions,
  startsTickets,
  startsFromWatch,
  type ConversationValues,
} from "@/features/channels/conversation-form-model";
import {
  parseAllowedMentions,
  saysAnswers,
  writtenAllowedMentions,
} from "@/features/channels/allowed-mentions";
import type { ConversationInput } from "@/features/channels/api";
import { INSTALLATION_SCOPE } from "@/features/channels/conversation-scope-field";
import type { components } from "@/lib/api/schema.gen";

export type Conversation = components["schemas"]["ChannelConversation"];

export function conversationDefaults(
  conversation: Conversation | undefined,
): ConversationValues {
  const stored = conversation?.mode;
  return {
    conversation: conversation?.id ?? "",
    scope: conversation
      ? `${conversation.scope.company}/${conversation.scope.area ?? ""}`
      : "",
    label: conversation?.label ?? "",
    mode: knownMode(stored) ? (stored ?? "mentions") : "mentions",
    threadContext: conversation?.threadContext ?? false,
    attachments: conversation?.attachments ?? false,
    directApprovals: conversation?.directApprovals ?? false,
    finishedAnswerOnly: conversation?.finishedAnswerOnly ?? false,
    formattedAnswers: conversation?.formattedAnswers ?? false,
    allowedMentions: writtenAllowedMentions(conversation?.allowedMentions),
    askers: conversation?.askers ?? [],
    sources: (conversation?.sources ?? []).join("\n"),
    agent: conversation?.agent ?? "",
    runAs: conversation?.runAs ?? "",
    ticketOpenFrom: knownTicketPolicy(conversation?.ticket?.openFrom)
      ? conversation.ticket.openFrom
      : "linked_users",
    ticketRootFrom: conversation?.ticket?.rootFrom ?? "",
    ticketReviewIn: conversation?.ticket?.reviewIn ?? "",
    ticketClosesOn: (conversation?.ticket?.closesOn ?? []).join(" "),
    ticketAddressFrom: conversation?.ticket?.addressFrom ?? "",
    ticketPatterns: (conversation?.ticket?.patterns ?? []).join("\n"),
    wants: (conversation?.wants as ConversationValues["wants"]) ?? [
      ...EVENTS_BY_DEFAULT,
    ],
  };
}

export function unsupportedConversation(
  conversation: Conversation | undefined,
) {
  const mode = conversation?.mode;
  const event = (conversation?.wants ?? []).find((one) => !knownEvent(one));
  return {
    mode: !knownMode(mode) ? mode : undefined,
    event,
    ticket: mode === "ticket" && !knownTicketPolicy(conversation?.ticket?.openFrom),
  };
}

/*
changedAskers answers whether the person changed who may ask here.

As a set: adding somebody and removing them again before saving is no change,
and neither is the same people in another order. Only a change is sent, because
the server keeps what is stored when the field is left out, and a list sent
unchanged would overwrite whatever another administrator saved meanwhile
(NT-026, delivery 2).
*/
export function changedAskers(stored: readonly string[], now: readonly string[]) {
  const before = new Set(stored);
  const after = new Set(now);
  return before.size !== after.size || [...after].some((id) => !before.has(id));
}

/*
unreadAskers answers whether a conversation restricts who may ask without this
editor having been given the list. That list is not an empty one: changing it
from here would send only what was added and drop whoever was never shown.
*/
export function unreadAskers(stored: Pick<Conversation, "askers" | "restrictedAskers"> | undefined) {
  return Boolean(stored?.restrictedAskers) && stored?.askers === undefined;
}

export function conversationInput(
  channel: string,
  values: ConversationValues,
  stored?: Pick<Conversation, "askers" | "restrictedAskers">,
): ConversationInput {
  const [company = "", area = ""] = values.scope.split("/");
  const reportsOnly = values.scope === INSTALLATION_SCOPE;
  const mode = reportsOnly ? "announce" : values.mode;
  const startsNothing = reportsOnly || mode === "announce";
  // A notice room keeps its agent though it starts nothing: the binding is
  // the one limit on who may post there (NT-022). Not on the installation,
  // whose agent ids would belong to no company.
  const keepsAgent = !startsNothing || (!reportsOnly && values.wants.includes("notice"));
  return {
    channel,
    conversation: values.conversation.trim(),
    company,
    area: area || undefined,
    label: values.label.trim() || undefined,
    mode,
    directApprovals: values.wants.includes("parked") && values.directApprovals,
    finishedAnswerOnly:
      values.wants.includes("finished") && values.finishedAnswerOnly,
    formattedAnswers:
      values.wants.includes("finished") && values.formattedAnswers,
    allowedMentions: saysAnswers(values)
      ? (parseAllowedMentions(values.allowedMentions) ?? undefined)
      : undefined,
    // Never while the field is hidden: a room that starts nothing from a
    // mention, the installation among them, keeps its stored list as it is.
    askers:
      startsFromMentions(mode) &&
      !unreadAskers(stored) &&
      changedAskers(stored?.askers ?? [], values.askers)
        ? values.askers
        : undefined,
    threadContext: startsFromMentions(mode) ? values.threadContext : false,
    attachments:
      startsFromMentions(mode) || startsFromWatch(mode)
        ? values.attachments
        : false,
    sources: startsFromWatch(mode) ? splitSources(values.sources) : undefined,
    agent: keepsAgent ? values.agent.trim() || undefined : undefined,
    ticket: startsTickets(mode)
      ? {
          openFrom: values.ticketOpenFrom,
          // Sent only by the policy that reads it: a root source under
          // `linked_users` is a rule the server refuses, and rightly.
          ...(marksThreads(values.ticketOpenFrom)
            ? { rootFrom: values.ticketRootFrom.trim() }
            : {}),
          ...(values.ticketReviewIn.trim()
            ? { reviewIn: values.ticketReviewIn.trim() }
            : {}),
          ...(splitClosingEmoji(values.ticketClosesOn).length
            ? { closesOn: splitClosingEmoji(values.ticketClosesOn) }
            : {}),
          addressFrom: values.ticketAddressFrom.trim(),
          patterns: splitTicketPatterns(values.ticketPatterns),
        }
      : undefined,
    runAs:
      startsFromWatch(mode) || startsTickets(mode)
        ? values.runAs.trim()
        : undefined,
    wants: values.wants,
  };
}

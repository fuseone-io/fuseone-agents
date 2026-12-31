import { z } from "zod";
import { parseAllowedMentions, saysAnswers } from "@/features/channels/allowed-mentions";

/*
What a conversation form holds, apart from how it is drawn.

The schema, the values and the two predicates live away from the screen because
every field file needs them and none of them may import the screen back — and
because the rules are worth reading on their own, without four hundred lines of
JSX around them.
*/

// What the console offers, and what a new conversation starts with. Drift is
// among the defaults for the reason the platform makes it one: it fires rarely,
// and an agent that quietly stopped holding its corrections is precisely the
// thing nobody thinks to go and ask about.
//
// The stored set is wider by one: a conversation for the whole installation is
// stored as `announce`, chosen by its scope rather than picked from a list.
// Notice is an agent speaking in the room through $fuseone.notify (NT-022),
// never a default: a room takes one only when somebody asked for it.
export const EVENTS = ["parked", "failed", "finished", "drifted", "notice"] as const;
export const EVENTS_BY_DEFAULT = ["parked", "failed", "drifted"] as const;

// The scope above every company, written the way the API writes it. A
// conversation there hears about a run in any company, which is what makes it
// the answer for an area nobody has pointed at a channel of its own.
export const INSTALLATION_SCOPE = "*/";

// Every mode that can be stored, including the one nobody picks from the
// events list. A value this console does not know would be refused by the
// server rather than silently read as mentions.
export type ConversationMode =
  "mentions" | "watch" | "both" | "announce" | "ticket";

/*
knownMode answers whether this console can draw a stored mode at all.

A conversation configured by a newer version travels back as itself now, which
is what stopped an unrelated edit from rewriting it as "mentions". The console
has to do its half: a value it cannot draw is a value it must not offer to
save.
*/
export function knownMode(
  mode: string | undefined,
): mode is ConversationMode | undefined {
  return (
    mode === undefined ||
    mode === "mentions" ||
    mode === "watch" ||
    mode === "both" ||
    mode === "announce" ||
    mode === "ticket"
  );
}

// knownEvent answers whether this console can draw a stored event. Like the
// modes: the value travels back as it is stored, so a conversation asking for
// something a newer version announces is visible and not editable, rather than
// quietly losing the subscription on the next save.
export function knownEvent(event: string) {
  return (EVENTS as readonly string[]).includes(event);
}

export function splitSources(value: string) {
  return value
    .split(/[\n,]/)
    .map((one) => one.trim())
    .filter(Boolean);
}

// How a thread becomes a ticket. `linked_users` reads the root as the request
// and needs a person to have written it; `marked_threads` admits a thread whose
// root a configured bot wrote and whose mark arrived as a reply.
export const TICKET_POLICIES = ["linked_users", "marked_threads"] as const;

export type TicketPolicy = (typeof TICKET_POLICIES)[number];

export function knownTicketPolicy(policy: string | undefined): policy is TicketPolicy {
  return (TICKET_POLICIES as readonly string[]).includes(policy ?? "");
}

export function marksThreads(policy: TicketPolicy) {
  return policy === "marked_threads";
}

// A typed vendor source, as the server spells one: bot:B… or app:A….
const SOURCE_KEY = /^(bot|app):\S+$/;

export function knownSourceKey(value: string) {
  return SOURCE_KEY.test(value) && value.length <= 512;
}

// Emoji as Slack names them: no colons, no spaces. Typed with colons is the
// ordinary mistake, so they are taken off rather than refused.
export function splitClosingEmoji(value: string) {
  return value
    .split(/[\s,]+/)
    .map((one) => one.trim().replace(/^:|:$/g, ""))
    .filter(Boolean);
}

export function splitTicketPatterns(value: string) {
  return value
    .split(/\r?\n/)
    .map((one) => one.trim())
    .filter(Boolean);
}

/*
 * Which modes let a message start a run, said the same way the server says it.
 *
 * An allowlist. Written as "anything that is not watch", a mode added later is
 * answered yes — so `announce`, whose whole purpose is to start nothing, would
 * have shown the mention fields and offered to configure an inbound path the
 * server refuses.
 */
export function startsFromMentions(mode: ConversationMode) {
  return mode === "mentions" || mode === "both";
}

export function startsFromWatch(mode: ConversationMode) {
  return mode === "watch" || mode === "both";
}

export function startsTickets(mode: ConversationMode) {
  return mode === "ticket";
}

export const conversationSchema = z
  .object({
    conversation: z.string().min(1, "channels.needsConversation"),
    label: z.string(),
    scope: z.string().min(1, "channels.needsScope"),
    mode: z.enum(["mentions", "watch", "both", "announce", "ticket"]),
    threadContext: z.boolean(),
    attachments: z.boolean(),
    directApprovals: z.boolean(),
    finishedAnswerOnly: z.boolean(),
    formattedAnswers: z.boolean(),
    allowedMentions: z.string(),
    askers: z.array(z.string()),
    sources: z.string(),
    agent: z.string(),
    runAs: z.string(),
    ticketOpenFrom: z.enum(TICKET_POLICIES),
    ticketRootFrom: z.string(),
    ticketReviewIn: z.string(),
    ticketClosesOn: z.string(),
    ticketAddressFrom: z.string(),
    ticketPatterns: z.string(),
    wants: z.array(z.enum(EVENTS)).min(1, "channels.needsEvent"),
  })
  .superRefine((value, ctx) => {
    if (saysAnswers(value) && parseAllowedMentions(value.allowedMentions) === null) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ["allowedMentions"],
        message: "channels.needsAllowedMentions",
      });
    }
    // A conversation for the whole installation starts nothing, whatever the
    // hidden mode field still says. Validating it anyway trapped a half-written
    // watch rule in the form: three fields the screen was no longer showing
    // refused the save, with nothing to fix and nowhere to fix it.
    if (value.scope === INSTALLATION_SCOPE) return;
    if (startsTickets(value.mode)) {
      if (value.agent.trim() === "") {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          path: ["agent"],
          message: "channels.needsTicketAgent",
        });
      }
      if (value.runAs.trim() === "") {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          path: ["runAs"],
          message: "channels.needsTicketRunAs",
        });
      }
      if (!knownSourceKey(value.ticketAddressFrom.trim())) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          path: ["ticketAddressFrom"],
          message: "channels.needsTicketAddressFrom",
        });
      }
      // A room that is the ticket's own conversation holds nothing back from
      // the person who asked, which is the only thing a room is for.
      const room = value.ticketReviewIn.trim();
      if (room.length > 512 || (room !== "" && room === value.conversation.trim())) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          path: ["ticketReviewIn"],
          message: "channels.needsTicketReviewRoom",
        });
      }
      if (splitClosingEmoji(value.ticketClosesOn).length > 4) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          path: ["ticketClosesOn"],
          message: "channels.needsTicketClosesOn",
        });
      }
      // The root source is what a mark is checked against. Under the other
      // policy there is no root to trust, and the server refuses a rule that
      // names one anyway.
      if (
        marksThreads(value.ticketOpenFrom) &&
        !knownSourceKey(value.ticketRootFrom.trim())
      ) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          path: ["ticketRootFrom"],
          message: "channels.needsTicketRootFrom",
        });
      }
      const patterns = splitTicketPatterns(value.ticketPatterns);
      if (
        patterns.length === 0 ||
        patterns.length > 8 ||
        patterns.some(
          (pattern) => new TextEncoder().encode(pattern).length > 256,
        )
      ) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          path: ["ticketPatterns"],
          message: "channels.needsTicketPatterns",
        });
      }
      return;
    }
    if (!startsFromWatch(value.mode)) return;
    if (splitSources(value.sources).length === 0) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ["sources"],
        message: "channels.needsWatchSource",
      });
    }
    if (value.agent.trim() === "") {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ["agent"],
        message: "channels.needsWatchAgent",
      });
    }
    if (value.runAs.trim() === "") {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ["runAs"],
        message: "channels.needsWatchRunAs",
      });
    }
  });

export type ConversationValues = z.infer<typeof conversationSchema>;

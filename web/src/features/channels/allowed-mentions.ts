import type { components } from "@/lib/api/schema.gen";
import {
  startsFromMentions,
  startsFromWatch,
  INSTALLATION_SCOPE,
  type ConversationValues,
} from "@/features/channels/conversation-form-model";

export type AllowedMention = components["schemas"]["AllowedMention"];

/** The most people and groups one conversation may list; the API refuses more. */
const MAX = 20;

// A Slack user (U, W) or user group (S), as the server checks it.
const ID = /^[SUW][A-Z0-9]{5,30}$/;

/**
 * The list as typed: one a line, the id first and then what people call it.
 * Null when a line names nobody, or somebody twice.
 */
export function parseAllowedMentions(typed: string): AllowedMention[] | null {
  const out: AllowedMention[] = [];
  for (const line of typed.split(/\r?\n/).map((one) => one.trim()).filter(Boolean)) {
    const [id = "", ...name] = line.split(/\s+/);
    const label = name.join(" ");
    if (!ID.test(id) || [...label].length > 80 || out.some((one) => one.id === id)) return null;
    out.push(label ? { id, label } : { id });
  }
  return out.length > MAX ? null : out;
}

export function writtenAllowedMentions(stored: AllowedMention[] | undefined): string {
  return (stored ?? []).map((one) => [one.id, one.label].filter(Boolean).join(" ")).join("\n");
}

/** Whether an agent's words reach the conversation, as the server decides it. */
export function saysAnswers(values: Pick<ConversationValues, "scope" | "mode" | "wants">): boolean {
  if (values.wants.includes("finished") || values.wants.includes("notice")) return true;
  return values.scope !== INSTALLATION_SCOPE && (startsFromMentions(values.mode) || startsFromWatch(values.mode));
}

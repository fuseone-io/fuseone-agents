import type { components } from "@/lib/api/schema.gen";
import type { Scope } from "@/features/scope/active-scope";
import { inActiveScope } from "@/features/scope/in-active-scope";

type Channel = components["schemas"]["Channel"];

/**
 * A connection as the scope the console is reading sees it: only the
 * conversations that scope reaches. A company's connection serves every area
 * of the company, so under one area it lists that area's rooms and the
 * company's own, never a sibling's; the search and the counts read this, not
 * the stored connection. Nothing here is written back: the connection's
 * editor reads its stored revision.
 */
export function channelInScope(channel: Channel, active: Scope): Channel {
  const conversations = channel.conversations.filter(({ scope }) =>
    inActiveScope(
      scope.company === "*"
        ? { scopeKind: "installation" }
        : { scopeKind: scope.area ? "area" : "company", company: scope.company, area: scope.area },
      active,
    ),
  );
  return { ...channel, conversations };
}

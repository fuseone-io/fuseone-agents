import {
  headerNames,
  type RemoteAuthPlan,
} from "@/features/integrations/mcp/auth-plan";

/**
 * One way a remote connection authenticates, chosen before anything is typed.
 *
 * The platform stores one shape at a time: a token, an OAuth grant, headers or
 * an App each replaces the others when it is written. A form offering all of
 * them at once could only refuse the second one filled in; asking first makes
 * the question the form answers the same one the server stores.
 */
export type AuthChoice = "token" | "headers" | "customHeader" | "oauth" | "signIn" | "githubApp";

/** What a stored credential shows of its shape, without its values. */
export type StoredShape = {
  oauth: boolean;
  githubApp: boolean;
  /** The stored header names, when the read says them. */
  headers: string[];
  /** A browser sign-in is configured on the server. */
  signIn?: boolean;
};

/**
 * The shapes this form can write for the server, in the order offered.
 *
 * `customHeader` is a server with no recipe: a header of its own, such as
 * `apikey`. `signIn` is a browser sign-in each person goes through in
 * Credentials, offered where whoever configures the server can set one up.
 * `githubApp` is offered where the recipe names one, or where one is already
 * stored, so it can be read and taken back.
 */
export function authChoices(
  plan: RemoteAuthPlan,
  extra: { customHeader: boolean; githubApp: boolean; signIn?: boolean },
): AuthChoice[] {
  const out: AuthChoice[] = [];
  if (plan.secret !== null) out.push("token");
  if (headerNames(plan.multiHeaders).length > 0) out.push("headers");
  if (extra.customHeader) out.push("customHeader");
  if (plan.oauth !== null) out.push("oauth");
  if (extra.signIn) out.push("signIn");
  if (plan.githubApp !== null || extra.githubApp) out.push("githubApp");
  return out;
}

/**
 * Whether whoever configures the server can set up a browser sign-in for it:
 * where its recipe takes OAuth, or where it has no recipe to say otherwise
 * (undefined is not knowing yet, and offers it until the recipe says). One
 * already stored is always offered, whatever the recipe says now: it is in
 * force, and must stay readable and removable. People sign in as themselves,
 * so a server acting as a GitHub App has nobody to.
 */
export function signInOffered(
  plan: RemoteAuthPlan,
  recipe: unknown,
  server: { githubApp?: unknown; oauthLogin?: unknown } | null | undefined,
): boolean {
  if (server?.githubApp) return false;
  if (server?.oauthLogin) return true;
  return plan.oauth !== null || recipe === null || recipe === undefined;
}

/**
 * The shape the form opens on: the one stored, when it is one of the choices,
 * else the first offered. Opening on another would invite replacing a working
 * credential by accident, with the first thing typed.
 */
export function initialChoice(
  choices: AuthChoice[],
  stored: StoredShape,
  plan: RemoteAuthPlan,
): AuthChoice | null {
  const offered = (choice: AuthChoice) => choices.includes(choice);
  if (stored.githubApp && offered("githubApp")) return "githubApp";
  if (stored.signIn && offered("signIn")) return "signIn";
  if (stored.oauth && offered("oauth")) return "oauth";
  if (stored.headers.length > 0) {
    const recipeHeaders = headerNames(plan.multiHeaders);
    if (offered("headers") && stored.headers.every((name) => recipeHeaders.includes(name))) {
      return "headers";
    }
    if (offered("customHeader") && !stored.headers.some(isAuthorization)) return "customHeader";
  }
  return choices[0] ?? null;
}

function isAuthorization(name: string) {
  return name.trim().toLowerCase() === "authorization";
}

/**
 * The shape a form shows: the one somebody picked while it is still offered,
 * else the one stored or the first offered. Worked out on every render, since a
 * recipe can arrive after the form and a pick made before it was a guess.
 */
export function effectiveChoice(
  picked: AuthChoice | null,
  choices: AuthChoice[],
  stored: StoredShape,
  plan: RemoteAuthPlan,
): AuthChoice | null {
  return picked !== null && choices.includes(picked) ? picked : initialChoice(choices, stored, plan);
}

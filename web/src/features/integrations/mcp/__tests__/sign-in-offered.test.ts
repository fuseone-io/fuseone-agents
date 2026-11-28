import { describe, expect, it } from "vitest";
import { remoteAuthPlan } from "@/features/integrations/mcp/auth-plan";
import { signInOffered } from "@/features/integrations/mcp/auth-choice";

/*
Where whoever configures a server is offered a browser sign-in: a recipe that
takes OAuth, or no recipe to say otherwise. A recipe that names only a token
says how the server authenticates, and a sign-in there would only fail.
*/

describe("whether a browser sign-in is offered", () => {
  it.each([
    ["a recipe taking OAuth", [{ type: "oauth2", principal: "user" }], true],
    ["a recipe naming only a token", [{ type: "bearer", principal: "service" }], false],
  ] as const)("for %s, is %s", (_name, authModes, offered) => {
    const recipe = { authModes };
    expect(signInOffered(remoteAuthPlan([...authModes], true), recipe, {})).toBe(offered);
  });

  it("is offered with no recipe, and until the recipe is known", () => {
    expect(signInOffered(remoteAuthPlan(undefined, false), null, {})).toBe(true);
    expect(signInOffered(remoteAuthPlan(undefined, false), undefined, {})).toBe(true);
  });

  // A sign-in already stored stays reachable, whatever the recipe says now:
  // otherwise it is persisted and in force with no screen to read or remove it.
  it("is offered where one is stored, even under a recipe naming only a token", () => {
    const authModes = [{ type: "bearer", principal: "service" }] as const;
    const stored = { oauthLogin: { clientID: "agents", tokenAuthMethod: "none", hasClientSecret: false } };
    expect(signInOffered(remoteAuthPlan([...authModes], true), { authModes }, stored)).toBe(true);
  });

  it("is never offered on a server acting as a GitHub App", () => {
    expect(signInOffered(remoteAuthPlan(undefined, false), null, { githubApp: { appId: 1 } })).toBe(false);
  });
});

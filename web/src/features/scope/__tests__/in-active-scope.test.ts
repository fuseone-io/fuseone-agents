import { describe, expect, it } from "vitest";
import { inActiveScope } from "@/features/scope/in-active-scope";

/*
  Something stored at a scope (a server, a connection) shows under the scope
  the console is reading when that scope reaches it: its own, what it inherits
  from its company and the installation, and, for a company, what its areas
  keep. Never a sibling area's, never another company's.
*/

const installation = { scopeKind: "installation" as const };
const acme = { scopeKind: "company" as const, company: "acme" };
const acmeSales = { scopeKind: "area" as const, company: "acme", area: "sales" };
const acmeOps = { scopeKind: "area" as const, company: "acme", area: "ops" };
const globex = { scopeKind: "company" as const, company: "globex" };

describe("inActiveScope", () => {
  it.each([
    ["nothing chosen shows everything", { company: "", area: "" }, [installation, acme, acmeSales, acmeOps, globex]],
    ["the installation shows everything", { company: "*", area: "" }, [installation, acme, acmeSales, acmeOps, globex]],
    ["a company shows its own, its areas' and the installation's", { company: "acme", area: "" }, [installation, acme, acmeSales, acmeOps]],
    ["an area shows its own and what it inherits", { company: "acme", area: "sales" }, [installation, acme, acmeSales]],
  ])("%s", (_, active, shown) => {
    const all = [installation, acme, acmeSales, acmeOps, globex];
    expect(all.filter((row) => inActiveScope(row, active))).toEqual(shown);
  });

  it("reads a row that names no scope as the installation's", () => {
    expect(inActiveScope({}, { company: "acme", area: "sales" })).toBe(true);
  });

  it("shows a sibling area's row shared with the chosen area", () => {
    const shared = { ...acmeOps, sharedWith: ["sales"] };
    expect(inActiveScope(shared, { company: "acme", area: "sales" })).toBe(true);
    expect(inActiveScope(shared, { company: "acme", area: "hr" })).toBe(false);
  });
});

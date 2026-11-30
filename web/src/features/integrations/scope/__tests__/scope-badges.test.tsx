import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import { ScopeBadges } from "@/features/integrations/scope/scope-badges";
import { setLocale } from "@/i18n";

// Sharing is a connector instance's alone (NT-020). Every other integration a
// caller lists read-only is inherited, and keeps saying so.
describe("an integration listed read-only", () => {
  beforeEach(() => setLocale("en-US"));

  it.each([
    ["an area", { scopeKind: "area", company: "acme", area: "cx" }, "From the company"],
    ["the company", { scopeKind: "company", company: "acme" }, "From the company"],
    ["the installation", { scopeKind: "installation" }, "From the platform"],
  ] as const)("stored at %s says where it is inherited from", (_, row, label) => {
    render(<ScopeBadges row={{ ...row, editable: false }} />);
    expect(screen.getByText(label)).toBeVisible();
    expect(screen.queryByText("Shared with your area")).toBeNull();
  });
});

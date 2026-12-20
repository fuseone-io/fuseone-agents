import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import { ServerWordLine } from "@/features/admin/server-word-line";
import { ToolRulings } from "@/features/admin/tool-rulings";
import type { Tool } from "@/features/admin/api";

// A ruled tool whose server now says something stricter carries a note
// (NT-024); a tool still waiting shows what the server says instead.

const ruled: Tool = {
  toolId: "acme.lookup", server: "acme", effect: "read", untrusted: true,
  rulings: [{ level: "platform", scope: { company: "*", area: "" }, effect: "read", untrusted: true, inForce: true }],
};
const disagrees: Tool = {
  ...ruled, serverDisagrees: { effect: "destructive", untrusted: true, hint: "destructive" },
};

describe("the server's word on a tool", () => {
  it("notes a ruled tool the server now describes as stricter", () => {
    render(<ServerWordLine tool={disagrees} />);
    expect(screen.getByText(/As dicas do servidor discordam desta classificação/)).toBeInTheDocument();
    expect(screen.getByText(/destrutiva/)).toBeInTheDocument();
  });

  it("says nothing of a ruled tool the server does not contradict", () => {
    const { container } = render(<ServerWordLine tool={{ ...ruled, serverSuggested: { effect: "read", untrusted: true, hint: "readOnly" } }} />);
    expect(container).toBeEmptyDOMElement();
  });

  it("says what the server says of a tool still waiting", () => {
    render(<ServerWordLine tool={{ ...ruled, effect: "unknown", rulings: [], serverSuggested: { effect: "read", untrusted: true, hint: "readOnly" } }} />);
    expect(screen.getByText(/O servidor diz que é somente leitura/)).toBeInTheDocument();
  });

  it("is shown beside the rulings in the classify dialog", () => {
    render(<ToolRulings tool={disagrees} canWithdraw={false} />);
    expect(screen.getByText(/As dicas do servidor discordam desta classificação/)).toBeInTheDocument();
  });
});

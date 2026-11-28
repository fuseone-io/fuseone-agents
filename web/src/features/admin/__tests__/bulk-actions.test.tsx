import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { BulkActions } from "@/features/admin/bulk-actions";

/*
A batch holds at most what the API takes. Above it, the actions say so and
send nothing, rather than enable a request the API is bound to refuse. Held
here, on the counts, so the rule is checked without drawing 201 rows.
*/

function actions(picked: number, suggested: number) {
  return render(
    <BulkActions
      ruling={{ effect: "read", untrusted: true }}
      onRuling={vi.fn()}
      counts={{ picked, suggested }}
      pending={false}
      actions={{ apply: vi.fn(), acceptSuggestions: vi.fn() }}
    />,
  );
}

describe("the bulk classification's limit", () => {
  it("says a batch holds at most 200 tools, and sends none above it", () => {
    actions(201, 201);
    expect(screen.getByText(/até 200 ferramentas/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Classificar 201 como leitura" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Aceitar as sugestões (201)" })).toBeDisabled();
  });

  it("sends a batch of exactly 200", () => {
    actions(200, 200);
    expect(screen.queryByText(/até 200 ferramentas/)).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Classificar 200 como leitura" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Aceitar as sugestões (200)" })).toBeEnabled();
  });
});

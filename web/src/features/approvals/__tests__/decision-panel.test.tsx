import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { DecisionPanel } from "@/features/approvals/decision-panel";
import type { PendingApproval } from "@/lib/api/client";

afterEach(() => vi.unstubAllGlobals());

describe("approval evidence", () => {
  it("shows the inspected subscription before enabling approval", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => Response.json({
      kind: "gravitee_subscription",
      gravitee: {
        subscriptionId: "sub-42",
        status: "PENDING",
        application: { id: "app-1", name: "Portal", primaryOwnerEmail: "dev@example.com" },
        api: { id: "checkout-api", name: "Checkout" },
        plan: { id: "plan-1", name: "API keys" },
        planSecurity: "API_KEY",
        requestedExpiration: "2026-09-13T12:00:00Z",
        remoteUpdatedAt: "2026-09-11T12:00:00Z",
      },
    })));

    renderPanel();

    expect(await screen.findByText("Subscription inspecionada")).toBeVisible();
    expect(screen.getByText("Portal")).toBeVisible();
    expect(screen.getByText("dev@example.com")).toBeVisible();
    expect(screen.getByText("Checkout")).toBeVisible();
    expect(screen.getByRole("button", { name: "Aprovar" })).toBeEnabled();
  });

  /*
   * The words are the act. Approving a ticket answer publishes exactly this
   * text in the thread the person who asked is reading, so the decision is
   * taken beside it and never above a summary of it.
   */
  it("shows the answer a ticket approval would publish", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => Response.json({
      kind: "ticket_answer",
      ticketAnswer: {
        text: "Monitor de Datadog em produção se cria por Terraform, via PR no repositório de observabilidade.",
      },
    })));

    renderPanel();

    expect(await screen.findByText("Resposta proposta")).toBeVisible();
    expect(
      screen.getByText(/Monitor de Datadog em produção se cria por Terraform/),
    ).toBeVisible();
    expect(screen.getByRole("button", { name: "Aprovar" })).toBeEnabled();
  });

  /*
   * A notice is approved for the room its name was bound to when the run
   * started (NT-022): the approver sees that connection and conversation,
   * not only the name the agent wrote.
   */
  it("shows the room a notice approval would post to", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => Response.json({
      kind: "notice",
      notice: { destination: "#sec-ops", connection: "slack-main", conversation: "C0OPS" },
    })));

    renderPanel();

    expect(await screen.findByText("Sala do aviso")).toBeVisible();
    expect(screen.getByText("#sec-ops")).toBeVisible();
    expect(screen.getByText("slack-main")).toBeVisible();
    expect(screen.getByText("C0OPS")).toBeVisible();
    expect(screen.getByRole("button", { name: "Aprovar" })).toBeEnabled();
  });

  it("keeps rejection available when the snapshot cannot be verified", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => Response.json(
      { title: "Conflict", status: 409, detail: "evidence unavailable" },
      { status: 409, headers: { "Content-Type": "application/problem+json" } },
    )));

    renderPanel();

    expect(await screen.findByText("A evidência inspecionada está indisponível")).toBeVisible();
    expect(screen.getByRole("button", { name: "Aprovar" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Negar" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Tentar de novo" })).toBeVisible();
  });
});

function renderPanel() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <DecisionPanel item={approval()} onDecided={() => {}} />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function approval(): PendingApproval {
  return {
    runId: "run-gravitee",
    agentId: "support",
    tool: "gravitee.apim.accept_subscription",
    effect: "write",
    rule: "approval",
    atSeq: 7,
    requestedAt: "2026-09-11T12:00:00Z",
    scope: { company: "acme", area: "platform" },
  };
}

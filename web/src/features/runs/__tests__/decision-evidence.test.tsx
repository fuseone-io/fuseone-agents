import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { TraceActions } from "@/features/overview/trace-actions";
import { PendingDecision } from "@/features/runs/pending-decision";
import type { PendingApproval } from "@/lib/api/client";

afterEach(() => vi.unstubAllGlobals());

const approval: PendingApproval = {
  runId: "run-1", tool: "$fuseone.notify", rule: "policy", reason: "review",
  requestedAt: "2026-12-19T15:00:00Z", atSeq: 10,
};

function answering(evidence: Response) {
  vi.stubGlobal("fetch", vi.fn(async (input: Request | string) => {
    const url = input instanceof Request ? input.url : String(input);
    if (url.endsWith("/evidence")) return evidence.clone();
    return Response.json({ seq: 10, digest: "d", content: '{"destination":"#ops","text":"Run OK"}' });
  }));
}

const notice = () => Response.json({
  kind: "notice", notice: { destination: "#ops", connection: "slack-main", conversation: "C0OPS" },
});
const unavailable = () => Response.json(
  { title: "Conflict", status: 409 }, { status: 409, headers: { "Content-Type": "application/problem+json" } },
);

function show(node: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={client}><MemoryRouter>{node}</MemoryRouter></QueryClientProvider>);
}

/*
 * Every place a person can approve shows what the inbox shows first: a notice
 * is approved beside the connection and conversation it is bound to (NT-022),
 * and an approval whose evidence cannot be read can only be refused.
 */
describe.each([
  ["the run's page", () => <PendingDecision runId="run-1" approval={approval} />],
  ["the overview", () => <TraceActions runId="run-1" approval={approval} />],
])("deciding on %s", (_, place) => {
  it("shows the room a notice is bound to beside the approval", async () => {
    answering(notice());
    show(place());
    expect(await screen.findByText("slack-main")).toBeVisible();
    expect(screen.getByText("C0OPS")).toBeVisible();
    expect(screen.getByRole("button", { name: "Aprovar" })).toBeEnabled();
  });

  it("can only refuse when the evidence cannot be read", async () => {
    answering(unavailable());
    show(place());
    expect(await screen.findByText("A evidência inspecionada está indisponível")).toBeVisible();
    expect(screen.getByRole("button", { name: "Aprovar" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Recusar" })).toBeEnabled();
  });
});

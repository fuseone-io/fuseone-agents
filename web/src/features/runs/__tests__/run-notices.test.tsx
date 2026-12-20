import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter } from "react-router-dom";
import { RunNotices } from "@/features/runs/run-notices";
import { RunSideRail } from "@/features/runs/run-side-rail";
import type { Run, Step } from "@/lib/api/client";
import { setLocale } from "@/i18n";

afterEach(() => vi.unstubAllGlobals());

function showNotices() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <RunNotices runId="run-1" />
    </QueryClientProvider>,
  );
}

/*
 * What became of each notice the run queued sits on the run, apart from its
 * outcome (NT-022): a notice posted, and one given up on, with why.
 */
describe("the run's notices", () => {
  beforeEach(() => setLocale("en-US"));

  it("shows each notice's room, where it stands and why it stopped", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => Response.json({ items: [
      { destination: "#sec-ops", state: "posted", failures: 0, queuedAt: "2026-12-19T09:00:00Z", settledAt: "2026-12-19T09:00:04Z" },
      { destination: "#fraud", state: "stopped", code: "notice_room_revoked", failures: 0, queuedAt: "2026-12-19T09:01:00Z", settledAt: "2026-12-19T09:02:00Z" },
    ] })));

    showNotices();

    expect(await screen.findByText("#sec-ops")).toBeVisible();
    expect(screen.getByText("Posted")).toBeVisible();
    expect(screen.getByText("Not posted")).toBeVisible();
    expect(screen.getByText("The room stopped receiving notices before this one was posted")).toBeVisible();
  });

  it("says when the delivery state cannot be read, and offers a retry", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => Response.json(
      { title: "Error", status: 500 }, { status: 500, headers: { "Content-Type": "application/problem+json" } },
    )));

    showNotices();

    expect(await screen.findByText("Could not read what became of this run's notices.")).toBeVisible();
    expect(screen.getByRole("button", { name: "Try again" })).toBeVisible();
  });
});

const run = {
  runId: "run-1", scope: { company: "acme", area: "sec" }, agentId: "fraud-sentinel",
  versionId: "v1", phase: "finished", seq: 3, startedAt: "2026-12-19T09:00:00Z",
} as Run;

function calling(tool: string): Step[] {
  return [{ seq: 2, kind: "tool_called", at: "2026-12-19T09:00:01Z", hash: "h", payload: { tool } } as Step];
}

function showRail(steps: Step[]) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <RunSideRail run={run} steps={steps} />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("the run's side rail", () => {
  beforeEach(() => {
    setLocale("en-US");
    vi.stubGlobal("fetch", vi.fn(async () => Response.json({ items: [] })));
  });

  it("has a place for notices when the run called the notice tool", async () => {
    showRail(calling("$fuseone.notify"));
    expect(await screen.findByRole("heading", { name: "Notices" })).toBeVisible();
  });

  it("asks nothing about notices for a run that never sent one", () => {
    showRail(calling("crm.lookup"));
    expect(screen.queryByRole("heading", { name: "Notices" })).not.toBeInTheDocument();
  });
});

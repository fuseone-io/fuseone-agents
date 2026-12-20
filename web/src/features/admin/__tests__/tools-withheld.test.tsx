import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { ToolsPanel } from "@/features/admin/tools-panel";
import type { Tool } from "@/features/admin/api";
import { json } from "@/test/revised-routes";

afterEach(() => vi.unstubAllGlobals());

/*
 * Beside each tool waiting for a ruling, how many runs it was withheld from
 * (NT-023), so the curator classifies first what holds most work back.
 */

const waiting: Tool[] = [
  { toolId: "cloud.list", server: "cloud", effect: "unknown", untrusted: false },
  { toolId: "cloud.execute", server: "cloud", effect: "unknown", untrusted: false },
];

/** The catalogue and the counts at the network; no session, every door open. */
function stub(withheld: Response) {
  vi.stubGlobal("fetch", async (input: Request | string) => {
    const url = typeof input === "string" ? input : input.url;
    if (url.includes("/admin/tools/withheld")) return withheld.clone();
    return url.includes("/admin/tools") ? json({ items: waiting }) : json({}, 404);
  });
}

function renderPanel() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter>
        <ToolsPanel />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("how many runs each waiting tool was withheld from", () => {
  it("names the count and the agents, most withheld first", async () => {
    stub(json({
      since: "2026-11-20T12:00:00Z",
      items: [{ toolId: "cloud.execute", runs: 213, agents: ["triage"], agentCount: 3 }],
    }));
    renderPanel();

    expect(await screen.findByText(/Retida de 213 execuções/)).toBeInTheDocument();
    expect(screen.getByText(/triage \+2/)).toBeInTheDocument();
    const rows = within(screen.getByRole("table")).getAllByRole("row");
    expect(rows[1]).toHaveTextContent("cloud.execute");
  });

  it("still lists what is waiting when the counts cannot be read, and says so", async () => {
    stub(json({ title: "boom" }, 500));
    renderPanel();

    expect(await screen.findByText("cloud.execute")).toBeInTheDocument();
    expect(await screen.findByText(/Não foi possível ler/)).toBeInTheDocument();
  });
});

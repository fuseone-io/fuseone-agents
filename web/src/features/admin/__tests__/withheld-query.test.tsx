import { afterEach, describe, expect, it, vi } from "vitest";
import { render, renderHook, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { toolsQuery, useWithheldTools } from "@/features/admin/api";
import { agentTarget } from "@/features/agents/agent-target";
import { WithheldLine } from "@/features/admin/withheld-line";

afterEach(() => vi.unstubAllGlobals());

const counts = {
  since: "2026-11-20T12:00:00Z",
  items: [{ toolId: "ops.find", runs: 5, agents: ["bot"], agentCount: 1 }],
};

describe("the withheld counts beside the catalogue (NT-023)", () => {
  // A company may be called "withheld": its catalogue and the counts must
  // never share a cache entry, or one screen shows the other's data.
  it.each(["acme", "withheld"])(
    "keeps the counts apart from company %s's catalogue",
    async (company) => {
      const client = new QueryClient({
        defaultOptions: { queries: { staleTime: 5000, retry: false } },
      });
      client.setQueryData(toolsQuery(agentTarget({ company })).queryKey, {
        items: [{ toolId: "ops.find", server: "ops", effect: "unknown", untrusted: true }],
      });
      vi.stubGlobal("fetch", vi.fn(async () => Response.json(counts)));

      const { result } = renderHook(() => useWithheldTools(), {
        wrapper: ({ children }: { children: ReactNode }) => (
          <QueryClientProvider client={client}>{children}</QueryClientProvider>
        ),
      });

      await waitFor(() => expect(result.current.isSuccess).toBe(true));
      expect(result.current.data).toEqual(counts);
    },
  );

  it("wraps a long list of agents rather than cutting it off", () => {
    const agents = Array.from({ length: 10 }, (_, i) => `agent-number-${i}`);
    render(
      <WithheldLine
        withheld={{ toolId: "ops.find", runs: 40, agents, agentCount: 14 }}
      />,
    );

    const line = screen.getByText(/agent-number-9 \+4/);
    expect(line).not.toHaveClass("truncate");
    expect(line).toHaveClass("break-words");
  });
});

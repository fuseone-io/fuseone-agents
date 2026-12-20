import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { NoticeDestinationsNote } from "@/features/agents/notice-destinations-note";
import { setLocale } from "@/i18n";
import { json } from "@/test/revised-routes";

/*
Studio shows, beside the notice tool, the rooms a run would be offered now and
what granting it means (NT-022). Nothing appears for an agent without the tool.
*/

function stubRooms(names: string[]) {
  const asked: string[] = [];
  vi.stubGlobal("fetch", async (input: Request | string) => {
    const url = new URL(typeof input === "string" ? input : input.url, "http://localhost");
    asked.push(url.pathname + url.search);
    return json({ destinations: names.map((name) => ({ name })) });
  });
  return asked;
}

function show(granted: string[]) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <NoticeDestinationsNote scope={{ company: "acme", area: "sec", agent: "fraud-sentinel" }} granted={granted} />
    </QueryClientProvider>,
  );
}

beforeEach(() => setLocale("pt-BR"));
afterEach(() => vi.unstubAllGlobals());

describe("the rooms the notice tool reaches", () => {
  it("lists them by name and warns that posts are real even in Copilot", async () => {
    const asked = stubRooms(["#sec-ops"]);
    show(["$fuseone.notify"]);

    expect(await screen.findByText("#sec-ops")).toBeInTheDocument();
    expect(screen.getByText(/mesmo em Copiloto/)).toBeInTheDocument();
    expect(asked[0]).toContain("company=acme");
  });

  it("explains an empty list", async () => {
    stubRooms([]);
    show(["$fuseone.notify"]);

    expect(await screen.findByText(/Nenhuma sala recebe avisos/)).toBeInTheDocument();
  });

  it("says nothing for an agent without the tool", () => {
    const asked = stubRooms(["#sec-ops"]);
    show(["crm.lookup"]);

    expect(screen.queryByText(/Copilot/)).not.toBeInTheDocument();
    expect(asked).toEqual([]);
  });
});

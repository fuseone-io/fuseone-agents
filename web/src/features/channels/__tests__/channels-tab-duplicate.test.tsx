import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { ChannelsTab } from "@/features/channels/channels-tab";

/*
Adding a conversation the connection already has would replace it: the server
reads the same id in the same scope as an update, and the new form starts from
nothing. So the console refuses, by either way of naming it.
*/

beforeAll(() => {
  Element.prototype.hasPointerCapture ??= () => false;
  Element.prototype.setPointerCapture ??= () => {};
  Element.prototype.releasePointerCapture ??= () => {};
});
afterEach(() => vi.unstubAllGlobals());

const devops = { company: "acme", area: "devops" };
const answer = (body: object) => new Response(JSON.stringify(body), {
  headers: { "Content-Type": "application/json" },
});

function testConsole(manual: boolean) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: 5000, refetchOnWindowFocus: false } },
  });
  const user = userEvent.setup();
  const puts: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (input: Request | string) => {
    const url = typeof input === "string" ? input : input.url;
    if (typeof input !== "string" && input.method === "PUT") {
      puts.push(url);
      return new Response(null, { status: 204 });
    }
    if (url.includes("/api/v1/me")) {
      return answer({
        id: "u", kind: "user", display: "Curator", configure: [devops], platform: [],
        can: ["provider:write"], grants: [{ ...devops, role: "curator" }],
      });
    }
    if (url.includes("/admin/scopes")) return answer({ items: [{ ...devops, label: "Devops" }] });
    if (url.includes("/available")) {
      return answer({ items: manual ? [] : [{ id: "C123", name: "alerts" }] });
    }
    if (url.includes("/admin/channels")) {
      return answer({ items: [{
        name: "acme-slack", scopeKind: "area", company: "acme", area: "devops", editable: true,
        kind: "slack", deliveryMode: "http", enabled: true, hasSigning: false, hasCredential: true,
        conversations: [{ id: "C123", label: "#alerts", scope: devops, mode: "mentions", enabled: true, wants: ["parked"] }],
      }] });
    }
    return answer({ items: [] });
  }));
  render(<QueryClientProvider client={client}><ChannelsTab /></QueryClientProvider>);
  const pick = async (field: string, name: string) => {
    const control = await screen.findByRole("combobox", { name: field });
    await waitFor(() => expect(control).toBeEnabled());
    await user.click(control);
    await user.click(await screen.findByRole("option", { name }));
  };
  return { user, pick, puts };
}

it.each([false, true])("add cannot replace a conversation already configured (manual=%s)", async (manual) => {
  const app = testConsole(manual);
  await app.user.click(await screen.findByRole("button", { name: "Adicionar conversa" }));
  if (manual) {
    await app.user.type(await screen.findByRole("textbox", { name: "Conversa" }), "C123");
  } else {
    await app.pick("Conversa", "#alerts");
  }
  await app.pick("Contexto", "Devops");
  await app.user.click(screen.getByRole("button", { name: "Salvar" }));

  expect(await screen.findByText(/já está configurada nesta conexão/)).toBeInTheDocument();
  expect(app.puts).toHaveLength(0);
});

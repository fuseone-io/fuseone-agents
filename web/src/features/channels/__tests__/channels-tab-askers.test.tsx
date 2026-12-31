/*
Who may ask here, through the channels tab as a person meets it (NT-026,
delivery 2). Each case is a way an edit could drop a person from a list the
editor was never shown in full, or offer a choice the screen cannot tell apart.
*/
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { ChannelsTab } from "@/features/channels/channels-tab";

beforeAll(() => {
  Element.prototype.hasPointerCapture ??= () => false;
  Element.prototype.setPointerCapture ??= () => {};
  Element.prototype.releasePointerCapture ??= () => {};
});
afterEach(() => vi.unstubAllGlobals());

const devops = { company: "acme", area: "devops" };
const company = { company: "acme", area: "" };
const people = [{ id: "usr_ana", display: "Ana" }, { id: "usr_bob", display: "Bob" }];
const picker = "Quem pode pedir aqui";
const open = "Qualquer pessoa vinculada pode pedir aqui";
const edit = "Editar conversa";
const answer = (body: object) => new Response(JSON.stringify(body), {
  headers: { "Content-Type": "application/json" },
});

function testConsole(options: {
  manual?: boolean;
  inherited?: boolean;
  namesakes?: boolean;
  empty?: boolean;
  hangOnSecond?: boolean;
} = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: 5000, refetchOnWindowFocus: false } },
  });
  const user = userEvent.setup();
  const puts: { url: string; body: { askers?: string[] } }[] = [];
  const scope = options.inherited ? company : devops;
  let promoted = false;
  let listings = 0;
  const channels = () => {
    const writer = !options.inherited || promoted;
    return { items: [{
      name: "acme-slack", scopeKind: options.inherited ? "company" : "area",
      company: "acme", area: scope.area || undefined, editable: writer,
      kind: "slack", deliveryMode: "http", enabled: true, hasSigning: false, hasCredential: true,
      conversations: [{
        id: "C123", label: "#alerts", scope, mode: "mentions", enabled: true, wants: ["parked"],
        restrictedAskers: options.empty ? undefined : true,
        askers: writer && !options.empty ? ["usr_ana"] : undefined,
      }],
    }] };
  };
  let finish: () => void = () => {};
  const waiting = new Promise<Response>((resolve) => {
    finish = () => resolve(answer(channels()));
  });
  vi.stubGlobal("fetch", vi.fn(async (input: Request | string) => {
    const url = typeof input === "string" ? input : input.url;
    if (typeof input !== "string" && input.method === "PUT") {
      puts.push({ url, body: await input.clone().json() });
      return new Response(null, { status: 204 });
    }
    if (url.includes("/api/v1/me")) {
      const held = promoted ? company : devops;
      return answer({
        id: "u", kind: "user", display: "Curator", configure: [held], platform: [],
        can: ["provider:write"], grants: [{ ...held, role: "curator" }],
      });
    }
    if (url.includes("/admin/scopes")) return answer({ items: [{ ...devops, label: "Devops" }] });
    if (url.includes("/admin/conversation-askers")) {
      listings++;
      if (options.hangOnSecond && listings > 1) return new Promise<Response>(() => {});
      return answer({
        items: options.namesakes ? people.map((p) => ({ ...p, display: "Ana Silva" })) : people,
      });
    }
    if (url.includes("/available")) {
      return answer({ items: options.manual ? [] : [{ id: "C123", name: "alerts" }] });
    }
    if (url.includes("/admin/channels")) return promoted ? waiting : answer(channels());
    return answer({ items: [] });
  }));
  const mount = () => render(
    <QueryClientProvider client={client}><ChannelsTab /></QueryClientProvider>,
  );
  const view = mount();
  const click = async (name: string) => {
    await user.click(await screen.findByRole("button", { name }));
  };
  const pick = async (field: string, name: string) => {
    const control = await screen.findByRole("combobox", { name: field });
    await waitFor(() => expect(control).toBeEnabled());
    await user.click(control);
    await user.click(await screen.findByRole("option", { name }));
  };
  const save = async () => {
    await click("Salvar");
    await waitFor(() => expect(puts[0]?.url).toMatch(/acme-slack\/conversations\/C123$/));
    return puts[0]!.body;
  };
  const becomeWriter = async () => {
    await screen.findByText("Restrito");
    await waitFor(() => expect(screen.queryByRole("button", { name: edit })).toBeNull());
    view.unmount();
    promoted = true;
    await client.invalidateQueries();
    mount();
    await click(edit);
    finish();
    await screen.findByText("Restrito · 1 pessoa");
  };
  return { click, pick, save, becomeWriter, user, client, listings: () => listings, puts: () => puts };
}

/*
Adding a conversation the connection already has would replace it: the server
reads the same id in the same scope as an update, and the new form starts from
an open list. So the console refuses, by either way of naming it.
*/
it.each([false, true])("add cannot replace a conversation already configured (manual=%s)", async (manual) => {
  const app = testConsole({ manual });
  await screen.findByText("Restrito · 1 pessoa");
  await app.click("Adicionar conversa");
  if (manual) {
    await app.user.type(await screen.findByRole("textbox", { name: "Conversa" }), "C123");
  } else {
    await app.pick("Conversa", "#alerts");
  }
  await app.pick("Contexto", "Devops");
  await app.pick(picker, "Bob");
  await app.click("Salvar");

  expect(await screen.findByText(/já está configurada nesta conexão/)).toBeInTheDocument();
  expect(app.puts()).toHaveLength(0);
});

/*
A list the editor opened without is not an empty one. Changing it from there
would send only what was added and drop whoever the editor was never shown.
*/
it("a fresh grant and a cached restricted row cannot drop the name hidden on the first read", async () => {
  const app = testConsole({ inherited: true });
  await app.becomeWriter();

  expect(await screen.findByText(/Feche e abra o editor de novo/)).toBeInTheDocument();
  expect(screen.queryByText(open)).not.toBeInTheDocument();
  expect(screen.getByRole("combobox", { name: picker })).toBeDisabled();
});

it("control: an unrelated save after the grant leaves the list out", async () => {
  const app = testConsole({ inherited: true });
  await app.becomeWriter();
  expect(await app.save()).not.toHaveProperty("askers");
});

it("the picker and the remove buttons distinguish namesakes", async () => {
  const app = testConsole({ namesakes: true, empty: true });
  await app.click(edit);
  const control = await screen.findByRole("combobox", { name: picker });
  await waitFor(() => expect(control).toBeEnabled());
  await app.user.click(control);
  const options = await screen.findAllByRole("option", { name: /Ana Silva/ });
  expect(options).toHaveLength(2);
  expect.soft(new Set(options.map((o) => o.textContent)).size).toBe(2);
  await app.user.click(options[1]!);
  await app.user.click(control);
  await app.user.click(await screen.findByRole("option", { name: /Ana Silva/ }));
  const removes = screen.getAllByRole("button", { name: /Remover Ana Silva/ });
  expect(removes).toHaveLength(2);
  expect(new Set(removes.map((b) => b.getAttribute("aria-label"))).size).toBe(2);
});

it("a pending listing with stale data still disables the picker", async () => {
  const app = testConsole({ empty: true, hangOnSecond: true });
  await app.click(edit);
  await screen.findByText(open);
  await app.click("Cancelar");
  await app.client.invalidateQueries({ queryKey: ["channels", "askers"] });
  await app.click(edit);
  await waitFor(() => expect(app.listings()).toBe(2));
  expect.soft(screen.queryByText(open)).not.toBeInTheDocument();
  expect(screen.getByRole("combobox", { name: picker })).toBeDisabled();
});

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { ChannelIdentityStrip } from "@/features/channels/channel-identity-strip";
import { setLocale } from "@/i18n";

let peopleFail = false;

function stubApi() {
  vi.stubGlobal("fetch", async (input: Request) => {
    if (input.method !== "GET") return new Response(null, { status: 204 });
    if (input.url.includes("/bindable-people") && peopleFail) {
      return new Response("{}", { status: 503 });
    }
    const body = input.url.includes("/bindable-people")
      ? { items: [{ id: "usr_lara", display: "Lara" }] }
      : { items: [] };
    return new Response(JSON.stringify(body), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  });
}

describe("linking on the connection", () => {
  beforeAll(() => {
    Element.prototype.hasPointerCapture ??= () => false;
    Element.prototype.setPointerCapture ??= () => {};
    Element.prototype.releasePointerCapture ??= () => {};
    Element.prototype.scrollIntoView ??= () => {};
  });
  beforeEach(() => {
    setLocale("pt-BR");
    peopleFail = false;
    stubApi();
  });
  afterEach(() => vi.unstubAllGlobals());

  /*
   * The picker hides when its list fails to read again, and the person chosen
   * before is no longer on screen: a link sent then would name somebody
   * nobody sees.
   */
  it("does not link a person the failed picker no longer shows", async () => {
    const user = userEvent.setup();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={client}>
        <ChannelIdentityStrip
          channel="acme-slack"
          identities={[{ account: "U-OLD", principal: "usr_admin", display: "Admin" }]}
          seenAccounts={[]}
        />
      </QueryClientProvider>,
    );
    await user.click(await screen.findByRole("combobox", { name: "Pessoa" }));
    await user.click(await screen.findByRole("option", { name: "Lara" }));

    peopleFail = true;
    await user.click(screen.getByRole("button", { name: "Remover" }));
    await screen.findByText("Não foi possível ler quem pode ser vinculado.");
    await user.type(screen.getByLabelText("Conta no canal"), "U-NEW");

    expect(screen.getByRole("button", { name: "Vincular" })).toBeDisabled();
  });
});

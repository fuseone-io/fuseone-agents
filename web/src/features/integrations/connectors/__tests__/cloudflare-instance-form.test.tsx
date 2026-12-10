import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render as renderBare, screen, waitFor } from "@testing-library/react";
import type { ReactElement } from "react";
import userEvent from "@testing-library/user-event";
import { beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { ConnectorInstance } from "@/features/integrations/api";
import type { ConnectorInstanceSaveInput } from "@/features/integrations/connectors/connector-instance-model";
import { CloudflareInstanceForm } from "@/features/integrations/connectors/cloudflare-instance-form";
import { useActiveScope } from "@/features/scope/active-scope";
import { setLocale } from "@/i18n";

const render = (ui: ReactElement) =>
  renderBare(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      {ui}
    </QueryClientProvider>,
  );

const edge: ConnectorInstance = {
  name: "edge",
  connector: "cloudflare",
  enabled: true,
  scopeKind: "area",
  company: "acme",
  area: "platform",
  hasToken: true,
  editable: true,
  cloudflare: { accountId: "acct1234", listId: "block5678" },
};

const withPartners: ConnectorInstance = {
  ...edge,
  cloudflare: {
    ...edge.cloudflare!,
    lists: [{ name: "partners", listId: "allow9999", role: "allow", minPrefixV4: 22 }],
  },
};

function withLists(count: number): ConnectorInstance {
  return {
    ...edge,
    cloudflare: {
      ...edge.cloudflare!,
      lists: Array.from({ length: count }, (_, i) => ({
        name: `ref${i}`,
        listId: `refid${i}`,
        role: "reference" as const,
      })),
    },
  };
}

function form(
  instance: ConnectorInstance,
  save = vi.fn<(input: ConnectorInstanceSaveInput) => Promise<void>>(async () => undefined),
) {
  render(<CloudflareInstanceForm instance={instance} instances={[]} onClose={vi.fn()} onSave={save} />);
  return save;
}

beforeAll(() => {
  Element.prototype.hasPointerCapture ??= () => false;
  Element.prototype.setPointerCapture ??= () => {};
  Element.prototype.releasePointerCapture ??= () => {};
  Element.prototype.scrollIntoView ??= () => {};
});

beforeEach(() => {
  setLocale("pt-BR");
  useActiveScope.setState({ company: "acme", area: "platform" });
});

describe("the Cloudflare instance form's extra lists", () => {
  it("adds a list on screen and saves it with the instance", async () => {
    const user = userEvent.setup();
    const save = form(edge);
    await user.click(screen.getByRole("button", { name: "Adicionar lista" }));
    await user.type(screen.getByLabelText("Nome da lista 1"), "exceptions");
    await user.type(screen.getByLabelText("List ID da lista 1"), "ref1111");
    await user.type(screen.getByLabelText("Tamanho máximo das listas"), "50000");
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
    expect(save.mock.calls[0]?.[0].body.cloudflare).toMatchObject({
      lists: [{ name: "exceptions", listId: "ref1111", role: "reference" }],
      maxEntries: 50000,
    });
  });

  it("removing the last list saves an empty set, so the server drops it", async () => {
    const user = userEvent.setup();
    const save = form(withPartners);
    await user.click(screen.getByRole("button", { name: "Remover lista 1" }));
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
    expect(save.mock.calls[0]?.[0].body.cloudflare?.lists).toEqual([]);
  });

  it("asks for minimum widths only on an allow list", async () => {
    const user = userEvent.setup();
    form(withPartners);
    expect(screen.getByLabelText("Faixa mais larga IPv4 da lista 1")).toHaveValue(22);
    await user.click(screen.getByRole("button", { name: "Adicionar lista" }));
    expect(screen.queryByLabelText("Faixa mais larga IPv4 da lista 2")).not.toBeInTheDocument();
  });

  it("says beside the row when a list reuses the block list's id", async () => {
    const user = userEvent.setup();
    const save = form(edge);
    await user.click(screen.getByRole("button", { name: "Adicionar lista" }));
    await user.type(screen.getByLabelText("Nome da lista 1"), "partners");
    await user.type(screen.getByLabelText("List ID da lista 1"), "block5678");
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    expect(await screen.findByText("Outra lista já usa esse List ID.")).toBeInTheDocument();
    expect(save).not.toHaveBeenCalled();
  });

  it("explains that the width is the widest range an allow list accepts", () => {
    form(withPartners);
    expect(screen.getByText(/\/24 recusa uma \/23 e aceita \/24, \/25/)).toBeInTheDocument();
  });

  it("stops offering a new row at the sixteenth list", () => {
    form(withLists(16));
    expect(screen.getByRole("button", { name: "Adicionar lista" })).toBeDisabled();
  });

  it("says why it will not save more than sixteen lists", async () => {
    const user = userEvent.setup();
    const save = form(withLists(17));
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    expect(await screen.findByText("No máximo 16 listas extras.")).toBeInTheDocument();
    expect(save).not.toHaveBeenCalled();
  });
});

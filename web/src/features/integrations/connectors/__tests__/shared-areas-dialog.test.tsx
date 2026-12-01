import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Toaster } from "@/components/ui/sonner";
import { integrationKeys, type ConnectorInstance } from "@/features/integrations/api";
import { ConnectorInstanceCard } from "@/features/integrations/connectors/connector-instance-card";
import { sharingOffered } from "@/features/integrations/connectors/shared-areas-model";
import { setLocale } from "@/i18n";
import { json, revisedCollection, stubNetwork } from "@/test/revised-routes";

const edge = {
  name: "edge", connector: "cloudflare", enabled: true, scopeKind: "area", company: "acme", area: "cx",
  hasToken: true, editable: true,
  cloudflare: { accountId: "acct", listId: "list", protectedRanges: ["203.0.113.0/24"] },
  sharedWith: ["fin"],
} as ConnectorInstance & { sharedWith: string[] };

const stranding = {
  type: "fuseone:move-strands-agents", title: "Agents would be stranded", status: 409,
  agents: [{ agentId: "agt_fin", company: "acme", area: "fin" }],
};

function world(refuseFirst = false, refusal: object = stranding) {
  const instances = revisedCollection("/admin/integrations/connectors/instances", [edge]);
  let refusals = refuseFirst ? 1 : 0;
  const write = instances.write;
  instances.write = (method, name, ifMatch, body) => {
    const strand = (body as { strand?: boolean }).strand === true;
    if (refusals > 0 && !strand) {
      refusals--;
      return json(refusal, 409);
    }
    return write(method, name, ifMatch, body);
  };
  const requests = stubNetwork([instances], (method, path) =>
    method === "GET" && path === "/admin/integrations/connectors/shareable-areas"
      ? json({ items: [{ area: "fin", label: "Finance" }, { area: "ops", label: "Ops" }] })
      : undefined,
  );
  return { instances, puts: () => requests.filter((r) => r.method === "PUT") };
}

const freshClient = () => new QueryClient({ defaultOptions: { queries: { retry: false } } });

function show(node: ReactNode, client = freshClient()) {
  render(
    <QueryClientProvider client={client}>
      {node}
      <Toaster />
    </QueryClientProvider>,
  );
}

describe("areas with access to a connector instance (NT-020)", () => {
  beforeEach(() => setLocale("en-US"));
  afterEach(() => vi.unstubAllGlobals());

  it("writes the chosen areas with the stored configuration, under the revision read", async () => {
    const user = userEvent.setup();
    const net = world();
    show(<ConnectorInstanceCard instance={edge} shareable />);
    await user.click(screen.getByRole("button", { name: "Areas with access" }));
    await user.click(await screen.findByRole("checkbox", { name: /ops/ }));
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(net.puts()).toHaveLength(1));
    const put = net.puts()[0]!;
    expect(put.ifMatch).toBe('"v1-edge-1"');
    expect(put.body).toMatchObject({
      connector: "cloudflare", scopeKind: "area", company: "acme", area: "cx",
      cloudflare: edge.cloudflare, sharedWith: ["fin", "ops"],
    });
    expect(put.body).not.toHaveProperty("token");
    expect(put.body).not.toHaveProperty("strand");
  });

  it("lists the agents a removal strands, and strands them only when told to", async () => {
    const user = userEvent.setup();
    const net = world(true);
    show(<ConnectorInstanceCard instance={edge} shareable />);
    await user.click(screen.getByRole("button", { name: "Areas with access" }));
    await user.click(await screen.findByRole("checkbox", { name: /fin/ }));
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText("agt_fin")).toBeVisible();
    await user.click(screen.getByRole("checkbox", { name: /Remove anyway/ }));
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(net.puts()).toHaveLength(2));
    expect(net.puts()[1]?.body).toMatchObject({ sharedWith: [], strand: true });
  });

  // A detail cached from an earlier opening must not seed the form while the
  // read the write will answer is still in flight.
  it("edits what the revision it writes under says, not an older cached detail", async () => {
    const user = userEvent.setup();
    const net = world();
    const client = freshClient();
    client.setQueryData(integrationKeys.connectorInstance(edge), { body: edge, etag: '"v1-edge-1"' });
    net.instances.elsewhere("edge", { sharedWith: ["fin", "ops"] } as Partial<typeof edge>);
    const release = net.instances.hold();
    show(<ConnectorInstanceCard instance={edge} shareable />, client);
    await user.click(screen.getByRole("button", { name: "Areas with access" }));
    release();
    await waitFor(() => expect(screen.getByRole("checkbox", { name: /ops/ })).toBeChecked());
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(net.puts()).toHaveLength(1));
    expect(net.puts()[0]?.ifMatch).toBe('"v1-edge-2"');
    expect(net.puts()[0]?.body).toMatchObject({ sharedWith: ["fin", "ops"] });
  });

  it("says how many unsettled attempts keep an area, and offers no way past them", async () => {
    const user = userEvent.setup();
    world(true, {
      type: "fuseone:unsettled-attempts", title: "Unsettled attempts", status: 409, attempts: 2,
    });
    show(<ConnectorInstanceCard instance={edge} shareable />);
    await user.click(screen.getByRole("button", { name: "Areas with access" }));
    await user.click(await screen.findByRole("checkbox", { name: /fin/ }));
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText(/2 attempts made from removed areas have not settled/)).toBeVisible();
    expect(screen.queryByRole("checkbox", { name: /Remove anyway/ })).toBeNull();
  });

  it.each([
    ["a Vault, which is never shared", { connector: "vault" }],
    ["an instance stored at the company", { scopeKind: "company", area: undefined }],
    ["an instance the caller does not configure", { editable: false }],
  ] as const)("is not offered on %s", (_, over) => {
    expect(sharingOffered({ ...edge, ...over } as ConnectorInstance)).toBe(false);
  });

  it("names an instance listed from another area as shared with the caller's", () => {
    world();
    show(<ConnectorInstanceCard instance={{ ...edge, editable: false }} />);
    expect(screen.getByText("Shared with your area")).toBeVisible();
  });
});

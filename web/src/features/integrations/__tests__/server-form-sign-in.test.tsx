import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ServerForm } from "@/features/integrations/server-form";
import type { MCPServer } from "@/features/integrations/api";

/*
The browser sign-in, from the sheet that connects or edits a server: the same
choice, the same fields and the same write as on the server's page, so the
sheet is never the place where a person takes the manual grant for it and
cannot save.
*/

const api = vi.hoisted(() => ({ mutateAsync: vi.fn() }));

vi.mock("@/features/integrations/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/features/integrations/api")>();
  return { ...actual, usePutMCPServer: () => ({ mutateAsync: api.mutateAsync, isPending: false }) };
});

// No recipe for these servers unless a test gives one.
const catalogue = vi.hoisted(() => ({ items: [] as unknown[] }));
vi.mock("@/features/integrations/mcp/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/features/integrations/mcp/api")>();
  return { ...actual, useRecipes: () => ({ data: { items: catalogue.items } }) };
});

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

function remote(overrides: Partial<MCPServer> = {}): MCPServer {
  return { name: "dpg", transport: "http", url: "https://mcp.example.com/mcp", enabled: true, ...overrides };
}

function sent() {
  return api.mutateAsync.mock.calls.at(-1)?.[0];
}

async function pickSignIn(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("radio", { name: /^Login pelo navegador/ }));
}

describe("the browser sign-in in the server sheet", () => {
  beforeEach(() => {
    Element.prototype.hasPointerCapture ??= () => false;
    Element.prototype.scrollIntoView ??= () => {};
    api.mutateAsync.mockReset();
    api.mutateAsync.mockResolvedValue(undefined);
    catalogue.items = [];
  });

  it("configures a sign-in, and sends no shared credential with it", async () => {
    const user = userEvent.setup();
    render(<ServerForm server={remote()} onClose={vi.fn()} />);
    await pickSignIn(user);
    await user.type(screen.getByLabelText("Client ID"), "data-platform");
    await user.type(screen.getByLabelText("Escopos"), "openid mcp:tools");
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    expect(sent().oauthLogin).toEqual({ clientID: "data-platform", scopes: ["openid", "mcp:tools"] });
    expect(sent().token).toBeUndefined();
    expect(sent().oauth).toBeUndefined();
  });

  it("says where the provider must send people back to", async () => {
    const user = userEvent.setup();
    render(<ServerForm server={remote()} onClose={vi.fn()} />);
    await pickSignIn(user);
    expect(screen.getByText(`${window.location.origin}/auth/mcp/callback`)).toBeInTheDocument();
  });

  it("opens on a stored sign-in and writes it back whole", async () => {
    const user = userEvent.setup();
    render(<ServerForm server={remote({
      oauthLogin: { clientID: "data-platform", scopes: ["openid"], tokenAuthMethod: "none", hasClientSecret: false },
    })} onClose={vi.fn()} />);
    expect(screen.getByRole("radio", { name: /^Login pelo navegador/ })).toBeChecked();
    expect(screen.getByLabelText("Client ID")).toHaveValue("data-platform");
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    expect(sent().oauthLogin).toEqual({ clientID: "data-platform", scopes: ["openid"], tokenAuthMethod: "none" });
  });

  it("refuses to save a sign-in with no client", async () => {
    const user = userEvent.setup();
    render(<ServerForm server={remote()} onClose={vi.fn()} />);
    await pickSignIn(user);
    await user.click(screen.getByRole("button", { name: "Salvar" }));

    expect(await screen.findByText("Informe o client ID.")).toBeInTheDocument();
    expect(api.mutateAsync).not.toHaveBeenCalled();
  });

  it("opens on a stored sign-in under a recipe naming only a token", () => {
    catalogue.items = [{
      server: "dpg", title: "DPG", category: "operations", publisher: "DPG", docsFrom: "publisher",
      provenance: "documentation", status: "published", configRequirements: ["credential"],
      requiresPersonalCredential: false, transport: "http", url: "https://mcp.example.com/mcp",
      authModes: [{ type: "bearer", principal: "service" }],
    }];
    render(<ServerForm server={remote({
      oauthLogin: { clientID: "data-platform", tokenAuthMethod: "none", hasClientSecret: false },
    })} onClose={vi.fn()} />);
    expect(screen.getByRole("radio", { name: /^Login pelo navegador/ })).toBeChecked();
    expect(screen.getByLabelText("Client ID")).toHaveValue("data-platform");
  });
});

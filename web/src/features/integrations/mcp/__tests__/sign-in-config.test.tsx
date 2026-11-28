import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ConnectionPanel } from "@/features/integrations/mcp/connection-panel";
import type { MCPServer } from "@/features/integrations/api";

/*
A remote server's browser sign-in, configured on its page: the client people
sign in through, its secret kept apart and never shown, and the address the
provider must send them back to. Saving sends the configuration whole, with a
secret left blank kept; removing it is its own gesture.
*/

const api = vi.hoisted(() => ({ mutateAsync: vi.fn(), probeAsync: vi.fn() }));

vi.mock("@/features/integrations/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/features/integrations/api")>();
  return {
    ...actual,
    usePutMCPServer: () => ({ mutateAsync: api.mutateAsync, isPending: false }),
    useProbeMCPServer: () => ({ mutateAsync: api.probeAsync, isPending: false }),
  };
});

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

function remote(overrides: Partial<MCPServer> = {}): MCPServer {
  return { name: "dpg", transport: "http", url: "https://mcp.example.com/mcp", enabled: true, ...overrides };
}

function section() {
  return screen.getByRole("region", { name: "Login pelo navegador" });
}

// The sign-in is one of the ways a connection authenticates: picked, its
// configuration is what the panel shows.
async function pickSignIn(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("radio", { name: /^Login pelo navegador/ }));
}

function sent() {
  return api.mutateAsync.mock.calls.at(-1)?.[0];
}

describe("the browser sign-in on a server's page", () => {
  beforeEach(() => {
    Element.prototype.hasPointerCapture ??= () => false;
    Element.prototype.scrollIntoView ??= () => {};
    api.mutateAsync.mockReset();
    api.mutateAsync.mockResolvedValue(undefined);
  });

  it("says where the provider must send people back to", async () => {
    const user = userEvent.setup();
    render(<ConnectionPanel server={remote()} />);
    await pickSignIn(user);
    expect(within(section()).getByText(`${window.location.origin}/auth/mcp/callback`)).toBeInTheDocument();
  });

  it("saves a new sign-in with its client, secret and scopes", async () => {
    const user = userEvent.setup();
    render(<ConnectionPanel server={remote()} />);
    await pickSignIn(user);
    await user.type(within(section()).getByLabelText("Client ID"), "data-platform");
    await user.type(within(section()).getByLabelText("Client secret"), "s3cret");
    await user.type(within(section()).getByLabelText("Escopos"), "openid offline_access");
    await user.click(within(section()).getByRole("button", { name: "Salvar o login pelo navegador" }));

    expect(sent().oauthLogin).toEqual({
      clientID: "data-platform", clientSecret: "s3cret", scopes: ["openid", "offline_access"],
    });
    expect(sent().token).toBeUndefined();
  });

  // The configuration is written whole: opened on what is stored, an edit of
  // one field sends the others back, and a secret left blank is kept.
  it("opens on the stored sign-in and keeps its secret when left blank", async () => {
    const user = userEvent.setup();
    render(<ConnectionPanel server={remote({
      oauthLogin: { clientID: "data-platform", scopes: ["openid"], tokenURL: "https://relay.example.com/token",
        tokenAuthMethod: "client_secret_basic", hasClientSecret: true },
    })} />);
    expect(within(section()).getByText(/client secret guardado/i)).toBeInTheDocument();
    const scopes = within(section()).getByLabelText("Escopos");
    await user.clear(scopes);
    await user.type(scopes, "openid profile");
    await user.click(within(section()).getByRole("button", { name: "Salvar o login pelo navegador" }));

    expect(sent().oauthLogin).toEqual({
      clientID: "data-platform", scopes: ["openid", "profile"], tokenURL: "https://relay.example.com/token",
      tokenAuthMethod: "client_secret_basic",
    });
  });

  it("removes the sign-in with an empty object", async () => {
    const user = userEvent.setup();
    render(<ConnectionPanel server={remote({
      oauthLogin: { clientID: "data-platform", tokenAuthMethod: "none", hasClientSecret: false },
    })} />);
    await user.click(within(section()).getByRole("button", { name: "Remover o login pelo navegador" }));
    expect(sent().oauthLogin).toEqual({});
  });

  // A method that sends a secret with none left would be refused: removing
  // the secret sends the rest back with the method left to its default.
  it("removes the client secret alone, keeping the rest", async () => {
    const user = userEvent.setup();
    render(<ConnectionPanel server={remote({
      oauthLogin: { clientID: "data-platform", scopes: ["openid"], tokenAuthMethod: "client_secret_basic", hasClientSecret: true },
    })} />);
    await user.click(within(section()).getByRole("button", { name: "Remover o client secret" }));
    expect(sent().oauthLogin).toEqual({ clientID: "data-platform", scopes: ["openid"], clientSecret: "" });
  });

  // After the secret goes, the form follows: a save that kept the old method
  // would send one that needs a secret with none held, and be refused.
  it("follows a removed secret, so the next save sends no method that needs one", async () => {
    const user = userEvent.setup();
    render(<ConnectionPanel server={remote({
      oauthLogin: { clientID: "data-platform", tokenAuthMethod: "client_secret_basic", hasClientSecret: true },
    })} />);
    await user.click(within(section()).getByRole("button", { name: "Remover o client secret" }));
    await user.type(within(section()).getByLabelText("Escopos"), "openid");
    await user.click(within(section()).getByRole("button", { name: "Salvar o login pelo navegador" }));
    expect(sent().oauthLogin).toEqual({ clientID: "data-platform", scopes: ["openid"] });
  });

  // Read again after a save, the stored configuration is what the form opens
  // on: never an older one it would write back.
  it("opens again on the stored sign-in when it changes", () => {
    const { rerender } = render(<ConnectionPanel server={remote({
      oauthLogin: { clientID: "data-platform", tokenAuthMethod: "none", hasClientSecret: false },
    })} />);
    rerender(<ConnectionPanel server={remote({
      oauthLogin: { clientID: "data-platform-2", tokenAuthMethod: "none", hasClientSecret: false },
    })} />);
    expect(within(section()).getByLabelText("Client ID")).toHaveValue("data-platform-2");
  });

  it("refuses to save a sign-in with no client", async () => {
    const user = userEvent.setup();
    render(<ConnectionPanel server={remote()} />);
    await pickSignIn(user);
    await user.click(within(section()).getByRole("button", { name: "Salvar o login pelo navegador" }));
    expect(await within(section()).findByText("Informe o client ID.")).toBeInTheDocument();
    expect(api.mutateAsync).not.toHaveBeenCalled();
  });

  it("is one of the ways the connection authenticates, shown only when picked", async () => {
    const user = userEvent.setup();
    render(<ConnectionPanel server={remote()} />);
    expect(screen.queryByRole("region", { name: "Login pelo navegador" })).not.toBeInTheDocument();
    await pickSignIn(user);
    expect(section()).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Salvar a credencial" })).not.toBeInTheDocument();
  });

  it("opens on the sign-in when one is stored", () => {
    render(<ConnectionPanel server={remote({
      oauthLogin: { clientID: "data-platform", tokenAuthMethod: "none", hasClientSecret: false },
    })} />);
    expect(screen.getByRole("radio", { name: /^Login pelo navegador/ })).toBeChecked();
    expect(section()).toBeInTheDocument();
  });

  // A shared credential beside a sign-in is not what people's calls use: the
  // page says so, so nobody takes it for the credential that matters.
  it("says a stored shared credential is used only to discover the tools", () => {
    render(<ConnectionPanel server={remote({
      hasSecret: true, oauthLogin: { clientID: "data-platform", tokenAuthMethod: "none", hasClientSecret: false },
    })} />);
    expect(within(section()).getByText(/só para descobrir as ferramentas/)).toBeInTheDocument();
  });

  it("keeps a stored sign-in reachable and removable under a recipe naming only a token", async () => {
    const user = userEvent.setup();
    const bearerOnly = {
      server: "dpg", title: "DPG", category: "operations", publisher: "DPG", docsFrom: "publisher",
      provenance: "documentation", status: "published", configRequirements: ["credential"],
      requiresPersonalCredential: false, transport: "http", url: "https://mcp.example.com/mcp",
      authModes: [{ type: "bearer", principal: "service" }],
    } as const;
    render(<ConnectionPanel recipe={bearerOnly as never} server={remote({
      oauthLogin: { clientID: "data-platform", tokenAuthMethod: "none", hasClientSecret: false },
    })} />);
    expect(screen.getByRole("radio", { name: /^Login pelo navegador/ })).toBeChecked();
    await user.click(within(section()).getByRole("button", { name: "Remover o login pelo navegador" }));
    expect(sent().oauthLogin).toEqual({});
  });

  it("is not offered for a local process, nor for a server acting as a GitHub App", () => {
    const { unmount } = render(<ConnectionPanel server={{ name: "fs", transport: "stdio", command: "fs", enabled: true }} />);
    expect(screen.queryByRole("region", { name: "Login pelo navegador" })).not.toBeInTheDocument();
    unmount();
    render(<ConnectionPanel server={remote({ githubApp: { appId: 1, installationId: 2, hasPrivateKey: true } })} />);
    expect(screen.queryByRole("region", { name: "Login pelo navegador" })).not.toBeInTheDocument();
    expect(screen.queryByRole("radio", { name: /^Login pelo navegador/ })).not.toBeInTheDocument();
  });
});

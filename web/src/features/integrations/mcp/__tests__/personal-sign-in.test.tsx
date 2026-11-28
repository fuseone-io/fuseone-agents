import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { UserCredentialsPanel } from "@/features/integrations/mcp/user-credentials-panel";
import type { MCPUserCredential } from "@/features/integrations/api";
import type { CredentialServer } from "@/features/integrations/mcp/credential-server";

/*
A server people sign in to leads, in Credentials, with the sign-in: a person
connects their account, sees that it is connected, and reconnects or removes
it from the same place. Pasting a credential by hand stays possible, folded
away, since it is the rare way in and the one people mistook for the other.
*/

const api = vi.hoisted(() => ({ putAsync: vi.fn(), deleteAsync: vi.fn(), startAsync: vi.fn() }));

vi.mock("@/features/integrations/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/features/integrations/api")>();
  return {
    ...actual,
    usePutMCPUserCredential: () => ({ mutateAsync: api.putAsync, isPending: false }),
    useDeleteMCPUserCredential: () => ({ mutateAsync: api.deleteAsync, isPending: false }),
    useStartMCPSignIn: () => ({ mutateAsync: api.startAsync, isPending: false }),
  };
});

vi.mock("@/features/integrations/mcp/browser-navigation", () => ({ sendBrowserTo: vi.fn() }));
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const dpg: CredentialServer = { name: "dpg", transport: "http", url: "https://mcp.example.com/mcp", signIn: true };

function open(credentials: MCPUserCredential[] = []) {
  return render(
    <UserCredentialsPanel servers={[dpg]} recipes={[]} credentials={credentials}
      isLoading={false} error={null} onRetry={vi.fn()} />,
  );
}

const connected: MCPUserCredential = { server: "dpg", hasCredential: true, hasHeaders: false, hasOAuth: true };

describe("a personal credential for a server people sign in to", () => {
  beforeEach(() => {
    api.deleteAsync.mockReset();
    api.deleteAsync.mockResolvedValue(undefined);
    api.startAsync.mockReset();
    api.startAsync.mockResolvedValue({ authorizeURL: "https://idp.example.com/auth" });
  });

  it("leads with the sign-in, and keeps a pasted credential folded away", async () => {
    const user = userEvent.setup();
    open();
    expect(screen.getByRole("button", { name: "Conectar pelo navegador" })).toBeInTheDocument();
    expect(screen.queryByRole("radio")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Salvar minha credencial" })).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /colar uma credencial/i }));
    expect(screen.getByRole("button", { name: "Salvar minha credencial" })).toBeInTheDocument();
  });

  it("says the person is connected, and offers to reconnect", async () => {
    const user = userEvent.setup();
    open([connected]);
    expect(screen.getByText(/sua conta está conectada/i)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Reconectar" }));
    expect(api.startAsync).toHaveBeenCalledWith("dpg");
  });

  it("removes the person's own credential from beside the sign-in", async () => {
    const user = userEvent.setup();
    open([connected]);
    await user.click(screen.getByRole("button", { name: "Desconectar" }));
    expect(api.deleteAsync).toHaveBeenCalledWith("dpg");
  });
});

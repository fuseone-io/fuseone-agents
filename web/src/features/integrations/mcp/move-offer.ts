import type { MCPServer } from "@/features/integrations/api";
import type { IntegrationAccess } from "@/features/integrations/integration-access";

/**
 * Whether the page offers to move the server (NT-019): the platform's
 * administration, for a remote server wherever it is stored. A local server
 * stays the installation's.
 */
export function moveOffered(
  access: Pick<IntegrationAccess, "platformConfigure">,
  server: Pick<MCPServer, "transport">,
): boolean {
  return access.platformConfigure && server.transport === "http";
}

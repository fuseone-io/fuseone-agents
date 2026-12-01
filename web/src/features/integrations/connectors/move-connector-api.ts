import { useMutation, useQueryClient } from "@tanstack/react-query";
import { integrationKeys } from "@/features/integrations/api";
import type { ConnectorMoveTarget } from "@/features/integrations/connectors/move-connector-model";
import { api, unwrap } from "@/lib/api/client";
import { ifMatch } from "@/lib/api/revision";

/**
 * Moves a connector instance to another scope (NT-020), against the revision
 * read. Refused or not, what is on screen may be older than what is stored, so
 * the integrations are read again either way.
 */
export function useMoveConnectorInstance() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async (input: { name: string; etag: string; target: ConnectorMoveTarget; strand: boolean }) =>
      unwrap(
        await api.POST("/admin/integrations/connectors/instances/{name}/move", {
          params: { path: { name: input.name }, header: ifMatch(input.etag) },
          body: { ...input.target, ...(input.strand ? { strand: true } : {}) },
        }),
      ),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: integrationKeys.all }),
  });
}

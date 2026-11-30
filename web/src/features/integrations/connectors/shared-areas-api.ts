import { useQuery } from "@tanstack/react-query";
import { integrationKeys } from "@/features/integrations/api";
import { api, unwrap } from "@/lib/api/client";
import type { components } from "@/lib/api/schema.gen";

export type ShareableArea = components["schemas"]["ShareableArea"];

/**
 * The other areas of the company an instance stored at an area may be shared
 * with (NT-020). Answered to whoever configures connectors at that area, who
 * may hold no grant in any of them.
 */
export function useShareableAreas(at: { company: string; area: string } | undefined) {
  return useQuery({
    queryKey: [
      ...integrationKeys.connectorInstances(),
      "shareable",
      at?.company ?? "",
      at?.area ?? "",
    ] as const,
    queryFn: async () => {
      if (!at) throw new Error("an area is required");
      return unwrap(
        await api.GET("/admin/integrations/connectors/shareable-areas", {
          params: { query: at },
        }),
      );
    },
    enabled: Boolean(at),
    staleTime: 5 * 60_000,
  });
}

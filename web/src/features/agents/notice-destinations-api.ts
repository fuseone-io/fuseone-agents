import { useQuery } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api/client";
import { agentKeys } from "@/features/agents/api";

export type NoticeScope = { company: string; area: string; agent: string };

/**
 * The rooms a run of this agent would be offered through $fuseone.notify if it
 * started now (NT-022). Asked only while the tool is granted and the scope is
 * whole: an agent without an area has no rooms to show yet.
 */
export function useNoticeDestinations(scope: NoticeScope, enabled: boolean) {
  return useQuery({
    enabled: enabled && scope.company !== "" && scope.area !== "",
    queryKey: [...agentKeys.all, "notice-destinations", scope.company, scope.area, scope.agent] as const,
    queryFn: async () =>
      unwrap(
        await api.GET("/notice-destinations", {
          params: {
            query: { company: scope.company, area: scope.area, agent: scope.agent || undefined },
          },
        }),
      ),
  });
}

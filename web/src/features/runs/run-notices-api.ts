import { useQuery } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api/client";
import { runKeys } from "@/features/runs/api";

/** What became of each notice the run queued (NT-022), oldest first. */
export function useRunNotices(runId: string) {
  return useQuery({
    queryKey: [...runKeys.all, "notices", runId] as const,
    queryFn: async () =>
      unwrap(await api.GET("/runs/{runId}/notices", { params: { path: { runId } } })),
  });
}

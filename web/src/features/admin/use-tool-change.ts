import { isConflict, useToolDefinition, type Tool } from "@/features/admin/api";

/**
 * Whether the form is still about the change awaiting review.
 *
 * The server takes any ruling on the definition on offer, so a form opened
 * before somebody else reviewed it would write its older answers over theirs.
 * The comparison is what finds out, so nothing is recorded until it answered:
 * `settled` is that answer, or a tool with nothing to compare. A comparison
 * that failed settles nothing, and is asked again.
 */
export function useToolChange(tool: Tool | null) {
  const stale = tool?.stale === true;
  const { data, error, isFetching, refetch } = useToolDefinition(
    tool?.toolId ?? "",
    tool?.digest ?? "",
    stale,
  );
  const answered = stale && !isFetching;
  return {
    definitions: data,
    error,
    loading: stale && isFetching,
    moved: answered && isConflict(error),
    settled: !stale || (answered && !error && data !== undefined),
    again: () => void refetch(),
  };
}

export type ToolChange = ReturnType<typeof useToolChange>;

import { isConflict, useToolDefinition, type Tool } from "@/features/admin/api";

/** Offered in several versions with no ruling yet, so there is no change to compare. */
export function firstOfSeveral(tool: Tool): boolean {
  return !tool.stale && tool.effect === "unknown" && (tool.alsoOffered?.length ?? 0) > 0;
}

/**
 * Whether the form is still about what awaits a ruling: a change to one
 * already made, or the several versions of a tool nobody ruled on.
 *
 * The server takes any ruling on the definition on offer, so a form opened
 * before somebody else reviewed it would write its older answers over theirs.
 * The comparison is what finds out, so nothing is recorded until it answered:
 * `settled` is that answer, or a tool with nothing to compare. A comparison
 * that failed settles nothing, and is asked again.
 */
export function useToolChange(tool: Tool | null) {
  const compares = tool !== null && (tool.stale === true || firstOfSeveral(tool));
  const { data, error, isFetching, refetch } = useToolDefinition(
    tool?.toolId ?? "",
    tool?.digest ?? "",
    compares,
  );
  const answered = compares && !isFetching;
  return {
    compares,
    definitions: data,
    error,
    loading: compares && isFetching,
    moved: answered && isConflict(error),
    settled: !compares || (answered && !error && data !== undefined),
    again: () => void refetch(),
  };
}

export type ToolChange = ReturnType<typeof useToolChange>;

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
    shown: versionsShown(tool, data),
    again: () => void refetch(),
  };
}

/** Every version the dialog shows, by digest: the listed one and those compared beside it. */
function versionsShown(
  tool: Tool | null,
  definitions: { offered?: { digest: string }; others?: { digest: string }[] } | undefined,
): string[] {
  const digests = [tool?.digest, definitions?.offered?.digest, ...(definitions?.others ?? []).map((o) => o.digest)];
  return [...new Set(digests.filter((digest): digest is string => !!digest))];
}

export type ToolChange = ReturnType<typeof useToolChange>;

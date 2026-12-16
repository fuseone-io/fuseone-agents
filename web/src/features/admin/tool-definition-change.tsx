import { useTranslation } from "react-i18next";
import { TextDiff } from "@/components/shared/text-diff";
import { ErrorState, LoadingRows } from "@/components/shared/states";
import { useToolDefinition, type Tool } from "@/features/admin/api";

/**
 * What changed under a ruling, for the second look at it.
 *
 * Only the halves that moved are shown, and each says when it did not: "the
 * arguments are the same" is most of the answer for a reworded description.
 * A definition replaced before this installation kept them cannot be compared,
 * and saying so is what keeps the silence from reading as "nothing changed".
 */
export function ToolDefinitionChange({ tool }: { tool: Tool }) {
  const { t } = useTranslation();
  const { data, isLoading, error, refetch } = useToolDefinition(tool.toolId, tool.digest);

  if (isLoading) return <LoadingRows rows={2} />;
  if (error) return <ErrorState error={error} onRetry={() => void refetch()} />;
  const judged = data?.judged;
  const offered = data?.offered;

  return (
    <section aria-label={t("admin.change.title")} className="space-y-3">
      <h3 className="text-sm font-medium">{t("admin.change.title")}</h3>
      {judged && offered ? (
        <>
          <Half
            changed={t("admin.change.description")}
            same={t("admin.change.sameDescription")}
            was={judged.description}
            now={offered.description}
          />
          <Half
            changed={t("admin.change.arguments")}
            same={t("admin.change.sameArguments")}
            was={readable(judged.inputSchema)}
            now={readable(offered.inputSchema)}
          />
        </>
      ) : (
        <p className="text-xs text-muted-foreground">{t("admin.change.notKept")}</p>
      )}
    </section>
  );
}

function Half({ changed, same, was, now }: { changed: string; same: string; was: string; now: string }) {
  if (was === now) return <p className="text-xs text-muted-foreground">{same}</p>;
  return (
    <div className="space-y-1">
      <p className="text-xs text-muted-foreground">{changed}</p>
      <TextDiff was={was} now={now} context={2} />
    </div>
  );
}

/** One key to a line, so a change is a line. Text that is not JSON stays as it came. */
function readable(schema: string): string {
  try {
    return JSON.stringify(JSON.parse(schema), null, 2);
  } catch {
    return schema;
  }
}

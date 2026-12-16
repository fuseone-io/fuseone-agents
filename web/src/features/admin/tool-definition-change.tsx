import { useTranslation } from "react-i18next";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { TextDiff } from "@/components/shared/text-diff";
import { ErrorState, LoadingRows } from "@/components/shared/states";
import { isConflict, useToolDefinition, type Tool } from "@/features/admin/api";

/**
 * What changed under a ruling, for the second look at it.
 *
 * Only the halves that moved are shown, and each says when it did not: "the
 * arguments are the same" is most of the answer for a reworded description.
 * A definition replaced before this installation kept them cannot be compared,
 * and saying so is what keeps the silence from reading as "nothing changed".
 */
export function ToolDefinitionChange({ tool, onMoved }: { tool: Tool; onMoved: () => void }) {
  const { t } = useTranslation();
  const { data, isLoading, error, refetch } = useToolDefinition(tool.toolId, tool.digest ?? "");

  if (isLoading) return <LoadingRows rows={2} />;
  if (isConflict(error)) return <MovedOn onMoved={onMoved} />;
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

/*
The form is about a definition that is no longer the one awaiting review. No
comparison is shown, because it would be of another change, and the way on is
to leave this form: what it holds is about the older definition too.
*/
function MovedOn({ onMoved }: { onMoved: () => void }) {
  const { t } = useTranslation();
  return (
    <Alert variant="destructive">
      <AlertTitle>{t("admin.change.movedTitle")}</AlertTitle>
      <AlertDescription className="flex flex-col items-start gap-2">
        <span>{t("admin.change.movedBody")}</span>
        <Button type="button" variant="outline" size="sm" onClick={onMoved}>
          {t("admin.change.backToList")}
        </Button>
      </AlertDescription>
    </Alert>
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

import { useTranslation } from "react-i18next";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { TextDiff } from "@/components/shared/text-diff";
import { ErrorState, LoadingRows } from "@/components/shared/states";
import type { components } from "@/lib/api/schema.gen";
import type { ToolChange } from "@/features/admin/use-tool-change";

type ToolDefinition = components["schemas"]["ToolDefinition"];

/**
 * What changed under a ruling, for the second look at it, or every version in
 * use of a tool nobody ruled on yet.
 *
 * Only the halves that moved are shown, and each says when it did not: "the
 * arguments are the same" is most of the answer for a reworded description.
 * A definition replaced before this installation kept them cannot be compared,
 * and saying so is what keeps the silence from reading as "nothing changed".
 */
export function ToolDefinitionChange({
  change,
  first = false,
  onMoved,
}: {
  change: ToolChange;
  /** Nobody ruled on it before: the first version is read whole. */
  first?: boolean;
  onMoved: () => void;
}) {
  const { t } = useTranslation();

  if (change.loading) return <LoadingRows rows={2} />;
  if (change.moved) return <MovedOn onMoved={onMoved} />;
  if (change.error) return <ErrorState error={change.error} onRetry={change.again} />;
  const judged = change.definitions?.judged;
  const offered = change.definitions?.offered;
  const others = (change.definitions?.others ?? []).filter((one) => one.digest !== judged?.digest);

  const title = t(first ? "admin.change.inUse" : "admin.change.title");

  return (
    <section aria-label={title} className="space-y-3">
      <h3 className="text-sm font-medium">{title}</h3>
      {others.length > 0 && (
        <p className="text-xs">{t("admin.change.versions", { count: others.length + 1 })}</p>
      )}
      {first && offered ? <Whole definition={offered} /> : <Compared judged={judged} offered={offered} />}
      {others.map((other, i) => (
        <div key={other.digest} className="space-y-3 border-t pt-3">
          <h4 className="text-xs font-medium">{t("admin.change.otherVersion", { number: i + 2 })}</h4>
          <Compared judged={judged ?? offered} offered={other} />
        </div>
      ))}
    </section>
  );
}

function Whole({ definition }: { definition: ToolDefinition }) {
  return (
    <div className="space-y-2">
      <p className="text-xs">{definition.description}</p>
      <pre className="max-h-72 overflow-auto rounded-lg border p-3 font-mono text-xs whitespace-pre-wrap">
        {readable(definition.inputSchema)}
      </pre>
    </div>
  );
}

function Compared({ judged, offered }: { judged?: ToolDefinition; offered?: ToolDefinition }) {
  const { t } = useTranslation();
  if (!judged || !offered) return <p className="text-xs text-muted-foreground">{t("admin.change.notKept")}</p>;
  return (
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

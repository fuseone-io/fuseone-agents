import { useTranslation } from "react-i18next";
import { diffLines, foldUnchanged } from "@/components/shared/text-diff-lines";
import { cn } from "@/lib/utils";

/**
 * A text against what replaces it, line by line and byte for byte.
 *
 * Not the publish summary's block diff: that one matches blocks by what they
 * say and reads every label in the reader's language, which is right for
 * reviewing prose and wrong here. A proposal can move a block without
 * changing a word, or rewrite its label in another language, and both are
 * what the model will read. Lines keep their place, so a move shows where a
 * block leaves and where it lands, and a label shows as it will be written.
 * Marked with `ins` and `del`; colour only repeats it.
 *
 * With `context`, only that many unchanged lines are kept around each change
 * and the rest are counted: one new argument in a long schema is otherwise a
 * line somebody has to scroll to find.
 */
export function TextDiff({ was, now, context }: { was: string; now: string; context?: number }) {
  const { t } = useTranslation();
  const lines = diffLines(was, now);
  const shown = context === undefined ? lines : foldUnchanged(lines, context);
  return (
    <div className="max-h-[min(48vh,28rem)] overflow-auto rounded-lg border border-border bg-muted p-3 text-sm">
      {shown.map((one, at) => {
        const line = cn("block min-h-5 whitespace-pre-wrap wrap-anywhere no-underline");
        if (one.kind === "added") {
          return <ins key={at} className={cn(line, "bg-success-surface text-success")}>{one.text}</ins>;
        }
        if (one.kind === "removed") {
          return <del key={at} className={cn(line, "bg-danger-surface text-danger")}>{one.text}</del>;
        }
        if (one.kind === "folded") {
          return (
            <span key={at} className={cn(line, "text-xs text-muted-foreground")}>
              {t("common.unchangedLines", { count: one.count })}
            </span>
          );
        }
        return <span key={at} className={line}>{one.text}</span>;
      })}
    </div>
  );
}

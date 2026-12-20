import { useTranslation } from "react-i18next";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import type { Loosened } from "@/features/admin/bulk-classify-model";

/**
 * The tools a batch would give a weaker effect than they were ruled, named one
 * by one. A weaker effect is what lets a call through without a person, so it
 * is said on purpose and never as a side effect of clearing a queue.
 */
export function LooseningConfirm({
  tools,
  onConfirm,
  onBack,
}: {
  tools: Loosened[];
  onConfirm: () => void;
  onBack: () => void;
}) {
  const { t } = useTranslation();
  return (
    <AlertDialog open={tools.length > 0} onOpenChange={(open) => !open && onBack()}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{t("admin.bulk.loosensTitle", { count: tools.length })}</AlertDialogTitle>
          <AlertDialogDescription>{t("admin.bulk.loosensBody")}</AlertDialogDescription>
        </AlertDialogHeader>
        <ul className="max-h-60 space-y-1 overflow-y-auto text-sm">
          {tools.map((one) => (
            <li key={one.toolId} className="flex flex-wrap justify-between gap-2">
              <span className="font-mono">{one.toolId}</span>
              <span className="text-muted-foreground">
                {t("admin.bulk.loosensFromTo", { from: t(`effect.${one.from}`), to: t(`effect.${one.to}`) })}
              </span>
            </li>
          ))}
        </ul>
        <AlertDialogFooter>
          <AlertDialogCancel>{t("admin.bulk.loosensBack")}</AlertDialogCancel>
          <AlertDialogAction
            onClick={(event) => {
              // Closing is the batch's to decide: Radix would close the dialog
              // and call onBack, wiping the next confirmation this one leads to.
              event.preventDefault();
              onConfirm();
            }}
          >{t("admin.bulk.loosensConfirm")}</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}

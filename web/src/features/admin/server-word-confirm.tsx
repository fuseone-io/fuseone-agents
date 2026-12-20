import { useTranslation } from "react-i18next";
import { TriangleAlert } from "lucide-react";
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
import { EffectBadge } from "@/features/admin/effect-badge";
import type { ServerWorded } from "@/features/admin/bulk-classify-model";

/**
 * The rulings a batch would make on their servers' own word (NT-024), named
 * one by one, with the ones the Gate would let through without a block said
 * in words: a wrong `read` runs a write unapproved, and a wrong `write` makes
 * a call denied by default one a person can approve.
 */
export function ServerWordConfirm({
  tools,
  onConfirm,
  onBack,
}: {
  tools: ServerWorded[];
  onConfirm: () => void;
  onBack: () => void;
}) {
  const { t } = useTranslation();
  return (
    <AlertDialog open={tools.length > 0} onOpenChange={(open) => !open && onBack()}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{t("admin.bulk.serverWordTitle", { count: tools.length })}</AlertDialogTitle>
          <AlertDialogDescription>{t("admin.bulk.serverWordBody")}</AlertDialogDescription>
        </AlertDialogHeader>
        <ul className="max-h-60 space-y-1 overflow-y-auto text-sm">
          {tools.map((one) => (
            <li key={one.toolId} className="flex flex-wrap items-center justify-between gap-2">
              <span className="font-mono">{one.toolId}</span>
              <span className="flex items-center gap-2">
                {one.passes && (
                  <span className="flex items-center gap-1 text-xs text-warning">
                    <TriangleAlert className="size-3.5" aria-hidden />
                    {t("admin.bulk.serverWordPasses")}
                  </span>
                )}
                <EffectBadge effect={one.effect} />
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
          >{t("admin.bulk.serverWordConfirm")}</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}

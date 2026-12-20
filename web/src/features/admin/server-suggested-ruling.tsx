import { useTranslation } from "react-i18next";
import { MessageSquareQuote } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Mono } from "@/components/shared/mono";
import type { Tool } from "@/features/admin/api";

/**
 * What the tool's own server says it does (NT-024), kept apart from the
 * platform's suggestion so nobody mistakes one for the other. A server can
 * describe a tool that deletes data as read-only; the card says whose word
 * this is, and filling the form from it is still the person's act.
 */
export function ServerSuggestedRuling({
  suggested,
  onAccept,
}: {
  suggested: NonNullable<Tool["serverSuggested"]>;
  onAccept: () => void;
}) {
  const { t } = useTranslation();

  return (
    <div className="flex flex-col gap-2 rounded-lg border border-border bg-muted p-3">
      <p className="flex items-center gap-2 text-xs font-medium">
        <MessageSquareQuote className="size-3.5 shrink-0 text-muted-foreground" aria-hidden />
        {t("admin.serverDescribes", { hint: t(`admin.serverHint.${suggested.hint}`) })}{" "}
        <Mono className="text-2xs">{t(`effect.${suggested.effect}`)}</Mono>
      </p>
      <p className="text-2xs leading-relaxed text-muted-foreground">{t("admin.serverWord")}</p>
      <Button type="button" variant="outline" size="sm" className="h-6 w-fit text-2xs" onClick={onAccept}>
        {t("admin.useTheSuggestion")}
      </Button>
    </div>
  );
}

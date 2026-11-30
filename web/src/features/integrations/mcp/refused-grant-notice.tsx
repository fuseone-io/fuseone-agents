import { useTranslation } from "react-i18next";
import { Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";

/**
 * A grant pasted by hand that the provider refused to renew, on a server with
 * no browser sign-in: nobody uses it any more. The person pastes a new one in
 * the fields below, or removes this one.
 */
export function RefusedGrantNotice({ onRemove, pending }: { onRemove: () => void; pending: boolean }) {
  const { t } = useTranslation();
  return (
    <div className="space-y-2 rounded-lg border bg-muted p-3">
      <p className="text-xs text-warning">{t("mcp.personalCredentialRefused")}</p>
      <Button type="button" variant="outline" className="text-danger" onClick={onRemove} disabled={pending}>
        <Trash2 className="size-4" />
        {t("mcp.removeMyCredential")}
      </Button>
    </div>
  );
}

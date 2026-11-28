import { useTranslation } from "react-i18next";
import { Copy } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Mono } from "@/components/shared/mono";
import { signInCallbackURL } from "@/features/integrations/mcp/sign-in-config";

/** The address the provider must send people back to, ready to copy into it. */
export function SignInCallback() {
  const { t } = useTranslation();
  const callback = signInCallbackURL(window.location.origin);

  async function copy() {
    try {
      await navigator.clipboard.writeText(callback);
      toast.success(t("mcp.signIn.copied"));
    } catch {
      toast.error(t("mcp.signIn.copyFailed"));
    }
  }

  return (
    <div className="flex min-w-0 items-center gap-2 rounded-lg border bg-muted px-3 py-2">
      <div className="min-w-0 flex-1">
        <p className="text-xs text-muted-foreground">{t("mcp.signIn.callback")}</p>
        <Mono className="block truncate text-xs">{callback}</Mono>
      </div>
      <Button type="button" variant="ghost" size="icon" aria-label={t("mcp.signIn.copyCallback")} onClick={() => void copy()}>
        <Copy className="size-3.5" />
      </Button>
    </div>
  );
}

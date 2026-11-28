import { useTranslation } from "react-i18next";
import { LogIn, Unplug } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { problemMessage } from "@/lib/api/problem-message";
import { useStartMCPSignIn } from "@/features/integrations/api";
import { sendBrowserTo } from "@/features/integrations/mcp/browser-navigation";

/**
 * Connects the signed-in person's own account to a server people sign in to:
 * the sign-in begins here and the browser goes to the provider. Nothing is
 * stored until it comes back to Credentials. Once connected, the same place
 * says so, and reconnects or disconnects.
 */
export function BrowserSignIn({
  server,
  connected,
  onDisconnect,
  pending = false,
}: {
  server: string;
  connected: boolean;
  onDisconnect: () => void;
  pending?: boolean;
}) {
  const { t } = useTranslation();
  const start = useStartMCPSignIn();

  async function connect() {
    try {
      const { authorizeURL } = await start.mutateAsync(server);
      sendBrowserTo(authorizeURL);
    } catch (problem) {
      toast.error(problemMessage(problem, t));
    }
  }

  const busy = start.isPending || pending;
  return (
    <div className="space-y-2 rounded-lg border bg-muted p-3">
      <p className="text-xs text-muted-foreground">
        {connected ? t("mcp.signIn.connected") : t("mcp.signIn.connectHint")}
      </p>
      <div className="flex flex-wrap gap-2">
        <Button type="button" variant={connected ? "outline" : "default"} onClick={() => void connect()} disabled={busy}>
          <LogIn className="size-4" />
          {start.isPending ? t("mcp.signIn.connecting") : t(connected ? "mcp.signIn.reconnect" : "mcp.signIn.connect")}
        </Button>
        {connected && (
          <Button type="button" variant="outline" className="text-danger" onClick={onDisconnect} disabled={busy}>
            <Unplug className="size-4" />
            {t("mcp.signIn.disconnect")}
          </Button>
        )}
      </div>
    </div>
  );
}

import { ShieldAlert } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Alert, AlertDescription } from "@/components/ui/alert";
import type { ConnectorKeycloakMandates } from "@/features/integrations/api";

/**
 * Who can act on the list without a click (NT-021). A standing approval is
 * bound to a write, not to a client: every active one reaches each client the
 * list holds, those added later included. The count is the server's, read when
 * the editor opened; a new instance has none to read.
 */
export function KeycloakMandateNotice({
  mandates,
  added,
}: {
  mandates?: ConnectorKeycloakMandates;
  added: string[];
}) {
  const { t } = useTranslation();
  const active = mandates ? mandates.disableClient + mandates.enableClient : 0;
  return (
    <Alert>
      <ShieldAlert className="size-4" aria-hidden />
      <AlertDescription className="grid gap-1">
        <p>
          {mandates
            ? t("connectors.keycloakMandates", {
                disable: mandates.disableClient,
                enable: mandates.enableClient,
              })
            : t("connectors.keycloakMandatesUnread")}
        </p>
        {active > 0 && added.length > 0 && (
          <p className="font-medium">
            {t("connectors.keycloakMandatesAdded", { clients: added.join(", ") })}
          </p>
        )}
      </AlertDescription>
    </Alert>
  );
}

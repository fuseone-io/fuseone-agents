import { ShieldAlert } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Alert, AlertDescription } from "@/components/ui/alert";
import type { KeycloakMandateReading } from "@/features/integrations/connectors/use-keycloak-mandates";

/**
 * Who can act on the list without a click (NT-021). A standing approval is
 * bound to a write, not to a client: every active one reaches each client the
 * list holds, those added later included. The count is the server's: read when
 * the editor opened, or for a new instance, for the name and scope typed, since
 * a removed instance's mandates come back with its name.
 */
export function KeycloakMandateNotice({
  reading,
  added,
}: {
  reading: KeycloakMandateReading;
  added: string[];
}) {
  const { t } = useTranslation();
  const mandates = reading.counts;
  const active = mandates ? mandates.disableClient + mandates.enableClient : 0;
  return (
    <Alert variant={reading.failed ? "destructive" : "default"}>
      <ShieldAlert className="size-4" aria-hidden />
      <AlertDescription className="grid gap-1">
        <p>
          {mandates
            ? t(reading.prospective ? "connectors.keycloakMandatesPreview" : "connectors.keycloakMandates", {
                disable: mandates.disableClient,
                enable: mandates.enableClient,
              })
            : t(reading.failed ? "connectors.keycloakMandatesFailed" : "connectors.keycloakMandatesUnread")}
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

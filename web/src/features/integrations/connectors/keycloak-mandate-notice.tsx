import { ShieldAlert } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Alert, AlertDescription } from "@/components/ui/alert";
import type { KeycloakMandateReading } from "@/features/integrations/connectors/use-keycloak-mandates";

/**
 * Who can act on the reach without a click (NT-021). A standing approval is
 * bound to a write, not to a client: every active one reaches each client in
 * reach, those created or renamed into a prefix later included. The count is
 * the server's: read when the editor opened, or for a new instance, for the
 * name and scope typed, since a removed instance's mandates come back with its
 * name.
 */
export function KeycloakMandateNotice({
  reading,
  widened,
}: {
  reading: KeycloakMandateReading;
  widened: { prefixes: string[]; unexcluded: string[] };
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
        {active > 0 && widened.prefixes.length > 0 && (
          <p className="font-medium">
            {t("connectors.keycloakMandatesPrefixes", { prefixes: widened.prefixes.join(", ") })}
          </p>
        )}
        {active > 0 && widened.unexcluded.length > 0 && (
          <p className="font-medium">
            {t("connectors.keycloakMandatesUnexcluded", { clients: widened.unexcluded.join(", ") })}
          </p>
        )}
      </AlertDescription>
    </Alert>
  );
}

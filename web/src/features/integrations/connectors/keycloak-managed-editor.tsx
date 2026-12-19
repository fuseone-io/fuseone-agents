import { Plus } from "lucide-react";
import { useFieldArray, useFormContext, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import type {
  ConnectorInstance,
  ConnectorKeycloakMandates,
} from "@/features/integrations/api";
import {
  keycloakAddedClients,
  type KeycloakInstanceValues,
} from "@/features/integrations/connectors/keycloak-instance-model";
import { maxKeycloakManagedClients } from "@/features/integrations/connectors/keycloak-managed-model";
import { KeycloakManagedRow } from "@/features/integrations/connectors/keycloak-managed-row";
import { KeycloakMandateNotice } from "@/features/integrations/connectors/keycloak-mandate-notice";
import { useKeycloakMandates } from "@/features/integrations/connectors/use-keycloak-mandates";

/**
 * The only clients the instance may read, disable or re-enable, beside who can
 * act on them without a click. Empty means none.
 */
export function KeycloakManagedEditor({
  stored,
  mandates,
}: {
  stored: ConnectorInstance | null;
  mandates?: ConnectorKeycloakMandates;
}) {
  const { t } = useTranslation();
  const { control, formState } = useFormContext<KeycloakInstanceValues>();
  const rows = useFieldArray({ control, name: "managed" });
  const managed = useWatch({ control, name: "managed" }) ?? [];
  const reading = useKeycloakMandates(stored, mandates);
  // The array's own refusal, past a hundred, has no row to sit beside.
  const tooMany = formState.errors.managed?.message ?? formState.errors.managed?.root?.message;
  return (
    <section className="grid gap-2">
      <div className="flex items-center justify-between gap-3">
        <div>
          <h5 className="text-sm font-medium">{t("connectors.keycloakManaged")}</h5>
          <p className="text-xs text-muted-foreground">{t("connectors.keycloakManagedHint")}</p>
        </div>
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={rows.fields.length >= maxKeycloakManagedClients}
          onClick={() => rows.append({ clientId: "", id: "" })}
        >
          <Plus className="size-4" aria-hidden />
          {t("connectors.keycloakAddClient")}
        </Button>
      </div>
      <KeycloakMandateNotice reading={reading} added={keycloakAddedClients(managed, stored)} />
      {tooMany && (
        <p role="alert" className="text-sm text-destructive">
          {t(tooMany)}
        </p>
      )}
      {rows.fields.length === 0 && (
        <p className="text-sm text-muted-foreground">{t("connectors.keycloakManagedEmpty")}</p>
      )}
      {rows.fields.map((row, index) => (
        <KeycloakManagedRow key={row.id} index={index} onRemove={() => rows.remove(index)} />
      ))}
    </section>
  );
}

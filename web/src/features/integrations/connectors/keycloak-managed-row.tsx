import { Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { KeycloakTextField } from "@/features/integrations/connectors/keycloak-text-field";

/** One managed client: the clientId agents name it by, and the internal id every request targets. */
export function KeycloakManagedRow({ index, onRemove }: { index: number; onRemove: () => void }) {
  const { t } = useTranslation();
  const number = index + 1;
  return (
    <div className="grid items-start gap-2 rounded-lg border p-3 sm:grid-cols-[1fr_1fr_auto]">
      <KeycloakTextField
        name={`managed.${index}.clientId`}
        label={t("connectors.keycloakManagedClientId", { number })}
      />
      <KeycloakTextField
        name={`managed.${index}.id`}
        label={t("connectors.keycloakManagedId", { number })}
      />
      <Button
        type="button"
        size="icon"
        variant="ghost"
        className="sm:mt-6"
        onClick={onRemove}
        aria-label={t("connectors.keycloakRemoveClient", { number })}
      >
        <Trash2 className="size-4" aria-hidden />
      </Button>
    </div>
  );
}

import { useFormContext } from "react-hook-form";
import { useTranslation } from "react-i18next";
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
} from "@/components/ui/form";
import { Switch } from "@/components/ui/switch";
import type { KeycloakInstanceValues } from "@/features/integrations/connectors/keycloak-instance-model";
import { KeycloakTextField } from "@/features/integrations/connectors/keycloak-text-field";

/** Where the connector logs in: the server, the realm, its own client and that client's secret. */
export function KeycloakFields({ hasToken }: { hasToken: boolean }) {
  const { t } = useTranslation();
  const { control } = useFormContext<KeycloakInstanceValues>();
  return (
    <div className="grid gap-4">
      <KeycloakTextField
        name="baseUrl"
        label={t("connectors.keycloakBaseUrl")}
        description={t("connectors.keycloakBaseUrlHint")}
      />
      <div className="grid gap-3 sm:grid-cols-2">
        <KeycloakTextField
          name="realm"
          label={t("connectors.keycloakRealm")}
          description={t("connectors.keycloakRealmHint")}
        />
        <KeycloakTextField
          name="clientId"
          label={t("connectors.keycloakClientId")}
          description={t("connectors.keycloakClientIdHint")}
        />
      </div>
      <KeycloakTextField
        name="token"
        secret
        label={t("connectors.keycloakSecret")}
        description={hasToken ? t("connectors.keycloakSecretKept") : t("connectors.tokenNew")}
      />
      {hasToken && (
        <FormField
          control={control}
          name="clearToken"
          render={({ field }) => (
            <FormItem className="flex items-center justify-between rounded-lg border p-3">
              <FormLabel className="m-0">{t("connectors.clearToken")}</FormLabel>
              <FormControl>
                <Switch checked={field.value} onCheckedChange={field.onChange} />
              </FormControl>
            </FormItem>
          )}
        />
      )}
    </div>
  );
}

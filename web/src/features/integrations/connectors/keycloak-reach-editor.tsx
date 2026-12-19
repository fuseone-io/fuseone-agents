import { useFormContext, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from "@/components/ui/form";
import { Textarea } from "@/components/ui/textarea";
import type {
  ConnectorInstance,
  ConnectorKeycloakMandates,
} from "@/features/integrations/api";
import type { KeycloakInstanceValues } from "@/features/integrations/connectors/keycloak-instance-model";
import { KeycloakMandateNotice } from "@/features/integrations/connectors/keycloak-mandate-notice";
import { keycloakWidened } from "@/features/integrations/connectors/keycloak-reach-model";
import { useKeycloakMandates } from "@/features/integrations/connectors/use-keycloak-mandates";

type ReachField = "clientPrefixes" | "excludedClientIds";

/**
 * Which clients the instance may read, disable or re-enable, by name (NT-021,
 * amendment 1), beside who can act on them without a click.
 */
export function KeycloakReachEditor({
  stored,
  mandates,
}: {
  stored: ConnectorInstance | null;
  mandates?: ConnectorKeycloakMandates;
}) {
  const { t } = useTranslation();
  const { control } = useFormContext<KeycloakInstanceValues>();
  const [clientPrefixes = "", excludedClientIds = ""] = useWatch({
    control,
    name: ["clientPrefixes", "excludedClientIds"],
  });
  const reading = useKeycloakMandates(stored, mandates);
  return (
    <section className="grid gap-3">
      <div>
        <h5 className="text-sm font-medium">{t("connectors.keycloakReach")}</h5>
        <p className="text-xs text-muted-foreground">{t("connectors.keycloakReachHint")}</p>
      </div>
      <KeycloakMandateNotice
        reading={reading}
        widened={keycloakWidened({ clientPrefixes, excludedClientIds }, stored)}
      />
      <ReachNames name="clientPrefixes" label="connectors.keycloakPrefixes" hint="connectors.keycloakPrefixesHint" />
      <ReachNames name="excludedClientIds" label="connectors.keycloakExcluded" hint="connectors.keycloakExcludedHint" />
    </section>
  );
}

/** One list of names, one a line. */
function ReachNames({ name, label, hint }: { name: ReachField; label: string; hint: string }) {
  const { t } = useTranslation();
  const { control } = useFormContext<KeycloakInstanceValues>();
  return (
    <FormField
      control={control}
      name={name}
      render={({ field }) => (
        <FormItem>
          <FormLabel>{t(label)}</FormLabel>
          <FormControl>
            <Textarea {...field} spellCheck={false} className="min-h-20 font-mono" />
          </FormControl>
          <FormDescription>{t(hint)}</FormDescription>
          <FormMessage />
        </FormItem>
      )}
    />
  );
}

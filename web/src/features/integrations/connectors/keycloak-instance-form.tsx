import { zodResolver } from "@hookform/resolvers/zod";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Form } from "@/components/ui/form";
import {
  PropertiesSheet,
  PropertiesSheetBody,
  PropertiesSheetFooter,
} from "@/components/shared/properties-sheet";
import type { ConnectorKeycloakMandates } from "@/features/integrations/api";
import { useActiveScope } from "@/features/scope/active-scope";
import { ConnectorIdentityFields } from "@/features/integrations/connectors/connector-identity-fields";
import type { ConnectorEditorProps } from "@/features/integrations/connectors/connector-editor-registry";
import { KeycloakFields } from "@/features/integrations/connectors/keycloak-fields";
import {
  keycloakInstanceDefaults,
  keycloakInstancePayload,
  keycloakInstanceSchema,
  keycloakTokenIssue,
  type KeycloakInstanceValues,
} from "@/features/integrations/connectors/keycloak-instance-model";
import { KeycloakManagedEditor } from "@/features/integrations/connectors/keycloak-managed-editor";
import { problemMessage } from "@/lib/api/problem-message";
import { useStaleRevision } from "@/hooks/use-stale-revision";

export function KeycloakInstanceForm({
  editor,
  mandates,
}: {
  editor: ConnectorEditorProps;
  mandates?: ConnectorKeycloakMandates;
}) {
  const { instance, onClose, onSave, revision } = editor;
  const { t } = useTranslation();
  const stale = useStaleRevision(revision);
  const company = useActiveScope((s) => s.company);
  const area = useActiveScope((s) => s.area);
  const form = useForm<KeycloakInstanceValues>({
    resolver: zodResolver(keycloakInstanceSchema),
    mode: "onChange",
    defaultValues: keycloakInstanceDefaults(instance, company, area),
  });

  async function submit(values: KeycloakInstanceValues) {
    const tokenIssue = keycloakTokenIssue(values, instance);
    if (tokenIssue) {
      form.setError("token", { message: tokenIssue });
      return;
    }
    try {
      await onSave(keycloakInstancePayload(values));
      toast.success(t("connectors.instanceSaved"));
      onClose();
    } catch (error) {
      if (!stale.refused(error)) toast.error(problemMessage(error, t));
    }
  }

  return (
    <PropertiesSheet
      open
      onOpenChange={(open) => !open && onClose()}
      title={instance ? t("connectors.editInstance") : t("connectors.newKeycloak")}
      description={t("connectors.keycloakSheetHint")}
    >
      <Form {...form}>
        <form onSubmit={form.handleSubmit(submit)} className="flex min-h-0 flex-1 flex-col">
          <PropertiesSheetBody className="space-y-4">
            {stale.notice}
            <ConnectorIdentityFields editing={instance !== null} connector="keycloak" />
            <KeycloakFields hasToken={instance?.hasToken === true} />
            <KeycloakManagedEditor stored={instance} mandates={mandates} />
          </PropertiesSheetBody>
          <PropertiesSheetFooter>
            <Button type="button" variant="outline" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button type="submit" disabled={form.formState.isSubmitting}>
              {t("common.save")}
            </Button>
          </PropertiesSheetFooter>
        </form>
      </Form>
    </PropertiesSheet>
  );
}

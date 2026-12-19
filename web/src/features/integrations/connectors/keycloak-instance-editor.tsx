import { useTranslation } from "react-i18next";
import { RevisedEditor } from "@/components/shared/revised-editor";
import { useConnectorInstance } from "@/features/integrations/api";
import type { ConnectorEditorProps } from "@/features/integrations/connectors/connector-editor-registry";
import {
  answering,
  listedShape,
} from "@/features/integrations/connectors/connector-instance-model";
import { KeycloakInstanceForm } from "@/features/integrations/connectors/keycloak-instance-form";

/**
 * The Keycloak form seeded from the instance as it is stored now, as
 * storedFirst seeds the others, plus what only the detail carries: how many
 * active standing approvals reach the managed list.
 */
export function KeycloakInstanceEditor(props: ConnectorEditorProps) {
  const { t } = useTranslation();
  const read = useConnectorInstance(props.instance ?? undefined);
  if (!props.instance) return <KeycloakInstanceForm editor={props} />;
  return (
    <RevisedEditor
      read={read}
      title={t("connectors.editInstance")}
      description={t("connectors.instanceSheetHint")}
      onClose={props.onClose}
    >
      {(stored, revision) => (
        // A new revision is a new form: reloading replaces the draft with it.
        <KeycloakInstanceForm
          key={revision.etag}
          editor={{
            ...props,
            instance: listedShape(stored),
            onSave: answering(props.onSave, revision.etag),
            revision,
          }}
          mandates={stored.keycloakMandates}
        />
      )}
    </RevisedEditor>
  );
}

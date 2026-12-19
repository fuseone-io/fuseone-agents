import { Pencil } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Separator } from "@/components/ui/separator";
import { RevisedRemoveButton } from "@/components/shared/revised-remove-button";
import {
  integrationKeys,
  readConnectorInstance,
  type ConnectorInstance,
} from "@/features/integrations/api";
import { MoveConnectorDialog } from "@/features/integrations/connectors/move-connector-dialog";
import { SharedAreasDialog } from "@/features/integrations/connectors/shared-areas-dialog";

export type ConnectorInstanceActionsProps = {
  instance: ConnectorInstance;
  /** Offers "Areas with access" (NT-020). */
  shareable?: boolean;
  /** Offers the move to another scope: the platform's administration alone (NT-020). */
  movable?: boolean;
  onEdit?: () => void;
  /** Removes the instance under the revision read as its confirmation opened. */
  onDelete?: (etag: string) => void;
};

/**
 * What can be done to one instance, in the card's footer: kept out of the
 * header so the instance's name has the card's whole width.
 */
export function ConnectorInstanceActions({
  instance,
  shareable = false,
  movable = false,
  onEdit,
  onDelete,
}: ConnectorInstanceActionsProps) {
  const { t } = useTranslation();
  if (!shareable && !movable && !onEdit && !onDelete) return null;
  return (
    <div className="mt-auto pt-3">
      <Separator />
      <div className="flex items-center justify-end gap-1 pt-2">
        {shareable && <SharedAreasDialog instance={instance} />}
        {movable && <MoveConnectorDialog instance={instance} />}
        {onEdit && (
          <Button type="button" variant="ghost" size="icon" onClick={onEdit}>
            <Pencil className="size-4" aria-hidden />
            <span className="sr-only">{t("common.edit")}</span>
          </Button>
        )}
        {onDelete && (
          <RevisedRemoveButton
            title={t("connectors.removeInstance")}
            description={t("connectors.removeInstanceHint", { name: instance.name })}
            revision={{
              queryKey: integrationKeys.connectorInstance(instance),
              read: async () => (await readConnectorInstance(instance)).etag,
            }}
            onConfirm={onDelete}
          />
        )}
      </div>
    </div>
  );
}

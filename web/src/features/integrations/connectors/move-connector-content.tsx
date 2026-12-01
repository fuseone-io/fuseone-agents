import { useTranslation } from "react-i18next";
import { Skeleton } from "@/components/ui/skeleton";
import { useConnectorInstance, type ConnectorInstance } from "@/features/integrations/api";
import { MoveConnectorForm } from "@/features/integrations/connectors/move-connector-form";

/**
 * The open dialog's body: the revision the move answers, read when it opens.
 *
 * The form mounts once that first read lands, so a revision cached from an
 * earlier opening never seeds it, and again for each new revision. A read
 * after that one leaves it mounted: a refusal reads the instance again, and
 * the agents it lists, the agreement to strand them or the attempts it counts
 * must outlive that read.
 */
export function MoveConnectorContent({
  instance,
  onMoved,
}: {
  instance: ConnectorInstance;
  onMoved: () => void;
}) {
  const { t } = useTranslation();
  const detail = useConnectorInstance(instance);
  if (detail.error) {
    return <p role="alert" className="text-sm text-danger">{t("connectors.move.loadFailed")}</p>;
  }
  if (!detail.data || !detail.isFetchedAfterMount) return <Skeleton className="h-24 w-full" />;
  return (
    <MoveConnectorForm
      key={detail.data.etag}
      name={instance.name}
      etag={detail.data.etag}
      onMoved={onMoved}
    />
  );
}

import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Skeleton } from "@/components/ui/skeleton";
import {
  useConnectorInstance,
  usePutConnectorInstance,
  type ConnectorInstance,
} from "@/features/integrations/api";
import { useShareableAreas } from "@/features/integrations/connectors/shared-areas-api";
import { SharedAreasForm, type SharedAreasValues } from "@/features/integrations/connectors/shared-areas-form";
import { sharedAreasBody } from "@/features/integrations/connectors/shared-areas-model";

/**
 * The open dialog's body: the stored detail and the areas it may name, read
 * when it opens, and written back against the revision of that read.
 */
export function SharedAreasContent({
  instance,
  onSaved,
}: {
  instance: ConnectorInstance;
  onSaved: () => void;
}) {
  const { t } = useTranslation();
  const detail = useConnectorInstance(instance);
  const offered = useShareableAreas({ company: instance.company ?? "", area: instance.area ?? "" });
  const put = usePutConnectorInstance();

  async function save(values: SharedAreasValues) {
    if (!detail.data) return;
    await put.mutateAsync({
      name: instance.name,
      etag: detail.data.etag,
      body: sharedAreasBody(detail.data.body, values.sharedWith, values.strand),
    });
    toast.success(t("connectors.shared.saved"));
    onSaved();
  }

  if (detail.error || offered.error) {
    return <p role="alert" className="text-sm text-danger">{t("connectors.shared.loadFailed")}</p>;
  }
  // Mounted only once the read the write answers has landed, and again for
  // each revision: the form reads its values once, and a detail cached from
  // an earlier opening must not pair with a newer ETag.
  if (!detail.data || detail.isFetching || !offered.data) {
    return <Skeleton className="h-24 w-full" />;
  }
  return (
    <SharedAreasForm
      key={detail.data.etag}
      detail={detail.data.body}
      offered={offered.data.items}
      onSave={save}
    />
  );
}

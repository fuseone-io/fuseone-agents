import { useState } from "react";
import { useTranslation } from "react-i18next";
import { ListChecks } from "lucide-react";
import { Button } from "@/components/ui/button";
import type { Tool } from "@/features/admin/api";
import { BulkClassifyDialog } from "@/features/admin/bulk-classify-dialog";
import type { OfferOf } from "@/features/admin/bulk-classify-model";

/**
 * Opens the bulk classification on the tools the caller may rule on, and is
 * not shown when there are none.
 */
export function BulkClassifyButton({ tools, offerOf }: { tools: Tool[]; offerOf: OfferOf }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const rulable = tools.filter((tool) => offerOf(tool) !== null);
  if (rulable.length === 0) return null;
  return (
    <>
      <Button type="button" variant="outline" size="sm" onClick={() => setOpen(true)}>
        <ListChecks className="size-3.5" />
        {t("admin.bulk.open")}
      </Button>
      {/* Mounted only while open, so each opening starts with nothing picked. */}
      {open && <BulkClassifyDialog open onClose={() => setOpen(false)} tools={rulable} offerOf={offerOf} />}
    </>
  );
}

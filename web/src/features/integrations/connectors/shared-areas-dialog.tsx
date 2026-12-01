import { useState } from "react";
import { Users } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import type { ConnectorInstance } from "@/features/integrations/api";
import { SharedAreasContent } from "@/features/integrations/connectors/shared-areas-content";

/**
 * "Areas with access" for an instance stored at an area (NT-020): editable
 * after the instance is saved, unlike its scope. Nothing is read until it
 * opens.
 */
export function SharedAreasDialog({ instance }: { instance: ConnectorInstance }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button type="button" variant="ghost" size="icon">
          <Users className="size-4" aria-hidden />
          <span className="sr-only">{t("connectors.shared.action")}</span>
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("connectors.shared.title", { name: instance.name })}</DialogTitle>
          <DialogDescription>{t("connectors.shared.description")}</DialogDescription>
        </DialogHeader>
        <SharedAreasContent instance={instance} onSaved={() => setOpen(false)} />
      </DialogContent>
    </Dialog>
  );
}

import { useState } from "react";
import { ArrowRightLeft } from "lucide-react";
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
import { MoveConnectorContent } from "@/features/integrations/connectors/move-connector-content";

/**
 * Moves a connector instance to the installation, a company or an area
 * (NT-020): the platform's act alone. Nothing is read until it opens.
 */
export function MoveConnectorDialog({ instance }: { instance: ConnectorInstance }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button type="button" variant="ghost" size="icon">
          <ArrowRightLeft className="size-4" aria-hidden />
          <span className="sr-only">{t("connectors.move.action")}</span>
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("connectors.move.title", { name: instance.name })}</DialogTitle>
          <DialogDescription>{t("connectors.move.description")}</DialogDescription>
        </DialogHeader>
        <MoveConnectorContent instance={instance} onMoved={() => setOpen(false)} />
      </DialogContent>
    </Dialog>
  );
}

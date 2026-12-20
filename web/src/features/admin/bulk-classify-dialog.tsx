import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { problemMessage } from "@/lib/api/problem-message";
import { useClassifyTools, type Tool } from "@/features/admin/api";
import { BulkActions } from "@/features/admin/bulk-actions";
import { BulkToolList } from "@/features/admin/bulk-tool-list";
import { LooseningConfirm } from "@/features/admin/loosening-confirm";
import { ServerWordConfirm } from "@/features/admin/server-word-confirm";
import { useBatchConfirm } from "@/features/admin/use-batch-confirm";
import {
  batchFor,
  matching,
  suggestionBatch,
  type BatchRuling,
  type BulkFilter,
  type BulkRuling,
  type OfferOf,
} from "@/features/admin/bulk-classify-model";

/**
 * Many rulings from one confirmation: pick the tools by name or by what is
 * waiting, say once what they do, or accept what is suggested for each. The
 * platform records each ruling as its own act, all or none; a refusal names
 * the tool it was about and nothing is recorded.
 */
export function BulkClassifyDialog({
  open,
  onClose,
  tools,
  offerOf,
}: {
  open: boolean;
  onClose: () => void;
  /** The tools the caller may rule on. */
  tools: Tool[];
  offerOf: OfferOf;
}) {
  const { t } = useTranslation();
  const classify = useClassifyTools();
  const [filter, setFilter] = useState<BulkFilter>({ query: "", waitingOnly: true });
  const [picked, setPicked] = useState<Set<string>>(new Set());
  // Nothing decided for the person: no effect until chosen, and the output
  // untrusted until somebody says otherwise, as in the single ruling.
  const [ruling, setRuling] = useState<BulkRuling>({ effect: null, untrusted: true });
  const shown = useMemo(() => matching(tools, filter), [tools, filter]);
  // Only what is shown is ruled on: a pick hidden by the filter since is not.
  const chosen = shown.filter((tool) => picked.has(tool.toolId));
  const suggested = chosen.filter((tool) => tool.suggested || tool.serverSuggested).length;

  async function send(rulings: BatchRuling[]) {
    try {
      await classify.mutateAsync(rulings);
      toast.success(t("admin.bulk.done", { count: rulings.length }));
      setPicked(new Set());
      onClose();
    } catch (problem) {
      toast.error(problemMessage(problem, t));
    }
  }

  // A batch held until somebody says so: one that loosens a ruling, or
  // rules on a server's own word (NT-024).
  const confirming = useBatchConfirm(tools, (rulings) => void send(rulings));

  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("admin.bulk.title")}</DialogTitle>
          <DialogDescription>{t("admin.bulk.hint")}</DialogDescription>
        </DialogHeader>
        <div className="flex flex-wrap items-end gap-3">
          <div className="min-w-48 flex-1 space-y-1">
            <Label htmlFor="bulk-query">{t("admin.bulk.filter")}</Label>
            <Input id="bulk-query" value={filter.query} placeholder={t("admin.bulk.filterPlaceholder")} className="font-mono"
              onChange={(event) => setFilter({ ...filter, query: event.target.value })} />
          </div>
          <div className="flex items-center gap-2 pb-2">
            <Switch id="bulk-waiting" checked={filter.waitingOnly}
              onCheckedChange={(waitingOnly) => setFilter({ ...filter, waitingOnly })} />
            <Label htmlFor="bulk-waiting">{t("admin.bulk.waitingOnly")}</Label>
          </div>
        </div>
        <p className="text-xs text-muted-foreground">{t("admin.bulk.filterHint")}</p>
        <BulkToolList tools={shown} picked={picked} onPick={setPicked} />
        <BulkActions
          ruling={ruling}
          onRuling={setRuling}
          counts={{ picked: chosen.length, suggested }}
          pending={classify.isPending}
          actions={{
            apply: () => {
              if (ruling.effect) confirming.ask(batchFor(chosen, { effect: ruling.effect, untrusted: ruling.untrusted }, offerOf));
            },
            acceptSuggestions: () => confirming.ask(suggestionBatch(chosen, offerOf), true),
          }}
        />
        <LooseningConfirm tools={confirming.loose} onConfirm={confirming.confirm} onBack={confirming.back} />
        <ServerWordConfirm tools={confirming.worded} onConfirm={confirming.confirm} onBack={confirming.back} />
      </DialogContent>
    </Dialog>
  );
}

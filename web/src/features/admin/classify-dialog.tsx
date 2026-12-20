import { useTranslation } from "react-i18next";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { ClassifyFields } from "@/features/admin/classify-fields";
import {
  classificationInput,
  rulingFromServerSuggestion,
  rulingFromSuggestion,
} from "@/features/admin/classify-dialog-model";
import type { RulingOffer } from "@/features/admin/classify-offer";
import { RulingLevelField } from "@/features/admin/ruling-level-field";
import { ToolDefinitionChange } from "@/features/admin/tool-definition-change";
import { useRulingForm } from "@/features/admin/use-ruling-form";
import { firstOfSeveral, useToolChange } from "@/features/admin/use-tool-change";
import { ToolRulings } from "@/features/admin/tool-rulings";
import { adminKeys, useClassifyTool, type Tool } from "@/features/admin/api";
import { RulingSuggestions } from "@/features/admin/ruling-suggestions";
import { problemMessage } from "@/lib/api/problem-message";

/**
 * The Curator's act, and the only way write access enters the platform.
 *
 * It is a dialog rather than an inline control on purpose: promoting a tool is
 * a decision somebody signs, and the reason is recorded next to it.
 */
export function ClassifyDialog({
  tool,
  tools,
  onClose,
  offer = "platform",
}: {
  tool: Tool | null;
  /** The catalogue, so the ruling can name the tool that undoes this one. */
  tools: Tool[];
  onClose: () => void;
  /** Which ruling the caller may record on this tool (NT-019). */
  offer?: RulingOffer;
}) {
  const { t } = useTranslation();
  const classify = useClassifyTool();
  const queryClient = useQueryClient();
  const { ruling, edit, fill, fromServer, level, switchLevel } = useRulingForm(tool, offer);
  const change = useToolChange(tool);
  const otherVersions = change.definitions?.others?.length ?? 0;
  // The server's word never rules on a version it may not describe (NT-024).
  const serverBlocked = fromServer && otherVersions > 0;

  if (!tool) return null;

  const reread = () => {
    void queryClient.invalidateQueries({ queryKey: adminKeys.all });
    onClose();
  };

  async function submit() {
    if (!tool || !change.settled || serverBlocked) return;
    try {
      // The versions the comparison showed, not the ones the list held before.
      const shown = change.compares
        ? { ...tool, alsoOffered: change.definitions?.others?.map((other) => other.digest) }
        : tool;
      const input = classificationInput(shown, ruling, level);
      if (!input) return;
      await classify.mutateAsync(input);
      toast.success(
        t("admin.classified", {
          tool: tool.toolId,
          effect: t(`effect.${ruling.effect}`),
        }),
      );
      onClose();
    } catch (error) {
      toast.error(problemMessage(error, t));
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[90vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="font-mono text-base">
            {tool.toolId}
          </DialogTitle>
          <DialogDescription>{t("admin.recordedInTrail")}</DialogDescription>
        </DialogHeader>

        {change.compares && (
          <ToolDefinitionChange change={change} first={firstOfSeveral(tool)} onMoved={reread} />
        )}

        {/* Gone, not greyed, once the form is about another definition: every
            control here would write over a review somebody just made. */}
        {!change.moved && (
          <>
            <ToolRulings tool={tool} canWithdraw={offer !== "owner" && change.settled} />

            <RulingSuggestions
              tool={tool}
              otherVersions={otherVersions}
              serverBlocked={serverBlocked}
              onPlatform={() => fill(rulingFromSuggestion(tool, ruling), false)}
              onServer={() => fill(rulingFromServerSuggestion(tool, ruling), true)}
            />

            <RulingLevelField offer={offer} level={level} onChange={switchLevel} />

            <ClassifyFields
              ruling={ruling}
              onChange={edit}
              tools={tools}
              self={tool.toolId}
            />
          </>
        )}

        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          {/* Refused until an effect is chosen, rather than defaulted to one.
              A disabled button asks the question again; a default answers it
              with whatever the form happened to hold. */}
          {!change.moved && (
            <Button
              onClick={() => void submit()}
              disabled={
                !change.settled ||
                serverBlocked ||
                classify.isPending ||
                classificationInput(tool, ruling, level) === null
              }
            >
              {t("admin.recordClassification")}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

import { useState } from "react";
import { useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { z } from "zod";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { DialogFooter } from "@/components/ui/dialog";
import { Form, FormControl, FormField, FormItem, FormLabel } from "@/components/ui/form";
import type { ConnectorInstanceDetail } from "@/features/integrations/api";
import type { ShareableArea } from "@/features/integrations/connectors/shared-areas-api";
import { SharedAreaChecks } from "@/features/integrations/connectors/shared-area-checks";
import { shareRefusal, type SharedAreasSaver } from "@/features/integrations/connectors/shared-areas-model";
import type { StrandedAgent } from "@/features/integrations/mcp/move-refusal";
import { StrandedAgents } from "@/features/integrations/mcp/stranded-agents";

const schema = z.object({ sharedWith: z.array(z.string()), strand: z.boolean() });
export type SharedAreasValues = z.infer<typeof schema>;

/**
 * The areas an instance is shared with, edited apart from its configuration
 * (NT-020). Removing an area where published agents use the tools is refused
 * by the server; the agents are listed, and the write goes ahead only once
 * somebody says to strand them.
 */
export function SharedAreasForm({
  detail,
  offered,
  onSave,
}: {
  detail: ConnectorInstanceDetail;
  offered: ShareableArea[];
  onSave: SharedAreasSaver;
}) {
  const { t } = useTranslation();
  const [stranded, setStranded] = useState<StrandedAgent[]>([]);
  const [refusal, setRefusal] = useState<string>();
  const form = useForm<SharedAreasValues>({
    resolver: zodResolver(schema),
    defaultValues: { sharedWith: detail.sharedWith ?? [], strand: false },
  });

  async function submit(values: SharedAreasValues) {
    setRefusal(undefined);
    try {
      await onSave(values);
    } catch (problem) {
      const answer = shareRefusal(problem, t);
      if ("stranded" in answer) setStranded(answer.stranded);
      else setRefusal(answer.message);
    }
  }

  return (
    <Form {...form}>
      <form id="shared-areas" onSubmit={form.handleSubmit(submit)} className="space-y-4">
        <SharedAreaChecks
          offered={offered}
          stored={detail.sharedWith ?? []}
          onChanged={() => {
            setStranded([]);
            form.setValue("strand", false);
          }}
        />
        {stranded.length > 0 && (
          <>
            <StrandedAgents
              agents={stranded}
              messages={{ heading: "connectors.shared.strandedHeading", hint: "connectors.shared.strandedHint" }}
            />
            <FormField
              control={form.control}
              name="strand"
              render={({ field }) => (
                <FormItem className="flex items-start gap-2">
                  <FormControl>
                    <Checkbox checked={field.value} onCheckedChange={(v) => field.onChange(v === true)} />
                  </FormControl>
                  <FormLabel className="font-normal">{t("connectors.shared.strand")}</FormLabel>
                </FormItem>
              )}
            />
          </>
        )}
        {refusal && <p role="alert" className="text-sm text-danger">{refusal}</p>}
      </form>
      <DialogFooter>
        <Button type="submit" form="shared-areas" disabled={form.formState.isSubmitting}>
          {t("common.save")}
        </Button>
      </DialogFooter>
    </Form>
  );
}

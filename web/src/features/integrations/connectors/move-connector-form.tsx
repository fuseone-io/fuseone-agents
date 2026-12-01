import { useState } from "react";
import { useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { z } from "zod";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { DialogFooter } from "@/components/ui/dialog";
import { Form, FormControl, FormField, FormItem, FormLabel } from "@/components/ui/form";
import { useMoveConnectorInstance } from "@/features/integrations/connectors/move-connector-api";
import {
  connectorMoveRefusal,
  moveTarget,
  targetPath,
} from "@/features/integrations/connectors/move-connector-model";
import type { StrandedAgent } from "@/features/integrations/mcp/move-refusal";
import { StrandedAgents } from "@/features/integrations/mcp/stranded-agents";
import { CompanyAreaFields } from "@/features/scope/company-area-fields";

const schema = z.object({
  scope: z.object({ company: z.string().min(1, "connectors.move.targetRequired"), area: z.string() }),
  strand: z.boolean(),
});
type MoveValues = z.infer<typeof schema>;

/**
 * Where the instance goes, against the revision read. When published agents
 * it reaches now would lose it, they are listed, and the move goes ahead only
 * once somebody says to strand them, for that target.
 */
export function MoveConnectorForm({ name, etag, onMoved }: { name: string; etag: string; onMoved: () => void }) {
  const { t } = useTranslation();
  const [stranded, setStranded] = useState<StrandedAgent[]>([]);
  const [refusal, setRefusal] = useState<string>();
  const move = useMoveConnectorInstance();
  const form = useForm<MoveValues>({
    resolver: zodResolver(schema),
    defaultValues: { scope: { company: "", area: "" }, strand: false },
  });

  async function submit(values: MoveValues) {
    setRefusal(undefined);
    try {
      await move.mutateAsync({ name, etag, target: moveTarget(values.scope), strand: values.strand });
      toast.success(t("connectors.move.moved", { scope: targetPath(values.scope, t) }));
      onMoved();
    } catch (problem) {
      const answer = connectorMoveRefusal(problem, t);
      if ("stranded" in answer) setStranded(answer.stranded);
      else setRefusal(answer.message);
    }
  }

  return (
    <Form {...form}>
      <form id="move-connector" onSubmit={form.handleSubmit(submit)} className="space-y-4">
        <FormField
          control={form.control}
          name="scope"
          render={({ field }) => (
            <div className="grid gap-3 sm:grid-cols-2">
              <CompanyAreaFields
                value={field.value}
                shape={{
                  idPrefix: "move-connector",
                  installation: true,
                  errors: { company: form.formState.errors.scope?.company?.message },
                }}
                onChange={(next) => {
                  // Agreeing to strand one target's agents is no word on another's.
                  setStranded([]);
                  setRefusal(undefined);
                  form.setValue("strand", false);
                  field.onChange(next);
                }}
              />
            </div>
          )}
        />
        {stranded.length > 0 && (
          <>
            <StrandedAgents
              agents={stranded}
              messages={{ heading: "connectors.move.strandedHeading", hint: "connectors.move.strandedHint" }}
            />
            <FormField
              control={form.control}
              name="strand"
              render={({ field }) => (
                <FormItem className="flex items-start gap-2">
                  <FormControl>
                    <Checkbox checked={field.value} onCheckedChange={(v) => field.onChange(v === true)} />
                  </FormControl>
                  <FormLabel className="font-normal">{t("connectors.move.strand")}</FormLabel>
                </FormItem>
              )}
            />
          </>
        )}
        {refusal && <p role="alert" className="text-sm text-danger">{refusal}</p>}
      </form>
      <DialogFooter>
        <Button type="submit" form="move-connector" disabled={move.isPending}>
          {t("connectors.move.submit")}
        </Button>
      </DialogFooter>
    </Form>
  );
}

import { zodResolver } from "@hookform/resolvers/zod";
import { useForm, type Resolver } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Form } from "@/components/ui/form";
import {
  PropertiesSheet,
  PropertiesSheetBody,
  PropertiesSheetFooter,
} from "@/components/shared/properties-sheet";
import { useActiveScope } from "@/features/scope/active-scope";
import { ConnectorIdentityFields } from "@/features/integrations/connectors/connector-identity-fields";
import { CloudflareFields } from "@/features/integrations/connectors/cloudflare-fields";
import {
  cloudflareInstanceDefaults,
  cloudflareInstancePayload,
  cloudflareInstanceSchema,
  type CloudflareInstanceValues,
} from "@/features/integrations/connectors/cloudflare-instance-model";
import type { ConnectorEditorProps } from "@/features/integrations/connectors/connector-editor-registry";
import { problemMessage } from "@/lib/api/problem-message";
import { useStaleRevision } from "@/hooks/use-stale-revision";

export function CloudflareInstanceForm({
  instance,
  onClose,
  onSave,
  revision,
}: ConnectorEditorProps) {
  const { t } = useTranslation();
  const stale = useStaleRevision(revision);
  const company = useActiveScope((s) => s.company);
  const area = useActiveScope((s) => s.area);
  const form = useForm<CloudflareInstanceValues>({
    // zod 4 types coerced fields' INPUT as unknown; these forms are typed by
    // their OUTPUT, which is also what every field submits. The cast states
    // that equality once instead of threading three generics through each
    // subcomponent.
    resolver: zodResolver(cloudflareInstanceSchema) as Resolver<CloudflareInstanceValues>,
    mode: "onChange",
    defaultValues: cloudflareInstanceDefaults(instance, company, area),
  });

  async function submit(values: CloudflareInstanceValues) {
    const input = cloudflareInstancePayload(
      values,
      instance?.hasToken === true,
    );
    if (!input) {
      form.setError("token", { message: "connectors.tokenRequired" });
      return;
    }
    try {
      await onSave(input);
      toast.success(t("connectors.instanceSaved"));
      onClose();
    } catch (error) {
      if (!stale.refused(error)) toast.error(problemMessage(error, t));
    }
  }

  return (
    <PropertiesSheet
      open
      onOpenChange={(open) => !open && onClose()}
      title={
        instance ? t("connectors.editInstance") : t("connectors.newCloudflare")
      }
      description={t("connectors.cloudflareSheetHint")}
    >
      <Form {...form}>
        <form
          onSubmit={form.handleSubmit(submit)}
          className="flex min-h-0 flex-1 flex-col"
        >
          <PropertiesSheetBody className="space-y-4">
            {stale.notice}
            <ConnectorIdentityFields
              editing={instance !== null}
              connector="cloudflare"
            />
            <CloudflareFields hasToken={instance?.hasToken === true} />
          </PropertiesSheetBody>
          <PropertiesSheetFooter>
            <Button type="button" variant="outline" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button type="submit" disabled={form.formState.isSubmitting}>
              {t("common.save")}
            </Button>
          </PropertiesSheetFooter>
        </form>
      </Form>
    </PropertiesSheet>
  );
}

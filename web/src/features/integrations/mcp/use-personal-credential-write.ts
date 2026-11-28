import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { problemMessage } from "@/lib/api/problem-message";
import { useDeleteMCPUserCredential, usePutMCPUserCredential } from "@/features/integrations/api";
import type { ChosenCredential } from "@/features/integrations/mcp/choice-credential";

/** The person's own credential for one server, written or removed; each says whether it held. */
export type PersonalCredentialWrite = {
  save: (input: ChosenCredential) => Promise<boolean>;
  revoke: () => Promise<boolean>;
  pending: boolean;
};

export function usePersonalCredentialWrite(server: string): PersonalCredentialWrite {
  const { t } = useTranslation();
  const put = usePutMCPUserCredential();
  const remove = useDeleteMCPUserCredential();

  async function save(input: ChosenCredential) {
    try {
      await put.mutateAsync({ name: server, ...input });
      toast.success(t("mcp.personalCredentialSaved"));
      return true;
    } catch (problem) {
      toast.error(problemMessage(problem, t));
      return false;
    }
  }

  async function revoke() {
    try {
      await remove.mutateAsync(server);
      toast.success(t("mcp.personalCredentialRemoved"));
      return true;
    } catch (problem) {
      toast.error(problemMessage(problem, t));
      return false;
    }
  }

  return { save, revoke, pending: put.isPending || remove.isPending };
}

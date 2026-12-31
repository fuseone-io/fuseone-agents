import { Plus } from "lucide-react";
import { useId, useState, type KeyboardEvent } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { BindablePersonSelect } from "@/features/channels/bindable-person-select";
import {
  useBindConversationIdentity,
  useOfferedPerson,
  useUnbindConversationIdentity,
} from "@/features/channels/api";
import { IdentityChips } from "@/features/channels/channel-identity-pills";
import { problemMessage } from "@/lib/api/problem-message";
import type { components } from "@/lib/api/schema.gen";

type Identity = components["schemas"]["ChannelIdentity"];

/**
 * The links of one conversation and the form that adds one, on a connection
 * the caller may change.
 */
export function ConversationLinks({
  channel,
  conversation,
  identities,
}: {
  channel: string;
  conversation: string;
  identities: Identity[];
}) {
  const { t } = useTranslation();
  const headingId = useId();
  const [account, setAccount] = useState("");
  const [principal, setPrincipal] = useState("");
  const offered = useOfferedPerson(channel, principal);
  const bind = useBindConversationIdentity();
  const unbind = useUnbindConversationIdentity();

  async function link() {
    try {
      await bind.mutateAsync({
        channel,
        conversation,
        account: account.trim(),
        principal,
      });
      setAccount("");
      setPrincipal("");
      toast.success(t("channels.bound"));
    } catch (error) {
      toast.error(problemMessage(error, t));
    }
  }

  // The section sits inside the conversation's form: Enter here would save
  // the form, not link the account.
  function holdEnter(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key === "Enter") event.preventDefault();
  }

  return (
    <section aria-labelledby={headingId} className="space-y-2 rounded-md border p-3">
      <h3 id={headingId} className="text-sm font-medium">
        {t("channels.conversationLinkedAccounts")}
      </h3>
      <p className="text-xs text-muted-foreground">
        {t("channels.conversationLinkedAccountsExplains")}
      </p>
      {identities.length > 0 && (
        <IdentityChips
          identities={identities}
          onRemove={(id) =>
            unbind.mutate(
              { channel, conversation, account: id.account },
              { onError: (error) => toast.error(problemMessage(error, t)) },
            )
          }
        />
      )}
      <div className="flex flex-wrap items-center gap-2">
        <Input
          value={account}
          onChange={(event) => setAccount(event.target.value)}
          onKeyDown={holdEnter}
          placeholder="U0123ABCDEF"
          aria-label={t("channels.account")}
          className="h-8 w-36 font-mono"
        />
        <BindablePersonSelect
          channel={channel}
          value={principal}
          onChange={setPrincipal}
        />
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={!account.trim() || !offered || bind.isPending}
          onClick={() => void link()}
        >
          <Plus className="size-3.5" aria-hidden />
          {t("channels.bind")}
        </Button>
      </div>
    </section>
  );
}

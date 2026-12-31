import { Plus } from "lucide-react";
import { useId, useState, type KeyboardEvent } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { usePeople } from "@/features/admin/people-api";
import {
  useBindConversationIdentity,
  useChannels,
  useUnbindConversationIdentity,
} from "@/features/channels/api";
import { IdentityChips } from "@/features/channels/channel-identity-pills";
import { problemMessage } from "@/lib/api/problem-message";

/**
 * The accounts that speak for somebody in this conversation only.
 *
 * Read from the list, not from the copy the form was opened with, so a link
 * made here shows at once. The connection's own links are not listed: they
 * reach every conversation and are shown on the connection's card.
 */
export function ConversationIdentities({
  channel,
  conversation,
}: {
  channel: string;
  conversation: string;
}) {
  const { t } = useTranslation();
  const headingId = useId();
  const [account, setAccount] = useState("");
  const [principal, setPrincipal] = useState("");
  const people = usePeople().data?.items ?? [];
  const listed = useChannels().data?.items?.find((one) => one.name === channel);
  const identities =
    listed?.conversations?.find((one) => one.id === conversation)?.identities ??
    [];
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

  // A connection the caller cannot change carries no links, and the server
  // refuses one made from here.
  if (listed?.editable === false) return null;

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
        <Select value={principal} onValueChange={setPrincipal}>
          <SelectTrigger className="h-8 min-w-36 flex-1" aria-label={t("channels.person")}>
            <SelectValue placeholder={t("channels.pickPerson")} />
          </SelectTrigger>
          <SelectContent>
            {people.map((person) => (
              <SelectItem key={person.id} value={person.id}>
                {person.display}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={!account.trim() || !principal || bind.isPending}
          onClick={() => void link()}
        >
          <Plus className="size-3.5" aria-hidden />
          {t("channels.bind")}
        </Button>
      </div>
    </section>
  );
}

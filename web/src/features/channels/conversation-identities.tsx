import { useChannels } from "@/features/channels/api";
import { ConversationLinks } from "@/features/channels/conversation-identity-links";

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
  const listed = useChannels().data?.items?.find((one) => one.name === channel);
  // Only on a connection the caller may change, read as such: one they only
  // inherit carries no links, takes none, and its people are not theirs to
  // read, so nothing below is asked for it.
  if (listed?.editable !== true) return null;
  return (
    <ConversationLinks
      channel={channel}
      conversation={conversation}
      identities={
        listed.conversations?.find((one) => one.id === conversation)
          ?.identities ?? []
      }
    />
  );
}

import { MessageSquare, Search } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  EmptyState,
  ErrorState,
  LoadingRows,
} from "@/components/shared/states";
import { useChannels } from "@/features/channels/api";
import { useInActiveScope } from "@/features/scope/in-active-scope";
import { useActiveScope } from "@/features/scope/active-scope";
import { channelInScope } from "@/features/channels/channel-in-scope";
import { ChannelCard } from "@/features/channels/channel-card";
import { ChannelEditor } from "@/features/channels/channel-editor";
import { ConversationForm } from "@/features/channels/conversation-form";
import { ChannelsToolbar } from "@/features/channels/channels-toolbar";
import {
  type ChannelView,
  visibleChannels,
} from "@/features/channels/channel-model";
import type { components } from "@/lib/api/schema.gen";

type Channel = components["schemas"]["Channel"];
type Conversation = components["schemas"]["ChannelConversation"];
type ConversationDialog = {
  channel: string;
  conversation?: Conversation;
};

/**
 * Where runs report.
 *
 * Beside the tool servers and the model providers because it is the same job —
 * what this installation is connected to — and unlike either of those, nothing
 * here grants an agent any new ability. A channel is somewhere runs speak, and
 * nothing it says comes back.
 */
export function ChannelsTab({ canAdd = true }: { canAdd?: boolean }) {
  const { t } = useTranslation();
  const { data, isLoading, error, refetch } = useChannels();
  const [editing, setEditing] = useState<Channel | null | undefined>(undefined);
  const [conversationDialog, setConversationDialog] =
    useState<ConversationDialog | null>(null);
  const [query, setQuery] = useState("");
  const [view, setView] = useState<ChannelView>("all");

  // The connections of the scope the console is reading, and what it
  // inherits, each with only the conversations that scope reaches.
  const company = useActiveScope((state) => state.company);
  const area = useActiveScope((state) => state.area);
  const channels = useInActiveScope(data?.items ?? []).map((channel) =>
    channelInScope(channel, { company, area }),
  );
  const shownChannels = visibleChannels(channels, query, view);

  if (isLoading) return <LoadingRows rows={3} />;
  if (error) return <ErrorState error={error} onRetry={() => void refetch()} />;

  return (
    <>
      <section className="flex flex-col gap-3">
        <ChannelsToolbar
          query={query}
          view={view}
          onQuery={setQuery}
          onView={setView}
          // Offered only to whoever may connect one somewhere (NT-019).
          onAdd={canAdd ? () => setEditing(null) : undefined}
        />

        {channels.length === 0 ? (
          <EmptyState
            icon={<MessageSquare className="size-6" />}
            title={t("channels.none")}
            hint={t("channels.noneHint")}
          />
        ) : shownChannels.length === 0 ? (
          <EmptyState
            icon={<Search className="size-6" />}
            title={t("channels.noMatches")}
            hint={t("channels.noMatchesHint")}
          />
        ) : (
          shownChannels.map((channel) => (
            <ChannelCard
              key={channel.name}
              channel={channel}
              query={query}
              view={view}
              onEdit={() => setEditing(channel)}
              onAddConversation={() =>
                setConversationDialog({ channel: channel.name })
              }
              onEditConversation={(conversation) =>
                setConversationDialog({ channel: channel.name, conversation })
              }
            />
          ))
        )}
      </section>

      {editing !== undefined && (
        <ChannelEditor
          channel={editing}
          kinds={data?.kinds ?? []}
          onClose={() => setEditing(undefined)}
        />
      )}
      {conversationDialog && (
        <ConversationForm
          key={`${conversationDialog.channel}/${
            conversationDialog.conversation?.id ?? "new"
          }`}
          channel={conversationDialog.channel}
          conversation={conversationDialog.conversation}
          taken={conversationIds(data?.items, conversationDialog.channel)}
          onClose={() => setConversationDialog(null)}
        />
      )}
    </>
  );
}

// The conversations a connection already has, as this read shows them: adding
// one of them again would replace it rather than add one.
function conversationIds(items: Channel[] | undefined, channel: string) {
  return items?.find((one) => one.name === channel)?.conversations?.map((one) => one.id) ?? [];
}

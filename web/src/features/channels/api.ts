import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { storedScope } from "@/features/integrations/api";
import { api, unwrap } from "@/lib/api/client";
import { ifMatch, revised, revisionReads } from "@/lib/api/revision";
import type { components } from "@/lib/api/schema.gen";

export const channelKeys = {
  all: ["channels"] as const,
  detail: (name: string) => ["channels", "detail", name] as const,
};

/**
 * One connection as it is stored now, with the revision a write over it
 * answers. The revision also names its conversations and identities.
 */
export async function readChannel(name: string) {
  return revised(
    await api.GET("/admin/channels/{name}", { params: { path: { name } } }),
  );
}

/** One connection, read by name where it is edited, and again on every mount. */
export function useChannelRevision(name: string | undefined) {
  return useQuery({
    queryKey: channelKeys.detail(name ?? ""),
    queryFn: () => readChannel(name!),
    enabled: Boolean(name),
    ...revisionReads,
  });
}

/** The connections runs report through, with the conversations inside them. */
export function useChannels(enabled = true) {
  return useQuery({
    queryKey: channelKeys.all,
    queryFn: async () => unwrap(await api.GET("/admin/channels")),
    enabled,
    refetchInterval: 10_000,
    refetchIntervalInBackground: false,
  });
}

export interface ChannelInput {
  name: string;
  kind: "slack";
  workspace?: string;
  deliveryMode?: "http" | "socket";
  /** Omitted keeps the stored one: correcting a name must not demand
   *  re-entering a secret nobody has to hand. */
  token?: string;
  appToken?: string;
  signingSecret?: string;
  enabled?: boolean;
  /** The revision this write answers; connecting a new one has none. */
  etag?: string;
  /** Where the connection is stored (NT-019). Absent is the installation. */
  scope?: Pick<components["schemas"]["Channel"], "scopeKind" | "company" | "area">;
}

export function useSaveChannel() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async ({ name, etag, scope, ...body }: ChannelInput) =>
      unwrap(
        await api.PUT("/admin/channels/{name}", {
          params: { path: { name }, header: ifMatch(etag) },
          body: { ...body, ...storedScope(scope ?? {}) },
        }),
      ),
    onSuccess: () =>
      void client.invalidateQueries({ queryKey: channelKeys.all }),
  });
}

export function useDeleteChannel() {
  const client = useQueryClient();
  return useMutation({
    // The revision a removal answers is required: removing a connection also
    // removes its conversations, which an older read may not have shown.
    mutationFn: async ({ name, etag }: { name: string; etag: string }) =>
      unwrap(
        await api.DELETE("/admin/channels/{name}", {
          params: { path: { name }, header: ifMatch(etag) },
        }),
      ),
    onSuccess: () =>
      void client.invalidateQueries({ queryKey: channelKeys.all }),
  });
}

export interface ConversationInput {
  channel: string;
  conversation: string;
  company: string;
  area?: string;
  label?: string;
  mode?: "mentions" | "watch" | "both" | "announce" | "ticket";
  threadContext?: boolean;
  attachments?: boolean;
  directApprovals?: boolean;
  finishedAnswerOnly?: boolean;
  formattedAnswers?: boolean;
  allowedMentions?: { id: string; label?: string }[];
  sources?: string[];
  agent?: string;
  runAs?: string;
  ticket?: {
    openFrom: "linked_users" | "marked_threads";
    rootFrom?: string;
    reviewIn?: string;
    closesOn?: string[];
    addressFrom: string;
    patterns: string[];
  };
  wants?: ("parked" | "failed" | "finished" | "drifted" | "notice")[];
}

export function useSaveConversation() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async ({ channel, conversation, ...body }: ConversationInput) =>
      unwrap(
        await api.PUT("/admin/channels/{name}/conversations/{conversation}", {
          params: { path: { name: channel, conversation } },
          body,
        }),
      ),
    onSuccess: () =>
      void client.invalidateQueries({ queryKey: channelKeys.all }),
  });
}

export function useDeleteConversation() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (input: { channel: string; conversation: string }) =>
      unwrap(
        await api.DELETE(
          "/admin/channels/{name}/conversations/{conversation}",
          {
            params: {
              path: { name: input.channel, conversation: input.conversation },
            },
          },
        ),
      ),
    onSuccess: () =>
      void client.invalidateQueries({ queryKey: channelKeys.all }),
  });
}

/**
 * Posts one message saying what it is.
 *
 * The alternative to this button is configuring a channel and then waiting for
 * a run to park to find out whether the bot was ever invited — and a
 * notification that silently goes nowhere is the failure the whole feature
 * exists to avoid.
 */
export function useTestConversation() {
  return useMutation({
    mutationFn: async (input: { channel: string; conversation: string }) =>
      unwrap(
        await api.POST(
          "/admin/channels/{name}/conversations/{conversation}/test",
          {
            params: {
              path: { name: input.channel, conversation: input.conversation },
            },
          },
        ),
      ),
  });
}

/**
 * The conversations this connection can be pointed at.
 *
 * Only the ones the bot is already in, so choosing from it cannot produce a
 * configuration that saves cleanly and delivers nothing. A failure here is
 * usually an app granted `chat:write` and not `channels:read`. An empty list
 * is usually a bot that was not invited after the scopes were granted. The
 * screen names both instead of rendering a picker with no choices.
 */
export function useAvailableConversations(channel: string) {
  return useQuery({
    queryKey: [...channelKeys.all, "available", channel] as const,
    queryFn: async () =>
      unwrap(
        await api.GET("/admin/channels/{name}/available", {
          params: { path: { name: channel } },
        }),
      ),
    retry: false,
  });
}

export function useAgentsForScope(scope: string) {
  const [company = "", area = ""] = scope.split("/");
  return useQuery({
    queryKey: [...channelKeys.all, "agents", company, area] as const,
    queryFn: async () =>
      unwrap(
        await api.GET("/agents", {
          params: {
            query: { company, area: area || undefined, allVersions: false },
          },
        }),
      ),
    // Never for the scope above every company. Reading agents there needs
    // authority almost nobody holds, so the request answers 403 and paints an
    // error on a screen where the field is not even shown.
    //
    // No test accuses this line today: the only caller is a field the form
    // unmounts for that scope, so removing the guard changes nothing that can
    // be observed. It stays because the guard belongs where the request is
    // built — the next screen to call this hook will not know to hide it.
    enabled: company !== "" && company !== "*",
  });
}

export interface BindingInput {
  channel: string;
  account: string;
  principal: string;
}

/**
 * Says who a channel account is.
 *
 * The most consequential thing configured on this screen: it grants that
 * person's authority to whoever holds the account, and nothing downstream can
 * tell the difference. Explicit on purpose — no matching on email, no
 * inferring from a display name.
 */
export function useBindIdentity() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async ({ channel, account, principal }: BindingInput) =>
      unwrap(
        await api.PUT("/admin/channels/{name}/identities/{account}", {
          params: { path: { name: channel, account } },
          body: { principal },
        }),
      ),
    onSuccess: () =>
      void client.invalidateQueries({ queryKey: channelKeys.all }),
  });
}

export function useUnbindIdentity() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (input: { channel: string; account: string }) =>
      unwrap(
        await api.DELETE("/admin/channels/{name}/identities/{account}", {
          params: { path: { name: input.channel, account: input.account } },
        }),
      ),
    onSuccess: () =>
      void client.invalidateQueries({ queryKey: channelKeys.all }),
  });
}

export interface ConversationBindingInput extends BindingInput {
  conversation: string;
}

/**
 * Says who a channel account is in one conversation only. The person may ask
 * there, and decide there if they may approve, and nowhere else on the
 * connection: the link is stored at the conversation's address.
 */
export function useBindConversationIdentity() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (input: ConversationBindingInput) =>
      unwrap(
        await api.PUT(
          "/admin/channels/{name}/conversations/{conversation}/identities/{account}",
          {
            params: { path: conversationPath(input) },
            body: { principal: input.principal },
          },
        ),
      ),
    onSuccess: () =>
      void client.invalidateQueries({ queryKey: channelKeys.all }),
  });
}

export function useUnbindConversationIdentity() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (input: Omit<ConversationBindingInput, "principal">) =>
      unwrap(
        await api.DELETE(
          "/admin/channels/{name}/conversations/{conversation}/identities/{account}",
          { params: { path: conversationPath(input) } },
        ),
      ),
    onSuccess: () =>
      void client.invalidateQueries({ queryKey: channelKeys.all }),
  });
}

function conversationPath(input: Omit<ConversationBindingInput, "principal">) {
  return {
    name: input.channel,
    conversation: input.conversation,
    account: input.account,
  };
}

/**
 * Who a link on this connection, or in one of its conversations, may name:
 * answered to whoever may link there, which the directory itself is not.
 */
export function useBindablePeople(channel: string) {
  return useQuery({
    queryKey: [...channelKeys.all, channel, "bindable-people"],
    queryFn: async () =>
      unwrap(
        await api.GET("/admin/channels/{name}/bindable-people", {
          params: { path: { name: channel } },
        }),
      ),
  });
}

/**
 * Whether the person chosen is one the picker shows now. A list that failed
 * to read again keeps its last answer, and the picker hides: a choice made
 * before is then nobody on screen, and no link names them.
 */
export function useOfferedPerson(channel: string, principal: string) {
  const { data, error } = useBindablePeople(channel);
  return (
    !error &&
    principal !== "" &&
    (data?.items ?? []).some((one) => one.id === principal)
  );
}

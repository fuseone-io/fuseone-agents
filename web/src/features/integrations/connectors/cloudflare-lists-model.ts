import { z } from "zod";
import type {
  ConnectorCloudflareConfig,
  ConnectorCloudflareList,
} from "@/features/integrations/api";
import { connectorInstanceName } from "@/features/integrations/connectors/connector-instance-model";

// The server's own shape for an account or list id.
export const cloudflareIdPattern = /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/;

// What Cloudflare holds in one list outside Enterprise plans, and on any plan.
export const defaultCloudflareMaxEntries = 10000;
const maxCloudflareMaxEntries = 500000;
export const maxCloudflareLists = 16;

const prefix = (max: number) =>
  z.coerce
    .number()
    .int("connectors.cloudflareListPrefixInvalid")
    .min(0, "connectors.cloudflareListPrefixInvalid")
    .max(max, "connectors.cloudflareListPrefixInvalid");

export const cloudflareListSchema = z.object({
  name: z.string().regex(connectorInstanceName, "connectors.cloudflareListNameInvalid"),
  listId: z.string().regex(cloudflareIdPattern, "connectors.listIdInvalid"),
  role: z.enum(["allow", "reference"]),
  // Zero is the server's default: /16 for IPv4 and /32 for IPv6.
  minPrefixV4: prefix(32),
  minPrefixV6: prefix(128),
});

export const cloudflareListsFields = {
  lists: z
    .array(cloudflareListSchema)
    .max(maxCloudflareLists, "connectors.cloudflareListsTooMany"),
  // Zero is an empty field: the default, or the stored size kept.
  maxEntries: z.coerce
    .number()
    .int("connectors.cloudflareMaxEntriesInvalid")
    .min(0, "connectors.cloudflareMaxEntriesInvalid")
    .max(maxCloudflareMaxEntries, "connectors.cloudflareMaxEntriesInvalid"),
  hadMaxEntries: z.boolean(),
};

export type CloudflareListValues = z.infer<typeof cloudflareListSchema>;

type Issue = { path: (string | number)[]; message: string };

/**
 * The conflicts no single row can see: a name or an id taken twice, the
 * reserved name, the block list's own id. The server refuses each of them;
 * saying so beside the row saves a round trip that would name only one.
 */
export function cloudflareListIssues(
  lists: CloudflareListValues[],
  blockListId: string,
): Issue[] {
  const names = new Set(["block"]);
  const ids = new Set([blockListId.trim()]);
  const issues: Issue[] = [];
  lists.forEach((list, index) => {
    if (names.has(list.name.trim())) {
      issues.push({ path: ["lists", index, "name"], message: "connectors.cloudflareListNameTaken" });
    }
    if (ids.has(list.listId.trim())) {
      issues.push({ path: ["lists", index, "listId"], message: "connectors.cloudflareListIdTaken" });
    }
    names.add(list.name.trim());
    ids.add(list.listId.trim());
  });
  return issues;
}

export function cloudflareListsDefaults(cfg: ConnectorCloudflareConfig | undefined) {
  return {
    lists: (cfg?.lists ?? []).map((list) => ({
      name: list.name,
      listId: list.listId,
      role: list.role,
      minPrefixV4: list.minPrefixV4 ?? 0,
      minPrefixV6: list.minPrefixV6 ?? 0,
    })),
    maxEntries: cfg?.maxEntries ?? 0,
    hadMaxEntries: cfg?.maxEntries !== undefined,
  };
}

/**
 * The lists are always sent: the screen showed the stored ones, so what it
 * holds is what the instance should have, none included. The size is sent when
 * typed; cleared after it was stored, it goes back to the default explicitly,
 * because the API keeps a size that is merely left out.
 */
export function applyCloudflareLists(
  cfg: ConnectorCloudflareConfig,
  values: { lists: CloudflareListValues[]; maxEntries: number; hadMaxEntries: boolean },
) {
  cfg.lists = values.lists.map(cloudflareListPayload);
  if (values.maxEntries > 0) cfg.maxEntries = values.maxEntries;
  else if (values.hadMaxEntries) cfg.maxEntries = defaultCloudflareMaxEntries;
}

function cloudflareListPayload(list: CloudflareListValues): ConnectorCloudflareList {
  const out: ConnectorCloudflareList = {
    name: list.name.trim(),
    listId: list.listId.trim(),
    role: list.role,
  };
  // A reference list is only read; a minimum on it would mean nothing.
  if (list.role === "allow" && list.minPrefixV4 > 0) out.minPrefixV4 = list.minPrefixV4;
  if (list.role === "allow" && list.minPrefixV6 > 0) out.minPrefixV6 = list.minPrefixV6;
  return out;
}

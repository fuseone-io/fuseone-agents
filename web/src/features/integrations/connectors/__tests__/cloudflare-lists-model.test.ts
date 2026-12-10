import { describe, expect, it } from "vitest";
import {
  cloudflareInstanceDefaults,
  cloudflareInstancePayload,
  cloudflareInstanceSchema,
  type CloudflareInstanceValues,
} from "@/features/integrations/connectors/cloudflare-instance-model";
import type { ConnectorInstance } from "@/features/integrations/api";

const stored: ConnectorInstance = {
  name: "edge",
  connector: "cloudflare",
  enabled: true,
  scopeKind: "area",
  company: "acme",
  area: "platform",
  hasToken: true,
  editable: true,
  cloudflare: {
    accountId: "acct1234",
    listId: "block5678",
    maxEntries: 50000,
    lists: [
      { name: "partners", listId: "allow9999", role: "allow", minPrefixV4: 22 },
      { name: "exceptions", listId: "ref1111", role: "reference" },
    ],
  },
};

function values(over: Partial<CloudflareInstanceValues> = {}) {
  return { ...cloudflareInstanceDefaults(stored, "acme", "platform"), ...over };
}

function body(v: CloudflareInstanceValues) {
  return cloudflareInstancePayload(v, true)?.body.cloudflare;
}

describe("the cloudflare extra lists in the instance model", () => {
  it("round-trips the stored lists and size exactly", () => {
    expect(body(values())).toMatchObject({
      maxEntries: 50000,
      lists: [
        { name: "partners", listId: "allow9999", role: "allow", minPrefixV4: 22 },
        { name: "exceptions", listId: "ref1111", role: "reference" },
      ],
    });
  });

  it("sends an empty set when every list was removed, so the server drops them", () => {
    expect(body(values({ lists: [] }))?.lists).toEqual([]);
  });

  it("never sends a minimum for a reference list, which only reads", () => {
    const lists = values().lists.map((list) => ({ ...list, minPrefixV4: 24 }));
    expect(body(values({ lists }))?.lists?.[1]).toEqual({
      name: "exceptions",
      listId: "ref1111",
      role: "reference",
    });
  });

  it("sends the default size when a stored size is cleared, never nothing", () => {
    expect(body(values({ maxEntries: 0 }))?.maxEntries).toBe(10000);
  });

  it("sends no size for an instance that never had one", () => {
    const fresh = cloudflareInstanceDefaults(null, "acme", "platform");
    expect(fresh.maxEntries).toBe(0);
    expect(
      cloudflareInstancePayload({ ...fresh, name: "edge", accountId: "a1", listId: "b1", token: "t" }, false)
        ?.body.cloudflare?.maxEntries,
    ).toBeUndefined();
  });
});

describe("what the extra lists refuse on screen", () => {
  const partners = { name: "partners", listId: "allow9999", role: "allow" as const, minPrefixV4: 0, minPrefixV6: 0 };
  const refused: Record<string, Partial<CloudflareInstanceValues>> = {
    "the reserved name block": { lists: [{ ...partners, name: "block" }] },
    "a repeated name": { lists: [partners, { ...partners, listId: "other1" }] },
    "the block list's own id": { lists: [{ ...partners, listId: "block5678" }] },
    "a repeated list id": { lists: [partners, { ...partners, name: "others" }] },
    "an invalid list id": { lists: [{ ...partners, listId: "-bad" }] },
    "an impossible ipv4 minimum": { lists: [{ ...partners, minPrefixV4: 33 }] },
    "an impossible ipv6 minimum": { lists: [{ ...partners, minPrefixV6: 129 }] },
    "more than sixteen lists": {
      lists: Array.from({ length: 17 }, (_, i) => ({ ...partners, name: `l${i}`, listId: `id${i}` })),
    },
    "a size past what Cloudflare holds": { maxEntries: 500001 },
  };
  for (const [name, over] of Object.entries(refused)) {
    it(`refuses ${name}`, () => {
      expect(cloudflareInstanceSchema.safeParse(values(over)).success).toBe(false);
    });
  }

  it("accepts sixteen distinct lists and the largest size", () => {
    const lists = Array.from({ length: 16 }, (_, i) => ({ ...partners, name: `l${i}`, listId: `id${i}` }));
    expect(cloudflareInstanceSchema.safeParse(values({ lists, maxEntries: 500000 })).success).toBe(true);
  });
});

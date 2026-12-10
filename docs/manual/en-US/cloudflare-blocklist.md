---
title: Cloudflare block list
summary: Let an agent block an attacker at the Cloudflare edge, inside guards that live in code and blocks that expire by design.
section: integrations
tags: cloudflare, firewall, block list, security, connector
order: 19
---

# Cloudflare block list

The connector gives an agent one narrow power: add an attacker's address to
one Cloudflare IP list that a firewall rule already blocks at the edge. It
writes that list and nothing else — never rules, zones or DNS — and the
guards that bound it live in the platform's code, not in any prompt.

## The design around it

The connector is one piece of a three-part design; the other two live in the
operator's own infrastructure:

1. **A firewall rule** in the Cloudflare account with the expression
   `ip.src in $your_list → Block`. The rule is managed wherever the operator
   manages Cloudflare (Terraform, dashboard); the connector never touches it.
2. **This connector**, which adds entries to the list the rule reads.
3. **An expiry job** the operator runs (a cron anywhere), which deletes
   entries whose comment says they are old enough. Blocks made here are
   temporary by design: a mistaken one undoes itself, and a real attacker who
   returns is simply blocked again.

## The comment contract

Every entry the connector writes carries the comment

```
fuseone:auto:<RFC3339 timestamp> <reason>
```

The timestamp is what the expiry job trusts; the reason is the agent's own
words, flattened to one line and capped. An entry without the `fuseone:auto:`
prefix was added by a person, and neither this connector nor the expiry job
should ever touch it.

## What block_ip refuses, in code

- Anything that is not one literal IP address: a CIDR, a hostname, junk.
- Private, loopback, link-local, multicast and unspecified addresses —
  unconditionally; no configuration reopens them.
- The instance's **protected ranges**: CIDRs the operator lists for the
  installation's own egress and for anonymizer ranges whose addresses are
  shared by many real clients.
- The address when the day's automatic entries already reached the
  instance's **daily ceiling** — counted from the list itself.

An address already on the list returns success without a second write, so the
list never grows duplicates. Every refusal is a clean failed tool call with a
code the run records.

`unblock_ip` is the other direction, under the strictest guard of all: it
removes **only entries the connector itself wrote** — the `fuseone:auto:`
comment. A person's entry, or a person's wider range covering the address,
is a person's decision: the call is refused and the address stays blocked.
An address not on the list is already in the desired state and succeeds
saying so. And removing protection always carries a human decision's
identity: an unblock whose call no click and no standing mandate released
is refused in code, whatever an allow policy said — each removal is named,
counted and capped by its decision path.

## Configuring an instance

Integrations → Connectors → New Cloudflare block list. Account ID and List ID
name the one list; the API token is sealed on save and never returned — the
card only says whether one is stored. The token needs exactly one Cloudflare
permission: editing account filter lists. Give it nothing else, and the
instruction "write only the list" stops being a promise.

## Governance

`cloudflare.<instance>.block_ip` is a write effect. By default no approval
card is raised — the use case is the night shift no human is awake for — but
a policy can require one, and a policy with reach "agents" can hand the tool
to exactly one agent. The run's ledger records every block and every refusal
either way.

## Extra lists: allow and reference

An instance can also name further IP lists of the same account, each with a
role:

- **allow** — the connector adds entries a decision released, such as a
  partner's addresses, and can remove the ones it added;
- **reference** — the connector only reads it, such as an exception list.

The block list stays the instance's List ID, and nothing about it changes.
An instance that names no extra list is offered exactly the three block
tools above.

On the console, the instance's sheet (Integrations → Connectors) has an
**Extra lists** section: add a row per list with its name, its List ID and
its role, and for an allow list the widest IPv4 and IPv6 range it accepts:
/24 refuses a /23 and accepts a /24, a /25 and anything narrower (empty means
/16 and /32). A new row starts as a reference list. **Largest
list size** sets `maxEntries`; empty means 10000. Saving the sheet sends the
lists it shows, so removing every row removes them.

Through the API they are the `cloudflare.lists` and `cloudflare.maxEntries`
fields of the instance:

```json
"lists": [
  { "name": "partners", "listId": "<id>", "role": "allow", "minPrefixV4": 16, "minPrefixV6": 32 },
  { "name": "exceptions", "listId": "<id>", "role": "reference" }
],
"maxEntries": 50000
```

An API save that omits `lists` keeps the stored ones; an empty array removes
them. A list cannot
reuse the block list's ID and the name `block` is reserved. The token's one
permission, editing account filter lists, already reaches every list of the
account; which of them the connector touches is this configuration's to say.

`maxEntries` is the most entries any list of the instance may hold and still
be read whole: 10000 when absent, the limit outside Enterprise plans, and at
most 500000. Every tool that reads a list whole (the block tools, `check_ip`,
`allow_ips`, `remove_allowed`) fails with `connector_list_too_large` on a list
past it instead of reading it in part, and so does an `allow_ips` call that
would grow the list past it. `list_entries` is the exception: it reads one
page per call and pages a list of any size. Raise `maxEntries` on an
Enterprise account whose lists hold more. A save that omits it keeps the
stored value.

`check_ip` without `list` reads every list of the instance whole, one after
another: with the default size that is up to 20 requests per list. With large
lists, name the one to look in.

With extra lists the instance also offers:

| Tool | Effect | What it does |
|---|---|---|
| `list_entries` | read | Reads one page (up to 500) of one extra list with its comments, and the `nextCursor` to the next |
| `check_ip` | read | Says which lists, the block list included, hold an address or a range covering it; `list` narrows it to one, `block` for the block list |
| `allow_ips` | write | Adds up to 10000 addresses and CIDR ranges to an allow list in one call |
| `remove_allowed` | write | Removes one entry carrying the connector's comment from an allow list |

What `allow_ips` refuses, in code:

- the whole call when one entry is not an address or CIDR, overlaps IANA
  special-purpose space (private, shared, loopback, link-local, documentation,
  benchmarking, reserved, NAT64 and the like) or multicast, or is wider than
  the list's minimum (`/16` for IPv4 and `/32` for IPv6 unless configured).
  Nothing is written: what a person approved is exactly what goes in;
- a call with more than 10000 entries, under a click or a standing approval
  alike. A standing approval's daily ceiling counts calls, not entries, so
  this is what bounds how much one approval opens;
- any call that no click and no standing approval released. Opening access
  carries a decision's identity, as removing a block does.

A call goes in one request, because Cloudflare keeps one pending bulk
operation per account; a CSV past 10000 lines goes in several calls. Entries
the list already covers are skipped and reported. Entries are written with
the comment `fuseone:allow:<RFC3339 timestamp> <reason>` and do not expire:
the expiry job prunes only `fuseone:auto:`. `remove_allowed` takes out only
entries with that comment.

An allow list the connector writes is the connector's. Cloudflare replaces an
identical entry on write, comment included, so an entry a person adds by hand
while the connector writes the same one can end up with the connector's
comment, and then be removable by `remove_allowed`. Keep entries people
maintain by hand in a list of their own, as a reference list.

`allow_ips` and `remove_allowed` follow the approval policies, and a
standing approval can release `allow_ips` for one agent. Addresses read from
a Slack message are untrusted, so the taint check still sends their call to a
person or a standing approval.

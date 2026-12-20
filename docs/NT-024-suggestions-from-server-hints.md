# NT-024 — Suggestions from a server's own hints

Proposed · 2026-12-20 · follows [NT-023](NT-023-tools-a-run-can-use.md),
which stopped offering unclassified tools to the model and left clearing the
**Tools waiting** panel to this note.

## The problem

Every tool a connected MCP server offers starts as `unknown`, and nothing runs
until somebody classifies it (`internal/tools/rediscover.go`, `newEntry`).
NT-023 made that wait visible: the model is told the tool waits for a
classification, and **Tools waiting** counts the runs planned without it. It
did not make the wait shorter. An installation with a dozen servers classifies
hundreds of tools by hand, one dialog or one bulk batch at a time.

The platform can already suggest a classification. `internal/known` ships one
file per well-known server (`internal/known/servers/*.yaml`), each suggestion
with an effect and a `why`, and the console offers it in three places: the
classify dialog (`suggested-ruling.tsx`), the server's tool list, and the bulk
action that accepts every suggestion (`suggestionBatch`). A server we did not
ship a file for gets no suggestion at all.

Most MCP servers already say something about their own tools. The protocol
lets each tool carry annotations: `readOnlyHint`, `destructiveHint`,
`idempotentHint`, `openWorldHint`. The SDK hands them to discovery
(`mcp.Tool.Annotations`, go-sdk v1.7.0) and `newEntry` drops them: only the
name, description and input schema are kept.

How many waiting tools carry annotations is not known, because nothing stores
them. Delivery 1 is what measures it.

## Decision: a server's hints become a suggestion, never a ruling

The annotations are a second source of suggestions, below the shipped
catalogue. A person still decides. Nothing about the Gate, the ruling or the
digest changes.

The protocol itself calls these hints untrusted: a server can describe a tool
that deletes data as read-only. That is why they only ever fill a form a
person submits, and why the console says whose word they are.

### From hints to a suggestion

The SDK decides what can be told apart (go-sdk v1.7.0, `mcp.ToolAnnotations`):
`Annotations` is a pointer, so a tool without them is distinguishable;
`DestructiveHint` and `OpenWorldHint` are `*bool`, so absent is distinct from
false; `ReadOnlyHint` and `IdempotentHint` are plain `bool`, so an absent
`readOnlyHint` and `readOnlyHint: false` arrive as the same value.

A suggestion is made only from a hint the server actually stated. The first
row that matches decides:

| What the server stated | Suggested effect |
|---|---|
| No annotations, `annotations: {}`, or only a `title` | No suggestion |
| `readOnlyHint: true` | `read` |
| `destructiveHint: false` | `write` |
| `destructiveHint: true` | `destructive` |
| Anything else (`readOnlyHint` false or absent, `destructiveHint` absent) | No suggestion |

- **Only stated hints count.** By the protocol's defaults, a tool that is not
  read-only and says nothing about destruction may be destructive. Because
  the SDK cannot tell `readOnlyHint: false` from silence, reading the
  defaults would turn every tool with an empty `annotations` object into a
  `destructive` suggestion. The last row makes none instead.
- **`readOnlyHint: true` wins over `destructiveHint`.** The protocol says the
  destructive hint is meaningful only when the tool is not read-only.
- **Never `financial`.** No hint says a tool moves money.
- **Always untrusted.** A suggestion from hints always marks the result
  untrusted, whatever `openWorldHint` says. Only the shipped catalogue can
  suggest otherwise: relaxing taint on a server's own word is exactly what
  the mark exists to prevent.
- **No undo.** `compensatedBy` comes only from the shipped catalogue.
- `idempotentHint`, `openWorldHint` and the annotation `title` are not used,
  and not kept.
- **One definition only.** A tool with more than one definition on offer
  (`alsoOffered`: a server answering with two versions of its catalogue at
  once, which the platform has handled since 0.159.0)
  gets no suggestion from hints. The classify dialog can show the version
  waiting for review (`judgeEntry`) while the hints came from another, and a
  bulk ruling judges every version on offer (`alsoJudged`): a `read` hint from
  version A would be applied to version B. The shipped catalogue is not
  affected, since it is keyed by name and reviewed by us.

### Which source wins

The shipped catalogue first, then the server's hints, then nothing. Where the
catalogue has a suggestion for a tool, the server's hints are not offered for
it, even when they disagree: the catalogue is reviewed by us, and two
suggestions side by side would ask a person to arbitrate between them.

### Where the hints live

Discovery reads `Annotations` from the SDK's tool and keeps the two hints the
mapping uses on the catalogue entry: `readOnlyHint` (true or not) and
`destructiveHint` (true, false or absent). The worker publishes them with the
rest of the tool's row (`settings` kind `tool`, `encodeTool`), and the API
resolves the suggestion when it reads the row, as it already does for the
shipped catalogue (`suggestionFor`). The suggestion itself is never stored: a
derived value persisted goes stale against what it came from.

Rediscovery keeps the whole previous entry when the digest is unchanged
(`Rediscover`), which is how a ruling survives a reconnect. The hints must not
ride along: they are refreshed from the new listing, and removed when the
server stops sending them, while the ruling stays.

**The hints are not part of the definition digest.** The digest is what a
person judged (`digestOf`): server, name, description and input schema. Adding
the hints would change every digest on the first deploy and send every ruling
in every installation back to **Tools waiting**. A ruling never depends on a
hint, so a server changing its hints leaves the ruling where it is.

A server that answers with two versions of its catalogue at once can publish
two sets of hints for one tool, one per worker. The row keeps whichever worker
wrote last. With one definition on offer the suggestion can still change
between two readings of the screen; a ruling cannot.

### In the API

A server's suggestion is its own field on the tool, `serverSuggested`, never
`suggested`. `suggested` keeps meaning the platform's shipped catalogue, which
is what every console released so far shows under "The platform suggests" and
what its bulk "accept suggestions" sends. A console from before this note
never sees the new field, so it cannot present a server's word as the
platform's, nor accept it in bulk without the safeguard below. `serverSuggested`
carries the effect, always untrusted, and the hint it came from; it is absent
when `suggested` is present, when the tool has more than one definition on
offer, and when the server stated nothing the mapping uses.

### In the console

- **The classify dialog** shows the suggestion with its source: "The platform
  suggests" for the shipped catalogue, "The server describes this tool as
  read-only" (or as destructive, or as not destructive) for hints. "Use the
  suggestion" fills the form and never submits, as today.
- **The tool list** gives the one-line hint for both sources.
- **Bulk "accept suggestions"** takes both sources, and any batch that holds
  at least one suggestion from hints asks for an explicit confirmation first,
  including when no tool in it was ever classified. The confirmation lists
  each such tool with its suggested effect and says the suggestion is the
  server's own word. It singles out `read` and `write`, the two effects the
  Gate lets through without a block: a wrong `read` runs a write without
  approval, and a wrong `write` turns a destructive or financial call that
  is denied by default into one a person can approve (`checkPolicy`). The
  existing confirmation for a batch that would loosen a ruling stays as it
  is.
- **A ruled tool whose hints now suggest something stricter** than its ruling
  (ruled `read`, the server now says destructive) carries a note on the tool:
  "The server's hints disagree with this classification". Only with one
  definition on offer, even when the shipped catalogue supplies the suggestion.
  The note leaves the ruling in force and triggers no refusal or room notice.

### The trail

A ruling records which suggestion it matched, derived by the server at the
moment of the ruling, never claimed by the client. If the ruling's effect and
untrusted flag equal the suggestion in force for that tool, the ruling and its
`tool.classified` event carry `matched_suggestion: "known"` or
`matched_suggestion: "server_hints"`. Otherwise the field is absent. The field
is an enumeration, never free text.

It records a coincidence, not an acceptance. A person who decided on their
own and chose the same effect is recorded the same way, and a hint that
changed between the screen and the ruling can leave a ruling that was
accepted from a suggestion without the field. That is enough for what it is
for: finding the tools whose classification equals what a server said about
itself, so a later review can look at those first.

## What does not change

- Every MCP tool starts `unknown`. Nothing is classified without a person.
- The Gate, its checks and `builtin/v10`.
- The definition digest, and when a ruling goes stale.
- Native connector tools and platform tools keep the effects their code
  declares.
- Owner-level rulings (NT-019) work as today, with the same suggestions.
- The `tool:classify` permission.

## Rollout and rollback

No migration: the hints and the trail field are new keys in existing `jsonb`
values. No rollback floor.

- **Mixed replicas during a rollout.** A worker on the older binary publishes
  the tool row without hints. While both versions write, a tool's hint-based
  suggestion can appear and disappear. Rulings are unaffected.
- **An older console against the newer API.** It ignores `serverSuggested`:
  it shows only the platform's suggestions and accepts only those in bulk,
  as today.
- **Rollback.** The older binary decodes rulings and tool rows with a plain
  `json.Unmarshal` (`internal/admin/curator.go`) and ignores the new keys.
  Hint-based suggestions disappear from the console. Rulings made from them
  stay, and their `matched_suggestion` field stays in the trail.

## Deliveries and acceptance

1. **Hints become suggestions.** Discovery keeps the hints, rediscovery
   refreshes them, the tool row publishes them, the API answers
   `serverSuggested`, and the console shows it in the dialog, the tool list
   and the bulk action behind its confirmation. Manuals in en-US and pt-BR.
   Acceptance tests:
   - no annotations, `annotations: {}`, a `title` alone, and
     `readOnlyHint: false` without `destructiveHint` give no suggestion;
   - each remaining row of the mapping table, and `readOnlyHint: true`
     winning over `destructiveHint: true`;
   - a hint suggestion is always untrusted and never names an undo;
   - the shipped catalogue wins: `suggested` present, `serverSuggested`
     absent;
   - a tool with more than one definition on offer gets no `serverSuggested`;
   - the digest of a tool is the same with and without annotations;
   - rediscovery with an unchanged digest updates and removes the hints and
     keeps the ruling;
   - a tool row without hints, as an older worker writes it, gives no
     `serverSuggested`;
   - a batch holding a hint suggestion asks for confirmation even when no
     tool in it was classified, and lists its `read` and `write` tools;
   - a batch of platform suggestions alone behaves as today.
2. **The trail and the disagreement note.** The derived `matched_suggestion`
   on the ruling and its event, single and bulk; the note on a ruled tool
   whose hints now suggest something stricter.
   Acceptance tests:
   - a ruling equal to the suggestion in force records its source;
   - a ruling that differs records nothing;
   - a client cannot set the field;
   - the note appears only when the hints suggest a stricter effect than
     the ruling, and changes nothing else.

Each delivery is one PR, reviewed before push. Release approval is separate.

## Out of scope

- Adding servers to the shipped catalogue. That stays a reviewed change to
  `internal/known`.
- Trusting a server's hints without a person, for any server. A per-server
  "accept this server's hints" switch would be a ruling made by the server.
- Using `idempotentHint` to suggest deduplication.
- A review process scaled to risk (the friction survey's fifth proposal).

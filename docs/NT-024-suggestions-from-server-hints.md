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

The first row that matches decides:

| The server's annotations | Suggested effect |
|---|---|
| None at all | No suggestion |
| `readOnlyHint: true` | `read` |
| `readOnlyHint` false or absent, `destructiveHint: false` | `write` |
| `readOnlyHint` false or absent, `destructiveHint` true or absent | `destructive` |

- **No annotations, no suggestion.** By the protocol's defaults, a tool with
  no annotations is not read-only and may be destructive. Suggesting
  `destructive` for every tool that says nothing would be noise.
- **Absent fields read the protocol's way.** `destructiveHint` defaults to
  true, so a tool that only says it is not read-only is suggested
  `destructive`. A wrong hint in that direction errs stricter.
- **Never `financial`.** No hint says a tool moves money.
- **Always untrusted.** A suggestion from hints always marks the result
  untrusted, whatever `openWorldHint` says. Only the shipped catalogue can
  suggest otherwise: relaxing taint on a server's own word is exactly what
  the mark exists to prevent.
- **No undo.** `compensatedBy` comes only from the shipped catalogue.
- `idempotentHint` and the annotation `title` are not used.

### Which source wins

The shipped catalogue first, then the server's hints, then nothing. Where both
exist and disagree, the console shows the catalogue's suggestion and says what
the server's hints would have suggested.

### Where the hints live

Discovery reads `Annotations` from the SDK's tool and keeps the four hints on
the catalogue entry. Each one is true, false or absent: an absent hint is the
protocol's default, not false. The worker publishes them with the rest of the
tool's row (`settings` kind `tool`, `encodeTool`), and the console resolves
the suggestion when it reads the row, as it already does for the shipped
catalogue (`suggestionFor`). The suggestion itself is never stored: a derived
value persisted goes stale against what it came from.

**The hints are not part of the definition digest.** The digest is what a
person judged (`digestOf`): server, name, description and input schema. Adding
the hints would change every digest on the first deploy and send every ruling
in every installation back to **Tools waiting**. A ruling never depends on a
hint, so a server changing its hints leaves the ruling where it is.

A server that answers with two versions of its catalogue at once (seen on
2026-12-16) can publish two sets of hints for one tool, one per worker. The
row keeps whichever worker wrote last. The suggestion can change between two
readings of the screen; a ruling cannot.

### In the console

- **The classify dialog** shows the suggestion with its source: "The platform
  suggests" for the shipped catalogue, "The server describes this tool as
  read-only" (or not read-only, destructive, not destructive) for hints.
  "Use the suggestion" fills the form and never submits, as today.
- **The tool list** gives the one-line hint for both sources.
- **Bulk "accept suggestions"** takes both sources. Its confirmation states how
  many tools would become `read` on their server's word alone. That is the
  only direction in which a wrong hint loosens anything: a wrong `write` or
  `destructive` makes the Gate stricter than it needs to be, and somebody
  notices; a wrong `read` lets a write through unapproved, and nobody does.
- **A ruled tool whose hints now suggest something stricter** than its ruling
  (ruled `read`, the server now says destructive) carries a note on the tool:
  "The server's hints disagree with this classification". It changes nothing:
  no stale ruling, no refusal, no notice to a room.

### The trail

A ruling records where its effect came from, derived by the server at the
moment of the ruling rather than claimed by the client. If the ruling's effect
and untrusted flag equal the suggestion in force for that tool, the ruling and
its `tool.classified` event carry `suggestion: "known"` or
`suggestion: "server_hints"`. Otherwise the field is absent: the person
decided on their own. The field is an enumeration, never free text.

This lets a later review find every tool that was classified on a server's
word alone, and look at those first.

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
- **Rollback.** The older binary decodes rulings and tool rows with a plain
  `json.Unmarshal` (`internal/admin/curator.go`) and ignores the new keys.
  Hint-based suggestions disappear from the console. Rulings made from them
  stay, and their `suggestion` field stays in the trail.

## Deliveries and acceptance

1. **Hints become suggestions.** Discovery keeps the hints, the tool row
   publishes them, the API resolves the suggestion with its source, and the
   console shows it in the dialog, the tool list and the bulk action with the
   `read` count. Manuals in en-US and pt-BR.
   Acceptance tests:
   - a tool with no annotations gets no suggestion;
   - each row of the mapping table, absent fields included;
   - a hint suggestion is always untrusted and never names an undo;
   - the shipped catalogue wins over hints for the same tool;
   - the digest of a tool is the same with and without annotations;
   - a change of hints alone leaves the ruling applied;
   - the bulk confirmation counts the tools that would become `read` on
     their server's word;
   - a tool row without hints, as an older worker writes it, reads as no
     hint suggestion.
2. **The trail and the disagreement note.** The derived `suggestion` field on
   the ruling and its event, single and bulk; the note on a ruled tool whose
   hints now suggest something stricter.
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

# NT-022 — Guarded platform tools, and telling a channel

Status: proposed · 2026-12-19 · narrows the taint rule of PRD SE-06 for tools the
platform guards itself; extends the channel conversations of the Slack manual

## What this is

An agent that disabled an identity client wants to tell the security team, in the
team's channel, that it did. Today that small need has no small answer.

**The taint rule is run-level.** Once a run has read anything the organisation did
not write, such as an alert, a Slack message or a ticket, every write it makes
parks for a person. `checkTaint` says so in its own comment: the taint is "the
run's accumulated context, which is coarse". Argument-level provenance is the
proper fix and belongs to PRD F6. Until F6 lands, a sentence posted to the team
parks exactly like a client being disabled.

**Nothing relaxes it.** An authored policy that allows a tool can lower the
effect ladder ("writes require approval by default"), but it cannot touch the
taint rule: only the policy check merges authored rules, and the taint check runs
on its own. The only release is a standing approval for one exact tool. It has a daily cap of at most 100, lasts at most 90 days, and needs
`approval:grant` to create.

**The workaround is worse than the problem.** A generic Slack MCP server can post,
but:

- it can post any text to any channel its token reaches;
- `<!channel>` written by the model becomes a broadcast, because the platform's
  own escaping does not run on a third-party server;
- every post still parks, so the operator either clicks each time or grants a
  standing approval to a tool that has no limits of its own. That is the case the
  standing approvals manual tells operators not to grant.

**The platform already knows the answer, one exception at a time.** The work item
claim and link, and the memory suggestion in the review queue, pass the taint
rule, the built-in ladder and the Copilot stage. They do it through hand-written
exceptions in `internal/gate`. Each exception exists because the tool's own design
makes its worst input survivable. Nothing names that property, so each new
low-risk tool needs a new exception.

This note does two things:

1. **Guarded platform tools.** A tool owned by the platform can be declared
   *guarded* in code. A guarded tool passes the taint rule, the built-in ladder
   and the Copilot stage. Everything else in the gate still applies. The existing
   exceptions become the first members, with no change in behaviour.
2. **`$fuseone.notify`.** A guarded tool that posts a short notice to a
   conversation an administrator marked as a notice destination. It is the first
   new member of the set.

## Actors and surfaces

| Who | Does what | Where |
|---|---|---|
| Platform developers | Declare a tool guarded, with the guards that justify it and their tests | `internal/domain`, `internal/gate`, a contract test per guard |
| Area or company configurer | Marks a conversation as a notice destination | Console, Integrations → Channels → the conversation |
| Agent author | Adds `$fuseone.notify` to the agent's tools and says when to use it | Studio, the agent's tools and instructions |
| The agent | Calls `$fuseone.notify` with a destination and a text | A run |
| The worker | Delivers the notice once | Background delivery, as for announcements |

Nobody approves a notice, and no standing approval is needed. The decision that
replaces the click is the configurer's choice of destination.

## Decisions: what a guarded tool is

**Only the platform declares it.** "Guarded" is a property of a platform-owned
tool (`$fuseone.*`), set in code. It is never:

- read from an MCP server's description or annotations, which are untrusted;
- set by an operator's effect classification;
- set on a native connector's tool, such as `block_ip` or `disable_client`.
  Whether a connector tool may join is a later decision, tool by tool. Until then
  their path stays the standing approval.

**Each guarded tool names its guards.** A guard is a structural limit enforced by
the tool itself, not by the model's good behaviour: a destination fixed by
configuration, a closed argument shape, a cap, an escaping step. The declaration
lists them, and each has a test that feeds it the worst input the model could
produce.

**What it skips, and what it does not.** A guarded tool passes three checks
that exist to put a person in front of a write:

- the taint rule;
- the built-in effect ladder ("writes require approval by default");
- the Copilot stage.

It is still held by every other check:

| Check | Still applies | Why |
|---|---|---|
| Capability | Yes | The agent's author must give the agent the tool |
| Scope | Yes | A guarded tool runs where its scope reaches |
| Contract | Yes | It is classified, and its arguments are valid JSON |
| Data barrier | Yes | Company and area labels still bound where data may go |
| Authored policy | Yes | A policy that denies or escalates the tool still wins |
| Idempotency | Yes | A replay never repeats the effect |
| Budget | Yes | The run's ceilings hold |

**An irreversible effect can never be guarded.** The declaration is refused at
startup unless the tool is classified as a write. A destructive or financial tool
keeps every check.

**The existing exceptions move into the set.** `$fuseone.work_item.claim`,
`$fuseone.work_item.link` (only with its proof, as today) and
`$fuseone.memory.suggest` (only into the review queue, as today) become
declarations. The gate's tests for them stay as they are and must pass unchanged.
That is the proof that the refactor changes no behaviour.

## Decisions: `$fuseone.notify`

### Arguments

```json
{ "destination": "security-team", "text": "Disabled client teste-… in realm integration, as asked in the thread." }
```

- `destination` is the label of a notice destination. The tool's schema lists
  the labels this run may use as an enum, built when the run starts. A label not
  in the list is refused before anything is recorded.
- `text` is plain text, 1 to 3,000 characters after trimming, with no control
  characters except a newline.

### Where a notice can go

A conversation configured under Integrations → Channels gets a new option:
**"Receives notices from agents"**. A destination is a conversation with that
option on.

- **Scope.** A run can notify a destination whose scope contains the run's
  scope. This is the same rule that decides which conversations hear about a run
  today. An installation-wide conversation listens and never starts anything, and
  it can receive notices too.
- **Who marks it.** Whoever may edit the conversation, under the same permission
  as today. Marking an installation-wide conversation stays with the installation
  configurer.
- **No destination, no tool.** When no destination reaches the run's scope, the
  tool is not offered to the model. A tool the model cannot use costs turns and
  teaches it nothing.

### The guards

1. **The destination is chosen by configuration, never by the model.** The
   model picks a label from a closed list. It never writes a channel id.
2. **The text cannot broadcast.** It is escaped by the same code as the
   platform's own messages (`internal/channel/slack/say.go`): `<!channel>`,
   `<!here>` and `<@U…>` are shown as characters. Calling a person uses the
   existing `{{mention:ID}}` marker, and only for people on the conversation's
   allowed-mentions list.
3. **The reader knows who is talking.** Every notice carries a header the agent
   cannot write: the agent's name and a link to the run. The text follows as a
   quote. Link previews are off.
4. **Caps.** At most 5 notices per run, and at most 200 per destination per UTC
   day. A notice over either cap is refused with `notice_cap_reached` and is not
   recorded as delivered.
5. **No secrets.** A notice whose arguments carry the `secret` label is refused
   by the tool. `personal` follows the installation's authored policies, as it
   does for any tool.

### Recording and delivery

- The tool records the notice and answers at once: `{"destination": "...",
  "queued": true}`. The model does not wait for Slack.
- The text lives in run content, by reference and digest, as tool arguments do
  today. The immutable step holds the reference and the digest, never the text.
- The worker delivers each notice once, the way it delivers announcements:
  recorded first, posted after, and never posted twice for the same notice and
  conversation. Delivery 1 decides whether the existing delivery records carry
  notices or a sibling table is needed.
- A delivery that fails (the bot was removed from the channel, a revoked token)
  is recorded on the run and counted in the channel metrics. It is retried on
  the announcements' schedule: doubling from one minute up to two hours, inside a
  24-hour window, after which it stops.

### What it does not do

- It does not read a channel, reply in a thread it was not asked in, or edit a
  message.
- It is not an announcement. Announcements keep reporting a run's state. A notice
  is something the agent chose to say.
- It does not replace the trail. Whether the client was disabled is in the
  ledger. The notice is a courtesy to the people in the channel.

## Threats accepted

- **Injected text reaches the channel.** An alert can carry text the model
  repeats. The guards bound the harm: a fixed destination, no broadcast, a header
  naming the agent, no previews, and a cap. A link in the text is still
  clickable, as it is in the run's own answer today.
- **Volume.** A looping agent can fill a channel up to the cap. The per-run cap
  stops the obvious case, and the per-destination cap stops the rest.

## Deliveries

1. **The guarded set, with no new tool.** Declarations in `internal/domain`. The
   gate reads them instead of the hand-written exceptions. Existing tests pass
   unchanged, and a new test proves that a guarded declaration on a destructive
   tool is refused at startup.
2. **`$fuseone.notify`.** The tool, the conversation option, delivery, the
   console field, metrics, and manuals in en-US and pt-BR.

Each delivery is one PR, reviewed before push. A release is approved on its own.

## Not in this note

- Argument-level taint (PRD F6). It is still the proper fix for the coarse rule.
- Guarded connector tools. `block_ip` and `disable_client` keep their standing
  approvals until each one is judged on its own.
- MCP tools, which cannot be guarded by a declaration the server writes.
- Teams. The guard list applies to it, but the escaping is per vendor.
- Suggesting effect classifications from MCP annotations, and hiding unusable
  tools from the model in general. Both were raised in the same review of the
  platform's friction and get their own notes.

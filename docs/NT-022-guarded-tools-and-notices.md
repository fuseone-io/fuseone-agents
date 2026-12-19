# NT-022 — Guarded platform tools and Slack notices

Proposed · 2026-12-19 · extends [NT-005](NT-005-interaction-channels.md)
and narrows the default approval rules for writes in
[PRD-001](PRD-001-fuseone-agents.md) §10, including SE-06 and Copilot.

## The request

> Check the alert. When you have the result, tell #ops.

The person asking should be able to say that in an ordinary Slack thread.
Once the area has enabled #ops to receive notices and the agent has the
tool, the agent can post a summary there without a separate approval or a
standing mandate. Any approval needed to act on the alert still applies.
A policy can still require a decision on the notice itself or forbid it.

| What someone wants | How it works |
|---|---|
| Answer in the thread where I asked | The existing conversation flow replies there. |
| Publish the answer every time a scheduled check finishes | The existing **Finished** announcement carries the answer. **Only announce finishes that carry the answer** suppresses empty ones. |
| For this incident, send a short summary to #ops | The agent calls `$fuseone.notify` for that destination. This is the new case. |

A run opened by a conversation already answers in its thread. Its finished
announcement omits that answer, even in another room. Enabling **Finished**
also subscribes the room to other matching runs. Neither behaviour fits a
one-off request.

## Why a tool

The agent chooses a recipient during the run, so [PRD DE-20](PRD-001-fuseone-agents.md)
requires a tool call through the Gate. A general Slack posting tool gives
the agent the reach of the integration. A standing approval for that tool
covers the tool as a whole. The area needs a narrower decision.

Today the engine gives the Gate the accumulated labels of the run. After
reading an untrusted alert, an ordinary write needs a person even when the
message is just a summary. An authored `allow` can lower the default write
rule. Taint and Copilot decide independently. Argument-level provenance
remains part of F6.

The platform can bound this particular write in code. The area decides
where notices are welcome, the author decides which agents can send them,
and the Gate evaluates each call.

## Setup and use

1. Under **Integrations → Channels**, the person who can edit the Slack
   conversation selects **Receives notices from agents**. It is off by
   default. Show which agents in scope could use it, including whether
   the conversation already limits announcements to a named agent.
2. In Studio the author gives the agent `$fuseone.notify`. Studio shows the
   destinations currently available and explains an empty list. An author
   can also describe when to notify in the agent's instructions.
3. A person can now ask for #ops by name. The agent can also send a notice
   as part of a scheduled run. The same guards apply to both.

**A room can receive just notices.** A person adding a destination can
choose **Only agent notices** in one step. This switches off inbound starts
and selects just notices under **What to announce**. A distinct selection
such as `wants: ["notice"]` preserves the legacy meaning of an empty list.
A notice goes to one selected conversation. Subscribing never enables
announcements of other runs, direct approvals, mentions that start runs,
or watched messages. Existing subscriptions keep their meaning.

## Guarded writes

Only platform code can declare a guarded tool. Each entry names an exact ID from
`domain.PlatformTools()`, the condition for a particular call to qualify,
and the limits enforced by the implementation. Each limit has a contract
test. Startup rejects declarations for unknown tools and effects other than `write`,
including destructive and financial effects. The handler is platform-owned.
An MCP annotation, name prefix or operator classification grants nothing.

| Tool | When the call qualifies |
|---|---|
| `$fuseone.work_item.claim` | The existing internal claim, classified as a write |
| `$fuseone.work_item.link` | The engine proves the link from the run's record. An unproven link remains an ordinary write and an impossible link is refused. |
| `$fuseone.memory.suggest` | The suggestion can only enter the review queue. Other suggestions keep their usual checks. |
| `$fuseone.notify` | The platform resolves an eligible destination and validates the notice. A failed guard refuses the notice. |

For a qualifying call the Gate waives the approval ordinarily requested
by untrusted input, the built-in write rule and Copilot. The labels stay
on the run. A later ordinary write still faces all three checks.

Capability, scope, contract, data barrier, authored policies, budget and
idempotency still apply. An enforcing `deny` blocks and `escalate` takes
the normal approval path. Approval cannot release a failed notice guard.
Draft and invalid stages retain their restrictions. Simulation, rehearsal
and replay never enqueue live messages.

Record the decision and why the call qualified. Version the built-in rules
when the new exception takes effect. Studio and the manual must make clear
that enabling notices permits real posts even in Copilot.

## The notice contract

```json
{ "destination": "ops", "text": "The check finished. Two requests need review." }
```

### Destination

Offer a closed list of readable names for eligible conversations when the
run starts. Hide the tool if the list is empty. Use the configured label or
a generated name and distinguish collisions by workspace and scope. The
model can only select an entry. It cannot supply a Slack ID, workspace,
thread or recipient list. Validate this on the server on every call.
An unknown or ambiguous destination sends nothing. Never substitute another
room for a requested one.

A conversation qualifies when it explicitly accepts notices, its scope
contains the run's scope, its enabled Slack connection serves it, and any
agent restriction matches. A company or installation room can receive
text from multiple areas. Show that reach before saving and retain the
existing authority required to configure it. The Gate checks the run's
labels against the run's scope. The tool checks the actual destination.

Bind each choice to the original connection and conversation. Use that
binding for authorization, approval evidence, quota and delivery. Recheck
eligibility when queuing and before every send. Revocation stops pending
delivery. Reusing a label never redirects an earlier notice.

Preserve [governed ticket routing](NT-012-governed-slack-tickets.md).
For the first release, omit and refuse `notify` in governed ticket runs.
Ticket responses and review-room messages keep their existing path.

### Content

- Accept plain text of 1 to 3,000 Unicode characters after trimming.
  Newlines are the only permitted control characters. Reject extra fields.
- Refuse free text when the run carries `secret`. Until F6 this can include
  a harmless sentence after a sensitive read. A missing label proves
  nothing about the text. Also refuse credentials the existing
  `domain.LooksLikeSecret` recognises as `SecretCertain`. Authored policies
  govern `personal` as for other writes.
- The platform supplies the agent name and run link in a separate header.
  The body is visibly attributed to the agent. Readers can follow the link
  subject to normal console access. The header establishes authorship.
  The run record establishes what happened.
- Escape Slack markup, including raw mentions and broadcasts. Apply the
  existing `{{mention:ID}}` rules to the original prose before adding the
  platform quote. Only listed people and groups may be called, once each.
  Keep this list available in rooms that receive only notices. Recheck it
  at send time. A newly added permission cannot activate an old marker.
- [Turn off link and media previews](https://docs.slack.dev/reference/methods/chat.postMessage/).
  Apply the same protections to the
  notification fallback. Fit the escaped body into
  [Slack sections](https://docs.slack.dev/reference/block-kit/blocks/section-block/)
  of at most 3,000 characters each. Account for
  [escaping](https://docs.slack.dev/messaging/formatting-message-text/)
  and quoting without breaking mention tokens or sending extra posts.

### Queue and delivery

Accept at most **5 notices per run** and **200 per destination per UTC day**
across agents. Reserve both quotas atomically with one durable queue entry
per accepted call. A repeat of that call creates no additional entry
and spends no further quota. Refuse an excess with `notice_cap_reached`.
Retries spend no further quota. These limits count accepted notices.

Return `{"destination":"ops","queued":true}` once the entry is durable.
The agent can then say the notice was queued. Only a confirmed post means
it was sent. A refusal or a delivery failure is visible separately from the
outcome of the work.

Store text in run content. The immutable trail holds a reference and digest.
Record the destination binding and delivery status without copying the body
into logs or metrics. Stop if the content was erased or fails verification.

The worker claims one pending notice, posts it and records the Slack
reference. A confirmed delivery is never retried. For delivery failures
use the announcement retry schedule, starting at one minute and doubling
to two hours within a 24-hour window. If Slack accepts the message and the
worker loses the acknowledgement, a retry may duplicate the post. The
queue guarantees one entry for the call. External delivery can fail or repeat.

### Residual risk

Untrusted input can influence the summary, including a clickable link or
a false claim. A recipient may read it immediately. An approved destination
and attribution limit the audience and identify the source. They cannot
guarantee accuracy, recall a disclosure or detect every secret. A busy
agent can exhaust a shared quota. Show refusals and delivery failures on
the run and count them in channel metrics.

## Deliveries and acceptance

1. **Guarded calls, with no new tool.** Move the three existing exceptions
   into declarations. Keep existing tests unchanged. Prove that a missing
   proof, active memory write, unrelated platform ID, connector or invalid
   classification cannot borrow an exception.
2. **Slack notices.** Ship the tool, queue, worker, metrics, API, console
   and manuals in en-US and pt-BR. Test a Copilot run opened from a Slack
   thread that reads an alert and queues a notice to #ops without a
   mandate. The answer stays in the original thread. Only #ops gets the
   notice. A subsequent ordinary write still needs approval. Also test
   explicit deny and escalation, ambiguous names, revocation during retry,
   ticket isolation, secrets, rendered length, mentions, concurrent quota
   use and a lost acknowledgement.

Each delivery is one PR, reviewed before push. Release approval is separate.

## Out of scope

Argument-level taint (F6), Teams, MCP tools and guarded connector tools
remain separate. `block_ip` and `disable_client` keep their existing approval
paths. Suggestions based on MCP annotations and general filtering of
unusable tools get their own notes.

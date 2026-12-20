# NT-023 — Tools a run can use

Proposed · 2026-12-20 · amends [NT-003](NT-003-conversational-authoring.md) §8
(advancing is monotonic) for reads, and narrows what
[NT-022](NT-022-guarded-tools-and-notices.md) left for its own note: no
longer offering the model tools it cannot use.

## The problem

Two kinds of call are refused on every attempt, and nobody hears about it.

**A tool nobody has classified.** A tool discovered on a connected server
starts as `unknown` (`internal/tools/rediscover.go`), and it falls back to
`unknown` when its definition changes and its ruling goes stale
(`internal/tools/classify.go`). Publishing an agent that holds one is allowed
on purpose: a server was just connected, and its classification can come
later (`internal/publishable/publishable.go`, `unofferedTools`). Until then:

- the model is offered the tool with its full schema, because
  `Catalog.Schema` checks only whether the tool is on the surface;
- the Gate refuses every call under `contract`: "has no effect
  classification";
- the model is told to choose a different approach, and the next run does
  the same thing again.

**A tool from a step the run has passed.** An agent with steps reaches only
the tools of the step it is at and the steps after it
(`internal/engine/envelope.go`, `envelopeOf`). A run that uses a tool placed
in a later step moves past every earlier one. Take an agent whose steps are:

1. query metrics;
2. query logs;
3. fix the data source;
4. compare metrics and logs.

A run that fixes the data source in step 3 can no longer query the logs it
must compare in step 4. Every such call is refused under `capability` with
"outside the run's capability pack". That reason is wrong: the tool is in the
pack. The author placed it where the process starts, and the instructions
send the model back to it.

In both cases a person would see a broken agent and work around the
platform. Neither refusal protects anything.

## Decision 1: a tool without a ruling is not offered

A tool whose effect is `unknown` is not described to the model. Platform
tools are never in question. This applies whether the tool was never
classified or its ruling is stale.

- **The model.** `Runner.unavailableTools` already separates what the model
  is offered from the envelope. A tool waiting for a ruling joins that path,
  under its own list. The model is told: "Waiting for an administrator to
  classify: X. These tools cannot be called in this turn. If the task
  depends on them, say so plainly." A person asking in Slack then hears why,
  in the agent's answer.
- **When a ruling arrives.** A worker reads classifications every 30 seconds
  (`rulingRefresh`, `cmd/agentd/sweeps.go`). A tool classified during a run
  is offered at the first planning after that worker has synced, as long as
  the run can still reach it. The promise is that planning, not the next
  turn.
- **The request.** The model layer withholds these tools before it asks for
  a schema, so a ruling that lands between the engine's check and request
  assembly is not a "reappeared" abort.
- **The Gate is unchanged.** `checkContract` still refuses an unclassified
  tool. A model that writes the name anyway gets the same refusal as today.
  Withholding saves the turn. It does not replace the check.
- **The trail.** The `planned` step records the withheld tools in a new
  field, `awaitingRuling`, next to `unavailableTools` and `closedTools`.
  `unavailableTools` keeps its meaning: the server was removed or disabled.
  The run's story narrates the new field.

### What the operator sees

The Curator's **Tools waiting** panel already lists unknown and stale tools
(`web/src/features/admin/tools-panel.tsx`). Each line gains how many
distinct runs in the last 30 days were planned without it, and which agents those runs
belong to, counting only runs in the scopes the reader may administer. The
count says the tool was withheld from those runs. It does not claim every
one of them needed it. It comes from `awaitingRuling` on `planned` steps,
read through a partial index on those steps alone. The panel is ordered by
the count, so the first tool to classify is the one most often withheld.

Studio's hint for an agent holding such a tool changes from "still need a
Curator ruling" to say that the model is not offered it until it is
classified.

There is no new channel event. Rooms that receive failures are already told
when a server redefines a tool somebody had classified (`tools_changed`).

## Decision 2: reads stay reachable after their step

A tool classified `read` that the agent places in any step is reachable for
the rest of the run. Writes, destructive and financial tools keep the
current rule: reachable in the step the run is at and the steps after it.

NT-003 §8 made advancing monotonic. What that guarantees today is narrower
than ordering: the envelope opens every later step's tools from the first
turn, so a run can already call a later step's write early. The guarantee
is that once a run has moved past a step, it cannot go back to the writes
only that step reached. That guarantee is kept for every tool that changes
something. It is dropped for reads, where going back changes nothing that
was done and refusing it broke real agents. This note adds no new ordering
restriction.

- **Envelope.** What planning offers is the tools of the current and later
  steps, plus the read tools of every earlier step, read from the source the
  Gate rules on (`Runner.effectOf`). The Gate's pack stays the current and
  later steps. A call to an earlier step's tool reaches the Gate with the
  name of that step, and the Gate lets it through only when the effect it
  rules on is `read`. A tool reclassified from read to write between
  planning and the call is refused under `capability`, which fails closed:
  the Gate never relies on the effect planning saw.
- **Advancing does not move back.** `StepAt` already moves a run only to a
  later step. Calling a read from an earlier step leaves the run where it
  is, so the step-scoped model and spend (`SpendAt`) do not change.
- **The trail.** `closedTools` lists only what the run has truly put behind
  it: the tools placed only in earlier steps that are not classified `read`.
- **A clearer refusal.** When a tool is in the agent's pack but behind the
  run, `checkCapability` says so: "tool X belongs to step Y, which this run
  has passed". A tool outside the pack keeps today's reason. The model can
  tell an author's ordering from a missing grant.
- **The rule version.** The capability check now sees a different envelope
  for agents with steps. Decisions record `builtin/v10`.

Each tool in a run's pack lands in exactly one place. The first row that
matches decides:

| Situation | Where it goes |
|---|---|
| Placed only in earlier steps, and not classified `read` (a write, destructive, financial or unclassified tool) | `closedTools` |
| Reachable, and its server was removed or disabled | `unavailableTools` |
| Reachable, and unclassified | `awaitingRuling` |
| Anything else: a read in any step, or a classified tool in the current or a later step | Offered |

An earlier step's tool that is later classified `read` becomes reachable
again. The Gate's order of checks does not change.

Studio's step view and the manual explain that reads stay available after
their step and writes do not.

## What does not change

- Every call still goes through all of the Gate's checks. Neither decision
  waives taint, policy, approval, budget or autonomy.
- An agent without steps keeps its whole pack, as today.
- A tool on no step is still never offered.
- Platform tools keep their own placement rules (`envelopeForState`).
- Publishing an agent that holds an unclassified tool stays allowed.

## Rollout and rollback

No migration other than the partial index. No rollback floor.

- **Mixed replicas during a rollout.** An older worker offers an
  unclassified tool, which the Gate refuses under `contract`, and computes
  the older envelope, refusing an earlier step's read under `capability`.
  Both are today's behaviour: stricter, never looser.
- **Rollback.** The previous binary ignores `awaitingRuling` and offers
  unclassified tools again, which the Gate refuses as before. A run that
  went back to a read keeps the result. Its next such call is refused under
  the old rule.

## Deliveries and acceptance

1. **Unclassified tools are withheld.** Engine, model layers (Anthropic and
   OpenAI-compatible), the `planned` field, the run story, the panel count,
   the Studio hint and the manuals in en-US and pt-BR.
   Acceptance tests:
   - an unclassified tool is not in the request and is named in the note;
   - a stale ruling withholds the tool the same way;
   - a ruling made mid-run offers the tool at the first planning after the
     worker syncs;
   - a direct call to a withheld tool is still refused under `contract`;
   - a platform tool is never withheld;
   - the panel counts distinct runs per tool from the trail, only in the
     reader's scopes.
2. **Reads stay reachable.** Envelope, capability reason, `closedTools`,
   `builtin/v10`, the Studio step view and the manuals.
   Acceptance tests:
   - an earlier step's read is offered and passes;
   - an earlier step's write is still refused, with the new reason;
   - calling an earlier read does not move the step;
   - a tool reclassified from read to write mid-run is refused;
   - an unclassified tool placed only in an earlier step is in
     `closedTools`, not `awaitingRuling`;
   - an earlier step's tool classified `read` mid-run becomes reachable;
   - an agent without steps is unchanged.

Each delivery is one PR, reviewed before push. Release approval is separate.

## Out of scope

- Classification suggestions from MCP annotations. That is the next note,
  and it is what clears the **Tools waiting** panel quickly.
- Names the model invents for tools that do not exist. They are refused
  under `capability`, as today.
- Argument-level taint (F6).

# NT-026 — Who may ask an agent from a conversation

Proposed · 2026-12-30 · Tier A: it changes who may start a run, which is
permissions and reach.

## The problem

A mention starts an agent on behalf of whoever wrote it, and the only test of
that person is that their Slack account is bound to a platform user
(`onBehalfOf` in `internal/channel/open.go`). Two things follow.

**A binding opens every conversation of its connection.** Bindings belong to a
connection, the Slack workspace, not to a conversation. Once somebody is bound
so they can use one conversation, they can mention the bot in any other
conversation of that connection that starts from mentions, and start any
agent that conversation can start. An administrator who wants one agent used
by three people has no way to say so.

**Slack asks less than the console.** Starting a run from the console requires
`run:trigger` in the agent's scope (`internal/httpapi/start_run.go`). The
channel path checks no permission at all: neither `internal/channel` nor
`internal/trigger` asks for `run:trigger`. A person who holds only Approver or
Auditor cannot start a run from the console and can start one from Slack.

The screen hides both facts. The strip that lists bindings is titled **Who can
decide from here** (`channel-identity-strip.tsx`), so administrators read it as
the approvers and do not see that it also lists everybody who may ask.

**Who acts, on how many, how often.** An administrator, of the platform, a
company or an area, edits a handful of conversations, rarely. The check runs on
every mention in every conversation that starts from mentions.

## Decision

A mention starts a run only if all of these hold, in this order:

1. the Slack account is bound to a platform user (unchanged);
2. that person holds `run:trigger` in the scope of the agent being started;
3. if the conversation names who may ask, that person is on its list.

Each refusal is its own reason, so the person and the operator are told which
rule refused them.

### A run that started is never refused afterwards

The consumer opens the run first and settles the inbox second (`handle` in
`internal/channel/consumer.go`). A worker that fails between the two leaves the
ask pending with its run already in the ledger, and the next sweep judges the
ask again. If the person lost their binding, their permission or their place
on the list in between, that second judgement refuses an ask whose run exists.
The reviewer reproduced it with a binding removed: the retry answered
`unbound` while the ledger held `run_started`. The existing binding check has
this gap today; the two new checks would widen it.

So the first thing done with a claimed mention is to ask the ledger for a run
under the ask's idempotency key (`AskKey`, read through `RunByIdemKey`, which
the opener already uses for the same purpose). A run found there is settled as
opened, and no rule about the person or the conversation is judged again. The
decision was made when the run started, and the ledger is what recorded it.
Only an ask with no run yet goes through the three checks.

### The list on the conversation

A conversation gains an optional `askers` field: platform user ids, not Slack
account ids. The binding already joins the two.

- **Empty means today's rule** with the new permission check: any bound person
  holding `run:trigger` may ask.
- **Filled restricts**, it never grants. A person on the list who is unbound,
  disabled or without `run:trigger` is still refused.
- **Only an administrator opens it.** Entries are never dropped automatically.
  A person who is disabled or removed stays on the list as an entry that admits
  nobody, and the console shows it as no longer able to ask. A list whose every
  entry admits nobody is a conversation nobody may ask from, never one anybody
  may. The list becomes empty only when somebody at its door saves it empty.
- **It applies to mentions only.** A watched message runs as its configured
  principal and is already limited by **Allowed Slack sources**. A ticket runs
  as its configured principal under its own rule. Neither changes.
- **It decides nothing about approval.** Deciding from Slack still needs a
  binding plus `approval:act` in the run's scope. The list says who may ask,
  not who may decide.

### Who edits the list

The list is written through `PutConversation`, so it has the conversation's
door: `provider:write` at the conversation's scope or above
(`conversationConfigurer`). That door admits Admin and Curator, at the
platform, at a company or at an area.

This note keeps curators at it, and the review agreed; Kleber confirms (see
[Decisions](#decisions), 1). A curator can already change the conversation's
mode, agent and Run as, and can delete the conversation and create it again
without a list. A list only an Admin could
edit would protect nothing a curator cannot reach around, and leaving curators
out would need a new permission or a check on a role name, which the model does
not do anywhere (`grants` in `internal/domain/access.go`).

### Who is eligible

The conversation's scope and the agent's scope can differ. A company's
conversation with no agent of its own can start agents of several areas, and a
person who is Author only in one area may start that area's agent from it.
Eligibility is therefore one rule, used in three places:

- **At ask time:** `run:trigger` in the scope of the agent being started. This
  is the check that decides.
- **On save, and in the console's picker:** if the conversation names its
  agent, `run:trigger` in that agent's scope. If it does not, `run:trigger` in
  the conversation's scope, in a scope above it, or in an area inside it: a
  person who could start at least one agent the conversation can reach. A
  person added who is not eligible refuses the save. An entry already stored is
  kept as it is, eligible or not, so saving an unrelated edit never fails
  because somebody lost a grant.
- **In the rollout count:** the agent's scope of each run the person actually
  started, as below.

### The picker reads its own listing

The administrative people listing answers Admin and Curator of an area with
403, because it returns the whole directory with its grants. Bindings of an
inherited connection are not shown in the area either, deliberately. So the
picker cannot be built from either.

Delivery 1 adds a listing of the people eligible to ask in a conversation's
scope, under the rule above. It returns an id and a display name and nothing
else, and it is authorised by the conversation's door, at the scope being
asked about. The precedent is `ListEligibleApprovers`
(`internal/httpapi/approvers.go`), which answers authors the same way for the
same reason.

### What is recorded

No run starts, so nothing is written to the run ledger. The ask is settled in
`channel_inbox` as `refused`, like every other refusal, with a new reason:

| Reason | When | What the person reads |
|---|---|---|
| `no_run_trigger` | bound, but no `run:trigger` in the agent's scope | You do not have permission to start this agent. Ask an administrator of its area. |
| `not_an_asker` | holds the permission, but is not on this conversation's list | This conversation takes requests only from the people its administrators chose. |

The reply names neither the list nor the people on it. The worker logs the
refusal with the channel account and the reason, never the text.

## Compatibility

`PutConversation` replaces the whole conversation, and an older binary rebuilds
the row from the fields it knows (`conversationRows` in
`internal/admin/channels.go`). Two consequences shape the rollout.

- **An absent field keeps what is stored.** A request without `askers` leaves
  the list as it was. Only an explicit empty list clears it. Otherwise a
  console from before this change, saving an unrelated edit, would empty the
  list and open the conversation to everybody.
- **An older binary does not keep the list.** It ignores `askers` when a
  mention arrives, and drops the field when it saves the conversation. So once
  somebody fills a list, the installation must not roll back below the release
  that introduced it. That release is a floor, stated in the CHANGELOG's
  Upgrade notes. Before that, rolling back loses nothing.

The permission check has no stored state. A rollback removes it and Slack
starts taking requests from bound people without `run:trigger` again, which is
today's behaviour.

## Rollout

The permission check refuses people who use Slack today: anybody bound who
holds only Approver or Auditor where the agent lives.

1. Before the release, count the people who started a run by mentioning the
   bot in the last 30 days and lack `run:trigger` in the scope of that run's
   agent. Counted from the runs they actually started, not from the
   conversation's scope, because a company's conversation starts agents of
   several areas. The count comes from the production database, read-only, and
   stays out of the repository.
2. If the count is not zero, the administrator decides, before the deploy,
   whether to grant those people a role carrying `run:trigger` in the agent's
   area, or to accept that they stop asking. No role carries `run:trigger`
   alone. Author, the narrowest, also lets a person publish agents and cancel
   runs in that area; Curator and Admin carry more. A narrower role is out of
   scope here.
3. Deploy to every replica before anybody fills a list. A replica still on the
   old binary would ignore the list for the mentions it handles.
4. After the deploy, ask once from a bound account without `run:trigger`,
   expecting `no_run_trigger`. Then fill a list on one conversation and ask from
   somebody bound and outside it, expecting `not_an_asker`.

## What does not change

- Binding, and who may bind: a person holding a grant inside the connection's
  scope, bound by whoever configures there (`bindingAllowed`).
- Approval from Slack, private approval messages, and who they reach.
- Watched messages, **Allowed Slack sources**, Run as, and tickets.
- What a run may do once started: it acts on behalf of the asker and its
  input is still labelled untrusted.

## Deliveries and acceptance

**Delivery 1, the core and the API.** The idempotency lookup before any check,
`run:trigger` at ask time, the `askers` field (stored, validated,
absent-keeps, never emptied by a disabled entry), the eligible-people listing,
the two refusals and the CHANGELOG floor.

Accepted when there are tests, each sabotaged once to prove it fails:

- a bound person without `run:trigger` is refused with `no_run_trigger`;
- a bound person with it, outside a filled list, is refused with
  `not_an_asker`;
- a listed person who lost `run:trigger` is refused;
- an empty list admits any bound person holding `run:trigger`;
- a save without the field keeps the list, and an empty list clears it;
- a retried ask whose run already exists under its key is settled as opened,
  even after the person lost their binding, permission or place on the list;
- a list whose only entry was disabled admits nobody, and is not treated as
  empty;
- a save adding a person not eligible under the rule above is refused, while a
  stored entry that lost eligibility is kept;
- in a company's conversation with no agent, a person who is Author in one
  area is eligible on save and may start that area's agent, and is refused
  another area's agent with `no_run_trigger`;
- the eligible-people listing answers an area's Admin and Curator for their
  area, returns only id and display name, and refuses a sibling area;
- a watched message and a ticket start as before, whatever the list holds.

**Delivery 2, the console.** A people picker for **Who may ask here** in the
conversation editor, shown only where the mode starts from mentions. Empty, it
reads "Anybody linked who may start this agent". The strip **Who can decide
from here** becomes **Linked accounts**, with one sentence: a link lets a person
act from Slack; asking also needs permission to start the agent
(`run:trigger`), and deciding needs permission to approve (`approval:act`). pt-BR and en-US. The manual
section on mentions in `slack-channels.md`.

## Out of scope

- A list per agent rather than per conversation.
- Slack user groups as askers.
- Limiting who may decide from one conversation.
- Requiring `run:trigger` of a watched message's or a ticket's Run as.

## Decisions

Kleber, 2026-12-30:

1. **Who edits the list:** administrators of the platform, a company or an
   area. *To confirm:* the conversation's door also admits curators, who can
   already delete and recreate the conversation. This note and the review
   recommend keeping them, under [Who edits the list](#who-edits-the-list).
2. **Require `run:trigger` of the asker:** yes.
3. **A refusal records the missing permission:** yes, as its own reason in
   `channel_inbox`.

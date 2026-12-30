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

### The list on the conversation

A conversation gains an optional `askers` field: platform user ids, not Slack
account ids. The binding already joins the two, and a person removed from the
platform leaves the list with nothing else to clean up.

- **Empty means today's rule** with the new permission check: any bound person
  holding `run:trigger` may ask.
- **Filled restricts**, it never grants. A person on the list who is unbound,
  disabled or without `run:trigger` is still refused.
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

Kleber asked for administrators only: platform, company or area. Curator also
holds `provider:write`, and no permission separates the two roles at this door.
This note recommends keeping the conversation's door, curators included. A
curator can already change the conversation's mode, agent and Run as, so a list
that only an Admin can edit protects nothing that a curator cannot reach around.
Leaving curators out would also need a new permission, or a check on a role
name, which the model does not do anywhere (`grants` in
`internal/domain/access.go`). See [Decisions](#decisions), 1.

On save, every listed person must exist, be enabled and hold `run:trigger`
inside the conversation's scope. Otherwise the save is refused, so the screen
never shows a list entry who could not ask. Grants change after a save, so the
check at ask time is still the one that decides.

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

1. Before the release, count the bound accounts on each connection that lack
   `run:trigger` in the scope of the conversations they use. The count comes
   from the production database, read-only, and stays out of the repository.
2. If the count is not zero, the administrator gives those people Author in
   the area, or accepts that they stop asking, before the deploy.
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

**Delivery 1, the core and the API.** `run:trigger` at ask time, the `askers`
field (stored, validated, absent-keeps), the two refusals and the CHANGELOG
floor.

Accepted when there are tests, each sabotaged once to prove it fails:

- a bound person without `run:trigger` is refused with `no_run_trigger`;
- a bound person with it, outside a filled list, is refused with
  `not_an_asker`;
- a listed person who lost `run:trigger` is refused;
- an empty list admits any bound person holding `run:trigger`;
- a save without the field keeps the list, and an empty list clears it;
- a save naming a person without `run:trigger` in the scope is refused;
- a watched message and a ticket start as before, whatever the list holds.

**Delivery 2, the console.** A people picker for **Who may ask here** in the
conversation editor, shown only where the mode starts from mentions. Empty, it
reads "Anybody linked who may start this agent". The strip **Who can decide
from here** becomes **Linked accounts**, with one sentence saying a link lets a
person ask and that deciding also needs Approver. pt-BR and en-US. The manual
section on mentions in `slack-channels.md`.

## Out of scope

- A list per agent rather than per conversation.
- Slack user groups as askers.
- Limiting who may decide from one conversation.
- Requiring `run:trigger` of a watched message's or a ticket's Run as.

## Decisions

Kleber, 2026-12-30:

1. **Who edits the list:** administrators only, of the platform, a company or
   an area. *Open:* the door also admits curators. This note recommends
   keeping it, for the reason under [Who edits the list](#who-edits-the-list).
2. **Require `run:trigger` of the asker:** yes.
3. **A refusal records the missing permission:** yes, as its own reason in
   `channel_inbox`.

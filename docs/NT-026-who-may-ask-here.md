# NT-026 — Who may ask an agent from a conversation

> **Replaced.** The list of who may ask was removed in the release after 0.172.0. A Slack account is
> now linked in one conversation instead; see the manual, *Linking an account in one conversation*.

Proposed · 2026-12-30 · Tier A: it changes who may start a run, which is
permissions and reach. Revised the same day, before any release: the asker no
longer needs `run:trigger` (see [Revision 1](#revision-1)).

## Revision 1

Delivery 1 merged (#564) asking a mention for `run:trigger` in the agent's
scope. The read-only count before the release found the people it would stop
were legitimate users: they administer one area and ask, from Slack, agents
that another area maintains. Their only way to keep asking was a role in the
agent's area, and the narrowest one, Author, would also let them publish those
agents. A role that only starts runs would be a new role, added to work around
the rule.

The rule assumed that whoever uses an agent holds a role where it lives. An
agent's area says who maintains it, not who uses it. So the permission check
is withdrawn, and Slack keeps its own rule, stated rather than implied:

- **A binding admits.** Binding a person is an administrator's act and, on a
  company's or an area's connection, needs a grant inside its scope
  (`bindingAllowed`). Being bound is what lets a person ask, as it was before
  NT-026.
- **A conversation's list restricts.** Where an administrator wants one agent
  used by a few people, the `askers` list says so. Without a list there is
  nothing extra to configure.
- **Only an enabled person asks.** The binding outlives the account, and
  before NT-026 nothing on the mention path asked the directory. A mention
  needs the binding to name a person, kind `user`, whom the directory still
  answers for. A disabled or removed person, a service account and an agent
  are refused alike. This needs no configuration and refuses only somebody a
  run may not act for.
- **Slack still asks less than the console**, deliberately: a person who holds
  only Approver or Auditor may start a run from a conversation they are bound
  to. What the run may do is unchanged: every effect goes through the Gate.

Everything else in delivery 1 stands: one outcome per ask, the agent pinned
where it was judged, the fixed reply and log code, the list and the
protections on who sees it. The sections below are amended to match.

What changes in the code, before 0.171.0 is cut:

- `mayStart` in `internal/channel/asker.go` asks the directory only whether the
  binding names an enabled person (`Kind == domain.PrincipalUser`), and refuses
  anything else with `account_disabled`; `no_run_trigger` is no longer
  written. `PrincipalByID` answers service accounts and agents too, so the
  kind is checked here, not assumed.
- Eligibility (`auth.StartersNamed`, `admin.AskerRule`) drops the role filter
  and the agent's scope: any grant in, above or inside the conversation's
  scope, for an enabled user. The picker and the save keep sharing it, and the
  save keeps judging under the connection's lock inside its transaction.
- The contract's descriptions, the CHANGELOG's Unreleased notes, and the
  tests, each sabotaged once.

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
2. the directory answers for that person: enabled, and a person rather than a
   service account or an agent;
3. if the conversation names who may ask, that person is on its list.

(Revision 1 withdrew the original step 2, `run:trigger` in the agent's scope.)

Each refusal is its own reason, so the person and the operator are told which
rule refused them.

### An ask ends opened or refused, never both

The consumer opens the run first and settles the inbox second (`handle` in
`internal/channel/consumer.go`). A worker that fails between the two leaves the
ask pending with its run already in the ledger, and the next sweep judges the
ask again. If the person lost their binding, their account or their place on
the list in between, that second judgement refuses an ask whose run exists.
The review reproduced it with a binding removed: the retry answered `unbound`
while the ledger held `run_started`. The existing binding check has this gap
today; the two new checks would widen it.

Retries are not the only way in. Two workers can hold the same ask when a lease
expires: one finds the agent active and opens, the other finds it paused, or the
binding revoked, and refuses. Both judgements were true when they were made.
Idempotency stops a second run, and does nothing about a refusal beside the
first. The review reproduced both orders.

No rule about judging fixes this, because each worker judges a different
moment. What has to be exclusive is the **outcome**, so the outcome is decided
in one place: the database, for the ask's idempotency key (`AskKey`, a digest
of the connection, the conversation and the event).

Both outcomes write one row to one table, `idem_outcomes`, whose primary key is
the idempotency key. Two rows cannot share a primary key at any isolation
level: a second insert waits for the first transaction and then fails, or
skips. So exactly one outcome lands, without a lock and without relying on
what either transaction's snapshot shows. The table holds the key, the outcome,
`opened` or `closed`, and the time. A channel ask's key is a digest. Keys of
other triggers are whatever `run_openings` already holds for them, including
one an API client chose for a manual start (`internal/httpapi/start_run.go`):
the table adds no value that is not already stored.

- **Opening writes `opened`.** The trigger that already claims the key in
  `run_openings`, `claim_run_opening` (migration 0126), also inserts the
  outcome, in the transaction that inserts `run_started`, whichever binary
  wrote it. A concurrent opening still loses on `run_openings` first, as
  today. An opening under a closed key fails on `idem_outcomes`' key, whose
  constraint name does not contain `idem_key`, so the ledger reads it as a new
  `ErrKeyClosed` and not as the idempotency conflict it answers with a run.
  Because the trigger is the database's, a binary from before this change
  cannot open a closed key either. At REPEATABLE READ or above the same conflict
  may surface as a serialization failure. The opening then fails as a
  database error does today, the ask stays pending, and the next sweep meets
  the closed key.
- **Refusing writes `closed`,** with `on conflict do nothing`, in the
  transaction that settles the inbox row as refused. If the insert lands, the
  refusal stands and is said. If it does not, the transaction rolls back, and
  the worker reads the key's outcome in a new statement: `opened` settles the
  ask as opened with the run `RunByIdemKey` names, and `closed` settles it as
  a duplicate. At REPEATABLE READ or above, a conflict with a row committed
  after the snapshot surfaces as a serialization failure instead, and the
  refusal is retried from the start. It never commits beside an opening.
- **The migration backfills** `opened` for every key already in
  `run_openings`, before and after creating the trigger, the two passes 0126
  uses. Without it, a retried ask from before the release could close a key
  whose run already exists. The migrator runs a file in one transaction
  (`applyOne` in `internal/ledger/migrate_apply.go`), and at REPEATABLE READ
  both passes would read the same snapshot: an opening an older worker
  commits between them would be missed by both. So the file's first statement
  sets the transaction to READ COMMITTED, before any query, whatever the
  database's default. Each pass then reads what has committed by its start,
  and the second sees every opening the first could not.

Every worker follows the key's outcome, whatever it judged:

| The worker judged | The key | It records |
|---|---|---|
| open | free | the run it opened |
| open | opened by another worker | that run, opened (the opener's lookup, as today) |
| open | closed | a duplicate: settled silently, no run, no reply |
| refuse | free | the refusal, said once |
| refuse | opened | the run, opened: the refusal is dropped and never said |
| refuse | closed | a duplicate: settled silently, no reply |

**A duplicate is settled, not left pending.** A key can be closed while the
inbox holds a pending row for it. Retention deletes old `channel_inbox` rows
(`eraseChannelOperationalRows` in `internal/admin/erasure_sweep.go`), and Slack
can deliver the same event again afterwards, which `Receive` records as a new
pending row. That ask was already answered. It is settled with the reason
`duplicate`, as a silent refusal already counted as said, so nobody is told a
second time and no run starts. A key that is `opened` already answers a
redelivery with its existing run, as the opener does today.

`idem_outcomes` is never updated or deleted. It holds one row for every key
`run_openings` holds, from every trigger, plus one for each refused ask, so it
grows about as `run_openings` does today.

What a run carries is what the worker that opened it judged. A binding, an
account or a place on the list withdrawn while that worker was opening does not
stop that one run, which is
true of every trigger today, the console's included, and the ledger records
whom it ran for. A later ask is judged afresh.

This covers every refusal of an ask that is not a ticket, not only the new
two: a missing binding, a conversation that starts nothing, an agent that is
paused. A ticket's asks keep their own path.

### The list on the conversation

A conversation gains an optional `askers` field: platform user ids, not Slack
account ids. The binding already joins the two.

- **Empty means today's rule:** any bound person who is enabled may ask.
- **Filled restricts**, it never grants. A person on the list who is unbound or
  disabled is still refused.
- **Only an administrator opens it.** Entries are never dropped automatically.
  A person who is disabled or removed stays on the list as an entry that admits
  nobody, and the console marks it "Not offered by the picker". A list whose every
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

Curators stay at it (see [Decisions](#decisions), 1). A curator can already
change the conversation's mode, agent and Run as, and can delete the
conversation and create it again without a list. A list only an Admin could
edit would protect nothing a curator cannot reach around, and leaving curators
out would need a new permission or a check on a role name, which the model does
not do anywhere (`grants` in `internal/domain/access.go`).

### Who is eligible

Who may be put on a list, on save and in the console's picker: an enabled
person holding any grant in the conversation's scope, in a scope above it, or
in an area inside it. A person added who is not eligible refuses the save.

This is not the binding rule, and the two may disagree. A binding is judged at
the connection's scope (`bindingAllowed`), eligibility at the conversation's.
A person with grants only in a sibling area may be bound to an inherited
connection, and so ask in an open conversation of another area, yet cannot be
put on that conversation's list: restricting a conversation may leave out
somebody who asked there before. The reverse also holds: a person with a grant
only at the company is eligible for an area's list but cannot be bound to the
area's own connection, so they are listed and still cannot ask. The picker
keeps the conversation's scope because it must not show an area the people of
its siblings. An entry already stored is
kept as it is, eligible or not, so saving an unrelated edit never fails because
somebody lost a grant.

Whether the conversation names its agent no longer matters here: with no
permission asked at ask time, the agent's scope has nothing to add.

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

No run starts, so no step is written to the run ledger. The ask's key is
closed in `idem_outcomes`, and a closed key stays closed. The ask is settled
in `channel_inbox` as `refused`, like every other refusal, with one of three
new reasons:

| Reason | When | What the person reads |
|---|---|---|
| `account_disabled` | bound, but not to an enabled person: disabled, removed, a service account or an agent | This account cannot start agents. Ask an administrator. |
| `not_an_asker` | enabled, but not on this conversation's list | This conversation takes requests only from the people its administrators chose. |
| `duplicate` | a pending row meets a key already `closed`, as a redelivery after retention does; two workers racing for one row do not, since the loser claims nothing and the row keeps the winner's reason | Nothing: it is settled as already said |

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
  Upgrade notes. Before that, rolling back loses no conversation
  configuration.

The check of the directory has no stored state. A rollback removes it, and a
disabled person still bound can ask again, which is the previous behaviour.

`idem_outcomes` and its trigger are the database's, so the migration holds
older binaries to them: an old worker cannot open a key a new worker closed. An
old worker refuses without closing, so while replicas of both versions run it
can still refuse an ask a new worker opened, which is today's behaviour in that
window. After a rollback the trigger stays and keeps a closed key from opening
a run, and no binary writes new ones. An old worker reads that refusal as a
sequence conflict, so a redelivery of a closed ask stays pending and is retried
rather than settled. Neither needs a floor.

## Rollout

No person who asks today is refused unless their account is disabled, so there
is nothing to count or grant before the release. A Slack account linked to a
service account or an agent, which the previous release let start runs, is
refused too.

1. Deploy to every replica before anybody fills a list. A replica still on the
   old binary would ignore the list for the mentions it handles.
2. After the deploy, fill a list on one conversation and ask from somebody
   bound and outside it, expecting `not_an_asker`. Then ask from somebody on
   it, expecting a run.

## What does not change

- Binding, and who may bind: a person holding a grant inside the connection's
  scope, bound by whoever configures there (`bindingAllowed`).
- Approval from Slack, private approval messages, and who they reach.
- Watched messages, **Allowed Slack sources**, Run as, and tickets.
- What a run may do once started: it acts on behalf of the asker and its
  input is still labelled untrusted.

## Deliveries and acceptance

**Delivery 1, the core and the API.** `idem_outcomes` with its trigger,
backfill and migration, refusals that close the key, the duplicate settle,
the directory check at ask time, the `askers` field (stored, validated,
absent-keeps, never emptied by a disabled entry), the eligible-people listing,
the two refusals and the CHANGELOG floor. The outcome key lands in its own
first commit, with its tests, before any change to who may ask: the new
refusals rely on it.

Accepted when there are tests, each sabotaged once to prove it fails:

- a bound person who is disabled or removed is refused with
  `account_disabled`, and so are a bound service account and a bound agent,
  enabled or not;
- a bound, enabled person whose only role is in another area starts the agent
  in an open conversation, and so does a bound, enabled person with no role at
  all; the same person is refused with `not_an_asker` once a filled list leaves
  them out;
- a bound person outside a filled list is refused with `not_an_asker`;
- a bound person holding only Approver where the agent lives may ask where no
  list restricts the conversation, and where one names them;
- an empty list admits any bound person who is enabled;
- a save without the field keeps the list, and an empty list clears it;
- a retried ask whose run already exists under its key is settled as opened,
  even after the person lost their binding, account or place on the list;
- contention tests against Postgres, two consumers on one ask with a reserved
  observer: one opening while the other refuses for a revoked binding, and one
  opening while the other is declined because the agent was paused. Each runs
  in both orders of completion. The ask ends opened with one run and no
  refusal said, or refused with the key closed and no run, never both. Each
  is run at READ COMMITTED and at REPEATABLE READ. They fail when the
  trigger stops writing `opened`, and again when the refusal commits without
  its `closed` row landing;
- a run_started inserted by plain SQL, as an older binary would, under a
  closed key is refused by the database;
- a worker that dies between closing the key and settling the inbox leaves
  neither, because the two are one transaction;
- an ask refused, then erased by retention, then delivered again, is settled
  as `duplicate` with no run and no second reply;
- a retried ask from before the migration, whose run exists, is settled as
  opened, because the backfill wrote `opened` for its key;
- an older binary's opening that commits between the migration's two passes,
  with the database's default set to REPEATABLE READ, is backfilled by the
  second pass; the test fails without the file's READ COMMITTED statement;
- a list whose only entry was disabled admits nobody, and is not treated as
  empty;
- a save adding a person not eligible under the rule above is refused, while a
  stored entry that lost eligibility is kept;
- a person with any grant in, above or inside the conversation's scope is
  eligible on save; a person with grants only in a sibling area is not;
- the eligible-people listing answers an area's Admin and Curator for their
  area, returns only id and display name, and refuses a sibling area;
- a watched message and a ticket start as before, whatever the list holds.

**Delivery 2, the console.** 0.171.0 was cut with delivery 1 and is held, not
deployed. Delivery 2 ships in the next release, and both reach production in the
same deploy, so nobody meets a list the console cannot show.

Who acts: an Admin or Curator editing a conversation, a handful of times, rarely.
Who is affected: the people who mention the bot in that conversation.

- **The field "Who may ask here".** In the conversation editor, shown only where
  the mode starts from mentions (`mentions` and `both`) and the scope is not the
  installation. A conversation in `announce` or `watch` may keep a stored list
  that is not in force; the field is hidden there and the list is left as it
  is. People are
  added from a list read from `GET /admin/conversation-askers` for the
  conversation's scope, as the approvals section adds from
  `useEligibleApprovers`, and removed one by one. The list is asked for only
  while the field is shown. Empty, the field reads "Anybody linked may ask
  here". A stored entry the picker does not offer is marked "Not offered by the
  picker" and stays until somebody removes it. The mark is neutral on purpose:
  such a person may be disabled, and refused, or enabled with no role there any
  more, and still able to ask, because asking needs no role (Revision 1).
- **A save sends the list only when the person changed it.** Otherwise
  `askers` is left out and the server keeps what is stored, whatever it holds by
  then. A list sent unchanged would overwrite a change another administrator
  saved meanwhile: an empty one would reopen a conversation somebody just
  restricted, and a filled one would put back a person somebody just removed.
  When the person did change it, the save sends the whole list as they left
  it, `[]` if they removed the last entry; two people changing the same list at
  once is settled as for every other field of the conversation, by whichever
  save lands last. The field is never sent while it is hidden.
- **Failures are not an empty list.** While the eligible people are loading, or
  if they could not be read, the control is disabled and says so; it never offers
  "anybody" in their place. A save refused because somebody added is not
  eligible shows the server's message, as every other refusal of this form does.
- **The conversation list says a room is restricted.** A row whose conversation
  carries `restrictedAskers` shows "Restricted". For whoever may change the
  conversation it adds how many people are on the list, counted from `askers`;
  anybody else sees the mark alone. Names are shown in the editor, where the
  picker is already loaded: the listing carries ids only, the people listing
  answers an area 403, and reading names per row would be a request per
  conversation.
- **The strip "Who can decide from here" becomes "Linked accounts"**, with one
  sentence: a link lets a person ask from Slack; deciding also needs permission to
  approve (`approval:act`).
- **pt-BR and en-US in parity**, and the manual section on mentions in
  `docs/manual/*/slack-channels.md` with its site copies: who may ask, the list,
  and the three refusals a person can read.

Accepted when there are tests, each sabotaged once:

- the field is shown for `mentions` and `both`, and hidden for `announce`,
  `watch`, `ticket` and the installation;
- a save that changed the list sends it, `[]` after the last entry is removed;
- a save that did not change the list sends no `askers`, whether the list was
  empty or filled, and so does a save while the field is hidden;
- a stored entry the picker does not offer is marked "Not offered by the
  picker", is kept, and is sent only within a list the person changed;
- a failed or loading listing disables the control and is never drawn as
  "anybody";
- a restricted row is marked, with the count for whoever may change it and the
  mark alone for anybody else;
- the strip is titled "Linked accounts" in both languages.

## Out of scope

- A list per agent rather than per conversation.
- Slack user groups as askers.
- Limiting who may decide from one conversation.
- Requiring `run:trigger` of an asker, or of a watched message's or a
  ticket's Run as (Revision 1).

## Decisions

Kleber, 2026-12-30:

1. **Who edits the list:** the conversation's door, `provider:write` at its
   scope: Admin and Curator, of the platform, a company or an area. A curator
   can already delete and recreate the conversation, so leaving them out would
   protect nothing (see [Who edits the list](#who-edits-the-list)).
2. **Require `run:trigger` of the asker:** yes. **Withdrawn the same day
   (Revision 1):** the count showed it stops legitimate users, and the
   narrowest role that satisfies it also lets them publish the agents they
   ask. A binding admits, a list restricts.
3. **A refusal records its reason:** yes, as its own reason in
   `channel_inbox`. Since Revision 1 the reasons are `account_disabled`,
   `not_an_asker` and `duplicate`.

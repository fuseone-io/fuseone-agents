# NT-021 — Governed Keycloak clients: disable and enable

Status: delivered in 0.163.0 · Amendment 1 (reach by prefix): proposed,
2026-12-19 · extends [NT-009](NT-009-governed-connectors.md)

## What this is

A native connector that lets an agent disable and re-enable a Keycloak client
in one configured realm. The use case is a fast response: an agent that
detects abuse, or a person who tells it in a channel, takes an application off
Keycloak without waiting for an administrator to open the console.

It manages **clients only**. Users, brute-force lockouts and token revocation
are out of scope (see the end of this note).

The connector is native, not an MCP server, for the same reason as Cloudflare:
the realm, the set of clients that may be touched and the refusals live in
code, not in the judgement of the model that asks for the action.

## Amendment 1 — reach by clientId prefix (proposed)

Not delivered. Until it ships, 0.163.0 runs the managed list described in
the original note.

0.163.0 shipped a **managed list**: the operator typed each client's
`clientId` and its internal id, at most 100 entries. A realm with more than
400 clients cannot be run that way. Every new application meant one more
pair copied by hand, and a client nobody had listed could not be disabled
during an incident, even with a person approving. That is exactly when the
connector is needed.

This amendment replaces the managed list with a **reach**:

- the operator registers `clientId` prefixes (for example `teste-`), and a
  list of excluded `clientId`s: exact names kept out of reach;
- the agent acts on any client whose `clientId` starts with a registered
  prefix, unless that name is excluded, built in, or the connector's own
  client;
- the worker resolves the internal id by exact `clientId` at call time. The
  operator no longer copies internal ids.

Three decisions of the original note change with it, and each is restated
where it lives:

- **Lookup by name.** The runtime now looks a client up by its exact
  `clientId`, which the original note ruled out for that delivery ("Nothing
  in this delivery looks the pair up remotely"). The lookup runs in the
  worker, as that note required of any future lookup.
- **The approval binds the name, not the internal id** ("The approval names
  the exact clientId").
- **A mandate reaches clients that enter a prefix after it was signed, by
  creation or rename, by anyone who can create or edit a client in the
  realm** ("The reach widens a mandate").

**The identity of the policy is the `clientId`.** Prefixes and exclusions are
names, and the reach is evaluated on the name a client carries when a call
starts: at the local guards, and again when the lookup and the preflight read
confirm the name. Creating or renaming a client re-evaluates it for every
later call: a client whose
name enters a prefix enters the reach, and one whose name leaves it, or
becomes an excluded name, leaves the reach. An exclusion keeps a name out, not
an object: an excluded client renamed to a name under a prefix is in reach
under its new name. Keycloak's internal id is used only to execute and to
audit a call, never to decide it. A rename that lands while a write is
already running is not re-evaluated; it is the fourth race in "The update
mechanism".

The sections below are rewritten for the reach. Where they still say
"managed", they mean "in reach".

## Actors and surfaces

- **The operator** creates a `keycloak` instance in the console (Integrations →
  Connectors). That instance holds the address, the realm, the connector's own
  client and its sealed secret, the `clientId` prefixes in reach, and the
  excluded `clientId`s.
- **The agent** calls `keycloak.<instance>.<operation>` during a run. It names a
  `clientId` in reach. It never names a realm, a URL or an internal id.
- **A person** stands behind every write. That person approves the card, or
  signed the standing mandate that released the call.

## Operations

| Operation | Effect | Approval | Arguments |
|---|---|---|---|
| `keycloak.list_clients` | read | none | optional `clientIdPrefix` |
| `keycloak.get_client` | read | none | `clientId` |
| `keycloak.disable_client` | write | policy | `clientId`, `reason` |
| `keycloak.enable_client` | write | policy | `clientId`, `reason` |

The writes are `write`, not `destructive`. The catalogue reserves destructive
for what cannot be undone, and every disable is undone by an enable. That holds
only for the clients this connector agrees to touch (see "The update
mechanism").

**Every name the agent sends is validated before anything else.** The
`clientId` of `get_client` and of both writes, and `clientIdPrefix` when
present, must pass the name rule of "Configuration": non-empty, no surrounding
space, no control character, at most 255 characters. Otherwise the call
answers `connector_bad_arguments` before the token is requested and before any
network call. Under the managed list an argument could only match a stored
entry; under a reach the argument itself reaches Keycloak's URL, so the rule
moves to the arguments.

A `clientId` is **in reach** when all of these hold:

- it starts with one of the instance's prefixes. The comparison is byte for
  byte: Keycloak's `clientId` is case-sensitive, and an exact lookup of
  `APP-ONE` does not find `app-one` on 17.0.1 or on 26.8.3. Both versions
  refuse a second `dup-one` with 409 but accept `DUP-ONE` beside it, so two
  names that differ only in case are two clients;
- it is not a built-in client, and not the connector's own client (see
  "Configuration");
- it is not one of the instance's excluded `clientId`s.

**Every operation refuses a `clientId` out of reach before any network
call.** This includes `get_client`: the connector is not a way to browse the
realm. The refusal is `connector_guard_refused`, and the result says which
rule refused, from a fixed vocabulary: `out_of_reach`, `excluded`,
`built_in`, or, after the read, `unsupported`. It carries no remote text. An
agent that hears "out of reach" can tell the person what to change; the
0.163.0 answer said only that a guard refused.

`list_clients` returns the clients in reach, sorted by `clientId`, each with
its internal id, `enabled` and a `state`:

- `present`: the client can be disabled and enabled;
- `unsupported`: the client uses a feature the update mechanism refuses.

The optional `clientIdPrefix` narrows the list. It must itself start with one
of the instance's prefixes, or the call is refused as `out_of_reach`. When it
is present it becomes the only prefix the search uses: the connector asks
Keycloak for it alone, not for each configured prefix, and applies the reach
rule to what comes back.

**How the list is read, and its bounds.** For each prefix (or for `clientIdPrefix` alone), the connector asks
`GET /admin/realms/{realm}/clients?clientId=<prefix>&search=true&first=<n>&max=100`.
Keycloak's search is a **case-insensitive substring match in which `_` and
`%` act as wildcards**, on 17.0.1 and on 26.8.3 alike: `app_one` with
`search=true` also returns `App-One`, `app%one` and `x-app-one`. So the search
only narrows the request; it never decides reach. The connector keeps only the
clients that are in reach by the rule above, and removes duplicates by
internal id. It reads at most five pages of 100 per prefix, and the call
returns at most 100 clients. When either bound stops it, the result says
`truncated: true`, and the agent narrows with `clientIdPrefix`. A realm of a
few hundred clients is read whole under one prefix.

The list representation on 26.8.3 carries the client `secret`, even with
`briefRepresentation=true`; 17.0.1 omits it. The list is decoded into the same
fixed struct as the read by id, which drops `secret` at decode.

**Every result is `untrusted`.** Under a reach the `clientId`s that
`list_clients` returns come from Keycloak, and anyone who can create or rename
a client in the realm chooses them. The whole result of `list_clients`,
`get_client` and of a completed write carries `LabelUntrusted`, whether or not
it holds `name` or `description`. A regression test asserts the label on a
result that has neither.

### Decisions: who releases a write

Both writes refuse a call without `call.DecidedBy` and answer
`connector_needs_decision`, whatever the policy says. This is the rule
`cloudflare.unblock_ip` already follows. An allow policy cannot make the
connector act unattended: either a person clicked, or a standing mandate
released the call, and the mandate records its author in `DecidedBy`
(`internal/engine/act.go`, `standingDecide`).

A fast disable is a standing mandate on `disable_client`. While the mandate
holds, the call executes at once, and the ledger names the person who signed
the mandate.

When a person in a channel asks the agent to disable a client, that request is
a request, not a decision. The call is still released by a mandate or by a
click. Being able to write a message does not mean being able to switch an
application off.

Our recommendation is not to grant a mandate on `enable_client`. Disabling closes
access, which is the safe direction during an incident. Enabling reopens it,
and reopening is exactly what an attacker would ask for. Standing mandates are
granted per tool, so this is the operator's choice and needs no engine change.
The connector cannot enforce it, because `engine.Call` does not say whether a
click or a mandate released the call.

### Decisions: the approval names the exact clientId

Both writes return an `ApprovalBinding`, the mechanism SQL and Gravitee
already use. It is a versioned digest (`keycloak-contract/v2`) of:

- `BaseURL`, `Realm` and the connector's `ClientID`;
- the `clientId` the call names;
- the operation.

A call whose `clientId` is out of reach binds nothing, as before.

`Reserve` recomputes the digest before execution, and the write recomputes it
once more before its first network call: the worker reloads its instances
between the two, and a call must run under the contract that was approved. A
card approved for one client cannot execute against a different one, and the
same holds for a changed realm, URL or connector client. A client taken out of
reach after approval is refused by the reach guard at call time.

**The internal id is no longer bound.** v1 bound the managed entry's internal
id, which the operator had typed. Under a reach there is no stored id to bind,
and the binding is computed without network access. The worker resolves the
id at call time, by exact `clientId`. Consequence: if the name comes to
designate another client between the approval and the call, the call acts on
that one. Any reassociation does it: deleting the client and creating another
under the name, or renaming it away and renaming another client to the name.
We accept that. The person approved a name, the card shows that name, and
Keycloak keeps `clientId` unique within a realm, so at any moment the name
designates one client. The result records
the internal id that was acted on.

The version moves from v1 to v2. An approval pending from 0.163.0 carries a
v1 digest and is refused as `connector_contract_changed` under the new
binary: it was approved under a contract that no longer exists.

### Decisions: the reach widens a mandate

A standing mandate is bound to the tool, the agent, the scope, a daily cap
and an expiry (`internal/standing/store.go`). It is not bound to a contract
digest. A mandate on `disable_client` therefore covers every client in reach
at the moment of the call.

Under a reach, that includes **clients that enter a prefix after the mandate
was signed, by creation or by rename, by anyone who can create or edit a
client in the realm**, not only by the platform operators who configured the
instance. Under the managed list, only an operator's edit could widen a
mandate. Now a Keycloak administrator who creates `teste-new`, or renames a
client to it, places it under every mandate on an instance whose prefix is
`teste-`. We accept that, and we accept it explicitly:

- the prefixes say in advance which names are in reach. Choosing them is an
  operator act; creating or renaming a client under one is a decision to
  put it there;
- built-in clients and the connector's own client are refused whatever the
  prefixes say. The exclusions take out any other name that matches a prefix
  but must stay out of reach, for as long as a client carries that name;
- the mandate keeps its cap and its expiry;
- the reach is an operator act, recorded as an admin event. The event carries
  the endpoint (`baseUrl`, `realm`, `clientId`), the prefixes and the
  excluded `clientId`s after the write, the prefixes and exclusions added and
  removed against the stored row, and how many active mandates each write
  tool has in a scope the instance reaches. The counts are taken in the
  write's own transaction, after the row lock;
- the console shows, next to the prefixes, how many active mandates cover
  each write. It says, in every case, that those mandates reach any client
  that enters a prefix later, by creation or rename. Adding a prefix, or
  removing an exclusion, warns that the mandates now reach every client the
  change brings into reach. The count comes from the instance's detail,
  which only a connector configurer reads, and it is the audit's own query under the runtime's reach: the
  console neither needs the permission to list standing approvals nor
  restates the reach rule. It is read when the form opens, so it is
  information, not a fence; the admin event records the count taken under the
  row lock;
- removing an instance revokes none of its mandates: they are bound to tool
  ids, which carry the instance's name, and `standing_approvals` has no key to
  the instance. A new instance saved under a removed one's name and scope is
  released by them. Before that save, the form asks
  `GET /admin/integrations/connectors/keycloak-mandates` for the name and scope
  being typed: the same aggregates, to a connector configurer at that scope,
  and it says so when the count cannot be read rather than showing none.

Revoking mandates when the reach changes would need a contract binding on
standing grants. That is an engine change, and it is not part of this note.

## The update mechanism

Keycloak has no endpoint that toggles one client's `enabled` flag. The only
path is `PUT /admin/realms/{realm}/clients/{id}`. In both versions in use, that
path runs code which **acts on fields the request omits**. We read the
source of 17.0.1 and of 26.2.5 (`ClientResource.update` and
`updateClientFromRep`), and confirmed the 26 column against a running 26.8.3
by sending `{"enabled": false}` alone:

| Omitted field | 17.0.1 | 26.2.5 and 26.8.3 |
|---|---|---|
| `serviceAccountsEnabled` | the service account user is **removed** | kept (fixed) |
| `authorizationServicesEnabled` | the resource server is **deleted**, with every policy and permission | same |
| secret rotation | — | every update **removes** the rotation info: the previous secret in its grace period and the current secret's expiration |

Sending `authorizationServicesEnabled: true` is not a way out. Keycloak then
calls `ResourceServerService.create`, which requires `manage-authorization`
on the realm.

Reading the whole representation and sending it back is not a way out either:

- it carries the client secret through the worker;
- the endpoint has no optimistic control, so the resend overwrites any change
  made in between;
- it still runs the authorization and rotation paths above.

So the connector **restricts the clients it supports** and sends a body that
neutralises the one omission it can neutralise:

1. **Preflight read.** Read the client by its internal id. The response is
   decoded into a fixed struct, and the `secret` field is dropped at decode.
2. **Refuse when the update would cause damage.** The answer is
   `connector_guard_refused`, and `list_clients` shows the client as
   `unsupported`:
   - `authorizationServicesEnabled` is `true`;
   - any secret-rotation attribute is present: `client.secret.expiration.time`,
     `client.secret.rotated`, `client.secret.rotated.creation.time` or
     `client.secret.rotated.expiration.time`.

   Public and bearer-only clients are supported. They can have no service
   account and no Authorization Services, and they hold no secret, so none of
   the three paths in the table has anything to damage. The contract test
   covers one of each.
3. **Write a minimal body that echoes the read:**
   `{"enabled": <target>, "serviceAccountsEnabled": <as read>}`. With the value
   echoed, 17.0.1 keeps the service account.
4. **Read again and compare** the fields the mechanism must not touch:
   `clientId`, `serviceAccountsEnabled`, `authorizationServicesEnabled` and
   the attribute keys. If anything other than `enabled` moved, the answer is
   `connector_needs_attention` and the run says what moved. A `clientId` that
   moved is the fourth race below: the write has already acted.

What this does not cover is a race. Keycloak offers no compare-and-set on this
endpoint, and nothing in the connector bounds the time between the preflight
read and the write. A change an administrator makes to the client in between
is undone by the write, in three ways, and a fourth race acts on a client
that has just left the reach:

- **Authorization Services enabled** in between: the write omits the field, so
  Keycloak deletes the new resource server with its policies and permissions.
- **Secret rotation started** in between, on Keycloak 26: the write removes the
  rotation attributes, and with them the previous secret an application may
  still be using.
- **Service account switched on or off** in between: the write echoes the
  value it read, so the switch is reverted.
- **Renamed out of reach** in between, out of every prefix or to an excluded
  name: the write targets the internal id fixed by the lookup, so it still
  disables or enables the client, which by then is out of reach. The write
  sends no `clientId`, so the rename itself is kept.

The post-write check cannot see the first three. In each case the write
leaves the field as the preflight read it, so nothing the check compares has
moved. It does see the fourth when the new name is still in place at the
read-back: the `clientId` moved, and the answer is
`connector_needs_attention`. The action has already happened by then; the
answer reports it, it does not prevent it. A rename reverted before the
read-back is not seen at all. Without a compare-and-set in Keycloak none of
the four can be closed. We accept the window and document it. The operator
manual tells operators not to change Authorization Services, secret rotation
or the service account of a client while it is in reach, and to rename one
only through the procedure below.

**Taking a client out of reach is not an immediate fence.** A client leaves
the reach when its name is excluded, when its prefix is removed, or when it
is renamed out of every prefix. **A rename alone is not a fence at all:** a
write already past its lookup still acts on the renamed client (the fourth
race), and a rename is not a configuration save, so the reload evidence
below says nothing about it. To take a client out of reach safely, change the
configuration first; rename it in Keycloak only after the procedure below.

Each worker reloads connector instances every 30 seconds (`connectorRefresh` in
`cmd/agentd/connectors.go`); a reload that fails logs a warning and keeps the
previous configuration; and a call that has already started finishes with the
instance it started with. Nothing bounds how long that call takes: a write
makes up to five requests (token, lookup by `clientId`, read, update, read
again), the 30-second limit applies to each request and not to the write,
and a paused process has no limit. So the manual's procedure rests on evidence, not on a delay:

1. stop new writes: revoke the standing mandates on both write tools and
   approve no Keycloak card until the end;
2. take the client out of reach in the configuration: exclude its current
   name, or remove its prefix;
3. confirm that nothing can still write with the old configuration: every
   worker logged `governed connector instances loaded` after the save with
   no `governed connector refresh failed` since, and every write that started
   before has a `tool_returned` after its `tool_called` in the ledger.
   Restarting every worker after the save establishes both: a worker loads
   the current configuration before it runs anything, and does not start
   without it;
4. change the client in Keycloak, a rename included, then list it again.

Waiting a fixed time instead of step 3 is a mitigation, not a safe procedure,
and the manual says so. A call approved before step 2 and run after a worker
reloaded is refused: the client it names is no longer in reach.
Nothing reports when the old configuration is out of use; that would need its
own mechanism. None of this covers a request Keycloak has already received and
is still processing.

The contract tests (see "Versions") prove this whole table against a real
server.

## Configuration

```go
type KeycloakConfig struct {
    // BaseURL is the server root as the operator reaches it, including any
    // context path. Keycloak 17+ on Quarkus serves at the root; the legacy
    // WildFly distribution and some proxies serve under /auth. The code
    // appends /realms/... and /admin/realms/... and nothing else: no path
    // segment is hard-coded.
    BaseURL string
    // Realm is the only realm whose clients this instance reads or writes,
    // and the realm the connector's own client lives in.
    Realm string
    // ClientID is the connector's own confidential client in Realm. Its
    // secret is the instance's sealed Token.
    ClientID string
    // ClientPrefixes put in reach every client whose clientId starts with
    // one of them, byte for byte. Empty means no client is in reach.
    ClientPrefixes []string
    // ExcludedClientIDs are exact clientIds kept out of reach whatever the
    // prefixes say, for as long as a client carries that name. They exclude
    // names, not objects: a rename re-evaluates the reach.
    ExcludedClientIDs []string
}
```

There is no `AuthRealm`. The connector's own client must live in the target
realm:

- in the target realm, administration roles come from its own
  `realm-management` client;
- in `master`, administering another realm goes through a different client,
  `<realm>-realm`;
- a third, ordinary realm gets no rights over the target at all.

Administration from `master` would be a separate, explicit mode, and nothing
here needs it.

Validation:

- **`BaseURL`:** must pass `netguard.ValidateHTTPURL`. It may carry a path
  (`https://sso.example/auth` or `https://sso.example`). It may not carry
  userinfo, a query or a fragment, and a trailing slash is trimmed. Plain
  `http` is accepted for in-cluster addresses, as the Elasticsearch connector
  allows.
- **`Realm`:** required, contains no `/`, and is path-escaped every time it is
  used. No realm name appears in code.
  - `master` is refused. Keycloak reserves that realm for administration, and
    its clients include the `<realm>-realm` clients that administer every
    other realm. Administration through `master` is out of scope, and so is
    managing `master` itself.
- **`ClientID`:** required. The instance also needs a token, which is the
  client secret.
- **`ClientPrefixes`:**
  - at most 10;
  - each is a non-empty name by the same rule as a `clientId`: no
    surrounding space, no control character, at most 255 characters;
  - none appears twice. Prefixes may overlap (`app-` and `app-pay-`); the
    second is redundant, not wrong;
  - there is no minimum length. A one-character prefix is close to the whole
    realm, and that is the operator's decision. A prefix that matches a
    built-in client (`a` matches `account`) is accepted: the built-ins are
    refused per call, not per prefix.
- **`ExcludedClientIDs`:**
  - at most 100 exact `clientId`s, by the same name rule, none twice;
  - an excluded name need not match a prefix; one that does not simply has
    no effect.
- **Always refused**, whatever the prefixes and the exclusions say:
  `account`, `account-console`, `admin-cli`, `broker`, `realm-management`,
  `security-admin-console`, and the instance's own `ClientID`. The last keeps
  the connector from locking itself out. The refusal is checked at call time,
  so a configuration saved before a rule existed cannot get around it.

The operator enters names only. The worker resolves a `clientId` to Keycloak's
internal id at call time, with the exact lookup
`GET /admin/realms/{realm}/clients?clientId=<clientId>`, without `search`. On
17.0.1 and on 26.8.3 that lookup matches exactly and is case-sensitive; with
`search=true` it would not be. The connector requires exactly one result
whose `clientId` is byte-equal to the one asked for. No result answers
`connector_upstream_not_found`; anything else fails closed as
`connector_upstream_failed`. A lookup from the API process is still ruled out:
NT-009 lets only the worker reveal a connector credential, during execution.

**Instances saved by 0.163.0.** Their `ManagedClients` field is no longer
read: the field is gone from the struct and the settings decoder ignores
unknown fields. Such an instance reaches no client until its prefixes are
set, so it fails closed. The release notes say so, and the operator enters the
prefixes once.

**Rollback.** 0.163.0 ignores `ClientPrefixes` and `ExcludedClientIDs` and sees
an empty managed list, so a rolled-back worker reaches no client: it fails
closed, it does not widen. A save from the 0.163.0 console rewrites the row
without the two fields, so after rolling forward again the operator enters
them again. No new floor is needed for safety; the floor for not losing the
configuration is this release, once a prefix is stored.

### The secret is bound to the endpoint

The connector secret belongs to one endpoint. An edit to a `keycloak` instance
that changes `BaseURL`, `Realm` or `ClientID` **must carry the token again**.
Without it, the write is refused, and a stored secret never follows a changed
endpoint.

## Authentication and permission profiles

The connector logs in as a client, never as a user. It uses the
`client_credentials` grant of its own confidential client, which has **Service
accounts enabled**:

```text
POST {BaseURL}/realms/{Realm}/protocol/openid-connect/token
grant_type=client_credentials, client_id={ClientID}, client_secret={Token}
```

It requests one access token per call. That token is never cached, stored,
logged or returned.

The permissions depend on the Keycloak version:

- **RBAC — the supported profile, on every version, with the risk accepted.**
  - The service account holds the `realm-management` roles `view-clients` and,
    for the writes, `manage-clients`.
  - Those roles reach every client in the realm. `manage-clients` can also
    rotate secrets and edit redirect URIs.
  - The connector's guards are the only thing that narrows it. The instance
    card says so.
- **FGAP v2 (Keycloak 26.2+) — the narrower profile we want, not supported.**
  - The intent: a realm with admin permissions enabled, a service account with
    no `view-clients` or `manage-clients` (broad roles are granted before
    fine-grained evaluation runs, so holding them would void the restriction),
    and FGAP permissions on the managed clients only.
  - No minimal working set has been proven; see the status below. The
    operator manual prints only the RBAC profile, and nothing in the connector
    depends on FGAP.

**The admin API audience, on 26.8.3.** Whatever the profile, Keycloak 26.8.3
refuses an admin API token whose audience does not name the realm's admin API,
with 401 (`admin.audienceCheckEnabled`, on by default). 26.2.5 does not check;
the release in between that introduced the check was not traced. A service
account token gets that audience only from the realm's `kc-admin-api` client
scope, which a new client does not have. So the operator assigns `kc-admin-api`
to the connector's client as a default client scope. The connector requests no
scope: both versions answer `invalid_scope` for a scope the client lacks, and
17 has no such scope at all. If the step is skipped, the connector answers
`connector_upstream_refused_auth`. A contract test proves both halves on
26.8.3.

**Status of the FGAP v2 profile: not proven, not supported yet.** Against
26.2.5, a realm with admin permissions enabled and a `view` permission on one
client, granted to the connector's service account by a user policy or by a
client policy, let the account *list* that client, but reading it by id still
answered 403, with and without `query-clients`. Until a contract test shows a
minimal working set, and the same set minus one permission refused, the
connector documents and supports the RBAC profile on every version. Stage can
use RBAC like production. The experiment ran on 26.2.5; FGAP v2 on 26.8.3 is
left for a later investigation, and `view-clients` stays the conservative
guidance until then.

## How one write runs

1. **Local guards, before any network call:**
   - the arguments decode, and the `clientId` passes the name rule
     (`connector_bad_arguments` otherwise);
   - the `clientId` is in reach: it matches a prefix, and it is not built in,
     the connector's own client or an excluded name;
   - `DecidedBy` is set;
   - the binding recomputed now equals the one approved.
2. **Token**, as above.
3. **Resolve the internal id** by exact `clientId`, as in "Configuration". The
   id is fixed for the rest of the call.
4. **Preflight read by that id and support checks**, as in "The update
   mechanism". If the id is gone or now carries another `clientId` (a rename
   between steps 3 and 4), the call answers `connector_snapshot_changed`. It
   never resolves a second time.
5. **Already in the requested state:** success with `changed: false`, and
   nothing is written. A retry never fails because the first attempt
   succeeded.
6. **Minimal write**, then the post-write check.
7. **Ambiguous outcome:** read the client again and report the state found.
   - The read-back is the same comparison as step 4, `clientId` included: a
     field that moved answers `connector_needs_attention` whether or not the
     write landed, and only a client with nothing moved and `enabled` not at
     the target answers `connector_upstream_failed`.
   - An outcome is ambiguous when the request may have reached Keycloak and
     no definitive answer came back: a network error after the request was
     sent, a timeout, or any 5xx.
   - A 4xx is definitive and is not retried.
   - The write is idempotent, so no durable reconciliation is needed, unlike
     Gravitee.

The result is a fixed projection: `clientId`, `id` (the internal id that was
acted on), `name`, `enabled`, `changed`. `name` and `description` are remote
text, and the whole result is labelled `untrusted` (see "Operations").

## HTTP contract

The rules are those of the Cloudflare client:

- the transport comes from `guardedHTTPClient()`, so `netguard` applies to
  every dial;
- redirects are refused;
- every request has a timeout of at most 30 seconds;
- response bodies are read through a 1 MiB limit;
- errors carry the HTTP status and never the remote body;
- the token response is decoded for `access_token` only, and nothing in it is
  logged.

## Versions and contract tests

The installations in use run Keycloak 17 (production) and 26 (stage), confirmed
from the running deployments. Both are custom builds on top of upstream
releases; their own tags and digests are recorded with the deployment, not in
this repository. The upstream releases they build on are the baselines:

- `quay.io/keycloak/keycloak:17.0.1`;
- `quay.io/keycloak/keycloak:26.8.3`.

The images are pinned by full version and by digest, because minor releases
change what this note depends on: 26.8.3 checks the admin API audience and
26.2.5 does not, and 26.0 and 26.2 differ on FGAP. The digests live in the CI
workflow.

The tests run against both images in containers. A mock is not enough: we do
not own Keycloak. They prove:

- both base URL shapes, with and without `/auth` (the second one through
  `KC_HTTP_RELATIVE_PATH`);
- **for a confidential client with a service account**, after disable and
  then enable:
  - the representation differs only in `enabled`;
  - the service account user still exists, with the same id and role
    mappings;
  - the secret is unchanged;
  - protocol mappers and client scopes are unchanged;
- a public client and a bearer-only client toggle with nothing but
  `enabled` changing;
- a client with Authorization Services and one under secret rotation are each
  refused before any write;
- the rotation attributes are visible in the admin read. If they are not, the
  rotation guard cannot see what it guards, and the note returns to review;
- on 26.8.3, a connector client without the `kc-admin-api` scope is refused
  with 401, and with it the reads work;
- **the reach (amendment 1):**
  - the exact lookup finds `app-one` and not `App-One`, and `APP-ONE` finds
    nothing;
  - a prefix containing `_`, and one containing `%`, list only the clients
    that start with it literally, although Keycloak's search returns more;
  - `clientIdPrefix` lists only the clients under it, and one outside every
    configured prefix is refused as `out_of_reach`;
  - a realm with more clients under a prefix than one page holds is listed
    across pages, and the bounds report `truncated`;
  - the list result never carries a secret, on 26.8.3 where Keycloak sends
    one.

## Caveats for the catalogue card

- **Tokens already issued stay valid.** Disabling a client stops new tokens and
  refreshes. An access token already issued remains valid until it expires,
  wherever a service validates it offline against JWKS.
- **Some clients are not supported.** Clients with Authorization Services
  enabled, or under secret rotation, cannot be managed. Keycloak's update
  endpoint would damage them.
- **A change made during a write is undone.** Authorization Services, secret
  rotation or the service account changed between the connector's read and
  its write are reverted, and nothing detects it.
- **A rename during a write does not stop it.** A client renamed out of reach
  after the connector looked it up is still disabled or enabled. The
  connector reports it afterwards as needing attention when the new name is
  still in place; that report does not prevent the action, and a rename
  reverted before the read-back is not reported at all. To take a client out
  of reach, change the configuration first, then rename.
- **RBAC on Keycloak 17 is broad.** See the permission profiles.
- **Clients enter the reach by name.** A client created in Keycloak with a
  matching prefix is in reach at once, and every standing mandate on
  the instance covers it; so is a client renamed into a prefix. Exclude its
  name, or choose prefixes that only the intended clients use.

## Integration points

The Cloudflare connector is the template:

- **Catalogue:** `internal/connectors/keycloak.go`, plus the entry in
  `catalog.go`.
- **Runtime:**
  - `internal/connectortools/keycloak_config.go`, `keycloak_http.go`,
    `keycloak_layer.go` and `keycloak_approval.go`;
  - the `case` arms in `layer.go` (`Invoke`, `ApprovalBinding`, `Reserve`),
    `settings.go` and `catalog.go` (schemas).
- **Persistence:** a `keycloak` field in the stored settings JSON, with the
  store and load conversions next to the other connectors in `settings.go`.
  No migration: instances live in settings.
- **Admin and API:**
  - the safe detail in `internal/admin/connector_keycloak.go`: base URL,
    realm, client, the prefixes and excluded `clientId`s, those added and
    removed, and the active mandates per write tool, never the secret;
  - the instance contract in `internal/httpapi` and `api/openapi.yaml`,
    whose detail carries `keycloakMandates` for the console, and the
    mandate preview for a name and scope not saved yet;
  - then `make generate` for `server.gen.go` and `web/src/lib/api/schema.gen.ts`;
  - the connector writer refuses an edit that changes `BaseURL`, `Realm` or
    `ClientID` without carrying the token again.
- **Worker:** `WithKeycloak` in `cmd/agentd/worker_parts.go`. The remote
  surface gains the exact lookup and the paged search.
- **Web:**
  - `keycloak-instance-form.tsx` and `keycloak-instance-model.ts`;
  - the editor registry entry;
  - i18n in pt-BR and en-US;
  - the base URL field shows both shapes as examples;
  - the reach takes the prefixes and the excluded `clientId`s as two lists
    of names, and shows the mandate warning, including that mandates reach
    clients that enter a prefix later;
  - the instance card shows the prefixes in place of the managed count.

## Deliveries

1. **Catalogue, configuration, persistence, API and reads.**
   - The catalogue entry and `KeycloakConfig` with its validation.
   - Settings persistence.
   - Admin detail, OpenAPI and the generated types.
   - The rule that the secret is bound to the endpoint: an edit that changes
     `BaseURL`, `Realm` or `ClientID` without a token is refused.
   - The HTTP client, and `list_clients` and `get_client` with the
     managed-only guard.
   - The contract tests for both versions.
2. **`disable_client` and `enable_client`.**
   - The approval binding, the support checks, the minimal write, the
     post-write check and ambiguous-outcome reconciliation.
   - Each guard is tested with the value the bug would accept: a listed
     built-in client, the connector's own client, a renamed internal id, a
     client with Authorization Services, a client under rotation, and a
     missing `DecidedBy`.
3. **Console form, mandate warning and i18n.**
4. **Reach by prefix (amendment 1).** One pull request, in commits:
   - configuration, validation and persistence, the managed list removed;
   - the runtime: exact lookup, the paged list, the refusal reason and the v2
     binding, with the contract tests on both versions. Each guard is tested
     with the value the bug would accept: a prefix differing only in case, a
     excluded name that matches a prefix, a built-in matching a
     one-character prefix, `_` and `%` in a prefix, a v1 digest; and each
     name argument (`clientId` on every operation, `clientIdPrefix`) with a
     control character, surrounding space and one character past the limit,
     refused as `connector_bad_arguments` with no token requested;
   - `LabelUntrusted` on a list result whose clients carry no name or
     description;
   - a rename between the lookup and the preflight read answers
     `connector_snapshot_changed` and sends no update;
   - a rename after the preflight read lets the update through, and the
     read-back answers `connector_needs_attention` naming `clientId`;
   - the admin detail and audit, the API and the generated types;
   - the console form, the card and i18n;
   - the manuals and the changelog, which tells operators of a 0.163.0
     instance to enter its prefixes.

**Floor:** once a `keycloak` instance is stored, a binary that predates
delivery 1 rejects it as an unsupported connector. The release that ships
delivery 1 becomes the rollback floor from that point.

## Not in this note

- **Refusing an out-of-reach write before the approval card.** Today the
  binding is empty, the card is still proposed, and the call is refused only
  after a person approves. Refusing earlier is a gate change.
- **The whole realm as reach, without prefixes.**
- **Users:** disabling users, ending their sessions, clearing brute-force
  lockouts.
- **Token revocation:** `push-revocation` and `not-before`.
- **More than one realm per instance**, and administration from `master`.
- **Clients with Authorization Services or secret rotation.**
- **Binding standing mandates to a contract digest.**

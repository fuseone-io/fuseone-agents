# NT-021 — Governed Keycloak clients: disable and enable

Status: proposed · 2026-12-18 · extends [NT-009](NT-009-governed-connectors.md)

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

## Actors and surfaces

- **The operator** creates a `keycloak` instance in the console (Integrations →
  Connectors). That instance holds the address, the realm, the connector's own
  client and its sealed secret, and the list of managed clients.
- **The agent** calls `keycloak.<instance>.<operation>` during a run. It names a
  `clientId` from the managed list. It never names a realm, a URL or an
  internal id.
- **A person** stands behind every write. That person approves the card, or
  signed the standing mandate that released the call.

## Operations

| Operation | Effect | Approval | Arguments |
|---|---|---|---|
| `keycloak.list_clients` | read | none | none |
| `keycloak.get_client` | read | none | `clientId` |
| `keycloak.disable_client` | write | policy | `clientId`, `reason` |
| `keycloak.enable_client` | write | policy | `clientId`, `reason` |

The writes are `write`, not `destructive`. The catalogue reserves destructive
for what cannot be undone, and every disable is undone by an enable. That holds
only for the clients this connector agrees to touch (see "The update
mechanism").

**Every operation refuses a `clientId` that is not managed before any network
call.** This includes `get_client`: the connector is not a way to browse the
realm.

`list_clients` returns one entry per managed client, in configuration order,
with a `state`:

- `present`: the internal id exists and still carries the expected `clientId`;
- `missing`: the internal id no longer exists;
- `renamed`: the internal id exists under a different `clientId`;
- `unsupported`: the client uses a feature the update mechanism refuses.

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

### Decisions: the approval names the exact client

Both writes return an `ApprovalBinding`, the mechanism SQL and Gravitee
already use. It is a versioned digest of:

- `BaseURL`, `Realm` and the connector's `ClientID`;
- the managed entry, meaning its internal id and its expected `clientId`;
- the operation.

`Reserve` recomputes the digest before execution, and the write recomputes it
once more before its first network call: the worker reloads its instances
between the two, and a call must run under the contract that was approved. A
card approved for one client cannot execute against a different one, and the
same holds for a changed realm, URL or entry.

The card shows the `clientId`, which is in the call's arguments. The internal
id is pinned by the binding, which is an opaque digest. Today's pending
approval carries no projection of the contract, so showing the internal id on
the card would need its own approval evidence, API and UI, as Gravitee has for
its subscription snapshot. That is not part of this note.

### Decisions: the managed list widens a mandate

A standing mandate is bound to the tool, the agent, the scope, a daily cap
and an expiry (`internal/standing/store.go`). It is not bound to a contract
digest. A mandate on `disable_client` therefore covers whatever the managed
list holds at the moment of the call, including entries added after it was
signed.

We accept that, and we accept it explicitly:

- the managed list is an operator act, recorded as an admin event. The event
  carries the endpoint (`baseUrl`, `realm`, `clientId`), the internal ids the
  list holds after the write, the ids added and removed against the stored
  row, and how many active mandates each write tool has in a scope the
  instance reaches. A mandate is bound to the tool, so each of them reaches
  the added ids. The counts are taken in the write's own transaction, after
  the row lock;
- the mandate keeps its cap and its expiry;
- the console shows, next to the list, how many active mandates cover each
  write. Adding an entry warns that those mandates now reach it. The count
  comes from the instance's detail, which only a connector configurer reads,
  and it is the audit's own query under the runtime's reach: the console
  neither needs the permission to list standing approvals nor restates the
  reach rule. It is read when the form opens, so it is information, not a
  fence; the admin event records the count taken under the row lock;
- removing an instance revokes none of its mandates: they are bound to tool
  ids, which carry the instance's name, and `standing_approvals` has no key to
  the instance. A new instance saved under a removed one's name and scope is
  released by them. Before that save, the form asks
  `GET /admin/integrations/connectors/keycloak-mandates` for the name and scope
  being typed: the same aggregates, to a connector configurer at that scope,
  and it says so when the count cannot be read rather than showing none.

Revoking mandates when the list changes would need a contract binding on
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
   `serviceAccountsEnabled`, `authorizationServicesEnabled` and the attribute
   keys. If anything other than `enabled` moved, the answer is
   `connector_needs_attention` and the run says what moved.

What this does not cover is a race. Keycloak offers no compare-and-set on this
endpoint, and nothing in the connector bounds the time between the preflight
read and the write. A change an administrator makes to the client in between
is undone by the write, in three ways:

- **Authorization Services enabled** in between: the write omits the field, so
  Keycloak deletes the new resource server with its policies and permissions.
- **Secret rotation started** in between, on Keycloak 26: the write removes the
  rotation attributes, and with them the previous secret an application may
  still be using.
- **Service account switched on or off** in between: the write echoes the
  value it read, so the switch is reverted.

The post-write check cannot see any of them. In each case the write leaves the
field as the preflight read it, so nothing the check compares has moved. We
accept the window and document it. The operator manual tells operators not to
change Authorization Services, secret rotation or the service account of a
client while it is on the managed list.

**Taking a client off the list is not an immediate fence.** Each worker reloads
connector instances every 30 seconds (`connectorRefresh` in
`cmd/agentd/connectors.go`); a reload that fails logs a warning and keeps the
previous configuration; and a call that has already started finishes with the
instance it started with. Nothing bounds how long that call takes: a write
makes up to four requests (token, read, update, read again), the 30-second
limit applies to each request and not to the write, and a paused process has
no limit. So the manual's procedure rests on evidence, not on a delay:

1. stop new writes: revoke the standing mandates on both write tools and
   approve no Keycloak card until the end;
2. take the client off the list;
3. confirm that nothing can still write with the old list: every worker logged
   `governed connector instances loaded` after the save with no
   `governed connector refresh failed` since, and every write that started
   before has a `tool_returned` after its `tool_called` in the ledger.
   Restarting every worker after the save establishes both: a worker loads
   the current list before it runs anything, and does not start without it;
4. change the client in Keycloak, then list it again.

Waiting a fixed time instead of step 3 is a mitigation, not a safe procedure,
and the manual says so. A call approved before step 2 and run after a worker
reloaded is refused: its binding names a client that is no longer managed.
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
    // ManagedClients are the clients this instance may read, disable or
    // enable. Empty means none.
    ManagedClients []KeycloakManagedClient
}

type KeycloakManagedClient struct {
    ID       string // Keycloak's internal id: stable across renames
    ClientID string // the name the agent uses and the card shows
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
- **`ManagedClients`:**
  - at most 100 entries;
  - every `ID` is a UUID;
  - no `ID` and no `ClientID` appears twice;
  - none is a client the code always refuses: `account`, `account-console`,
    `admin-cli`, `broker`, `realm-management` and `security-admin-console`.
    Those refusals are checked again at call time, so a stored list that
    predates the rule cannot get around it;
  - none is the instance's own `ClientID`, which keeps the connector from
    locking itself out.

The operator enters both halves of each entry: the `clientId`, and the
internal id. The internal id is shown in the Keycloak admin console, in the
client's URL. Nothing in this delivery looks the pair up remotely.

The runtime checks the pair on every `list_clients`, `get_client` and write:

- a pair that does not match is reported as `renamed` or `missing`;
- a write against such a pair is refused with `connector_snapshot_changed`;
- the runtime never falls back to a lookup by name.

A lookup from the API process was considered and rejected: NT-009 lets only
the worker reveal a connector credential, during execution. A future automatic
lookup runs in the worker, as an audited administrative operation.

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
   - the `clientId` names a managed entry;
   - the entry is not a refused client;
   - `DecidedBy` is set.
2. **Token**, as above.
3. **Preflight read and support checks**, as in "The update mechanism". If the
   internal id is gone or carries another `clientId`, the call answers
   `connector_snapshot_changed`. It never falls back to a lookup by name.
4. **Already in the requested state:** success with `changed: false`, and
   nothing is written. A retry never fails because the first attempt
   succeeded.
5. **Minimal write**, then the post-write check.
6. **Ambiguous outcome:** read the client again and report the state found.
   - An outcome is ambiguous when the request may have reached Keycloak and
     no definitive answer came back: a network error after the request was
     sent, a timeout, or any 5xx.
   - A 4xx is definitive and is not retried.
   - The write is idempotent, so no durable reconciliation is needed, unlike
     Gravitee.

The result is a fixed projection: `clientId`, `id`, `name`, `enabled`,
`changed`. `name` and `description` are remote text and are labelled
`untrusted`.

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
  with 401, and with it the reads work.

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
- **RBAC on Keycloak 17 is broad.** See the permission profiles.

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
    realm, client, the managed internal ids, the ids added and removed and
    the active mandates per write tool, never the secret;
  - the instance contract in `internal/httpapi` and `api/openapi.yaml`,
    whose detail carries `keycloakMandates` for the console, and the
    mandate preview for a name and scope not saved yet;
  - then `make generate` for `server.gen.go` and `web/src/lib/api/schema.gen.ts`;
  - the connector writer refuses an edit that changes `BaseURL`, `Realm` or
    `ClientID` without carrying the token again.
- **Worker:** `WithKeycloak` in `cmd/agentd/worker_parts.go`.
- **Web:**
  - `keycloak-instance-form.tsx` and `keycloak-instance-model.ts`;
  - the editor registry entry;
  - i18n in pt-BR and en-US;
  - the base URL field shows both shapes as examples;
  - the managed list takes `clientId` and internal id, and shows the mandate
    warning.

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

**Floor:** once a `keycloak` instance is stored, a binary that predates
delivery 1 rejects it as an unsupported connector. The release that ships
delivery 1 becomes the rollback floor from that point.

## Not in this note

- **Automatic lookup of a `clientId`.** When it comes, it runs in the worker,
  never in the API process.
- **Users:** disabling users, ending their sessions, clearing brute-force
  lockouts.
- **Token revocation:** `push-revocation` and `not-before`.
- **More than one realm per instance**, and administration from `master`.
- **Clients with Authorization Services or secret rotation.**
- **Binding standing mandates to a contract digest.**

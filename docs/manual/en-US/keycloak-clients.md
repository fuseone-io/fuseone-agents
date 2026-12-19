---
title: Keycloak clients
summary: Let an agent read, disable and re-enable, by name, the clients of one Keycloak realm whose clientId starts with a prefix you choose, with a person behind every write.
section: integrations
tags: keycloak, identity, sso, oidc, connector, security
order: 28
---

# Keycloak clients

This connector gives an agent a narrow hold on one Keycloak realm: only the
clients in its reach, named by clientId, and disabled or re-enabled when a
person decides. The use case is a fast response: take an application off
Keycloak during an incident without waiting for an administrator to open the
console.

## Which clients are in reach

You choose the reach by name:

- **clientId prefixes:** every client whose clientId starts with one of them
  is in reach, for example `teste-` or `partner-`. The comparison is
  character for character: Keycloak's clientId is case-sensitive, so `Teste-a`
  is not under `teste-`.
- **Excluded clientIds:** exact names kept out of reach even when they start
  with a prefix.
- **Always refused**, whatever you configure: Keycloak's built-in clients
  (`account`, `account-console`, `admin-cli`, `broker`, `realm-management` and
  `security-admin-console`) and the connector's own client.

The reach is judged on the name a client carries when a call starts. Creating
a client under a prefix puts it in reach at once; renaming one moves it in or
out. An exclusion holds for a name, not for a client: an excluded client
renamed to another name under a prefix is in reach under its new name.

You never copy Keycloak's internal ids. The connector looks the client up by
its exact clientId when it acts.

## What the agent can do

- **`list_clients`** lists the clients in reach, sorted by clientId, with
  each one's internal id, whether it is enabled, and its state:
  - `present`: the client can be disabled and re-enabled;
  - `unsupported`: the client uses Authorization Services or is under secret
    rotation.

  An answer holds at most 100 clients, and says `truncated` when there are
  more; the agent then narrows it with `clientIdPrefix`, which must itself
  start with one of your prefixes.
- **`get_client`** reads one client in reach by the clientId the agent names.
- **`disable_client`** disables one client in reach, so Keycloak issues it no
  new tokens.
- **`enable_client`** re-enables one client in reach.

Both writes take the clientId and a short `reason`, which the person deciding
sees on the card.

The agent never names a realm, an address or an internal id. A name out of
reach is refused before Keycloak is contacted, with
`connector_guard_refused` and the rule that refused it: `out_of_reach`,
`excluded` or `built_in`. A name with a control character, surrounding spaces
or past 255 bytes is refused as `connector_bad_arguments`, also
before any contact.

Everything a read returns comes from Keycloak, the clientIds included, and is
marked untrusted: anyone who can create or rename a client in the realm
chooses those names.

## Who releases a write

Every write needs a person's decision: an approval on the card, or a standing
mandate that person signed. An allow policy is not enough; without a decision
the call answers `connector_needs_decision`. A person asking in a channel is a
request, not a decision.

A **fast disable** is a standing mandate on `disable_client`: while it holds,
the call runs at once and the ledger names the person who signed it. We
recommend **no** mandate on `enable_client`. Disabling closes access, which is
the safe direction during an incident; re-enabling opens it again, and that is
what an attacker would ask for.

A mandate is granted per tool, not per client: it covers every client in
reach, **including clients that enter a prefix later, by creation or rename,
by anyone who can create or edit a client in the realm**. Choose prefixes that
only the clients you mean to cover use, and exclude any name under them that
must never be touched. Each change to the prefixes and exclusions is recorded
with what was added and removed and the number of active mandates on each
write.

## How a write behaves

- **Already in that state:** success with `changed: false`, and nothing is
  sent. A retry never fails because the first attempt worked.
- **No client under the name:** `connector_upstream_not_found`.
- **Renamed or deleted** between the connector's lookup and its first read:
  `connector_snapshot_changed`, and nothing is written. The connector never
  looks the name up a second time.
- **Unsupported client** (Authorization Services, or secret rotation in
  progress): `connector_guard_refused` with `unsupported`, before anything is
  written. Keycloak's update would delete the authorization settings or drop
  the previous secret.
- **Something else moved** after the write (the clientId, the service
  account, Authorization Services or the client's attributes):
  `connector_needs_attention`, naming what moved. Look at the client in
  Keycloak.
- **No clear answer** from Keycloak (a timeout, a network error or a 5xx): the
  connector reads the client again and reports what it finds, with the same
  comparison. A 4xx is Keycloak's final refusal and is not retried.

The writes send only `enabled` and the service-account flag as just read.
Keycloak has no compare-and-set on this endpoint, and nothing bounds the time
between the connector's read and its write. A change made to the client in
between is undone by the write, or does not stop it:

- Authorization Services turned on are deleted again, with their policies and
  permissions;
- a secret rotation started on Keycloak 26 loses its rotation data, and with
  it the previous secret applications may still be using;
- the service account switched on or off is set back to what was read;
- **a rename out of reach does not stop the write:** the connector acts on the
  client it looked up, which by then carries a name out of reach. The check
  after the write reports it as `connector_needs_attention` when the new name
  is still there; that report comes after the action, it does not prevent it.
  A rename reverted before the check is not seen at all.

The check after the write cannot see the first three, because the write
leaves each field as it was read. These are accepted risks. **While a client
is in reach, do not change its Authorization Services, its secret rotation or
its service account, and do not rename it except through the procedure
below.**

Taking a client out of reach does not protect it at once, and **a rename alone
is no protection at all**: it is not a configuration save, so nothing below
tells you when it took effect, and a write already past its lookup still acts
on the renamed client. Each worker reloads the connector configuration every
30 seconds; a worker whose reload fails keeps the old configuration until a
reload succeeds; and a write already running finishes with the configuration
it started with. To make one of those changes safely:

1. Stop new writes: revoke the standing mandates on `disable_client` and
   `enable_client` for this connector, and approve no Keycloak card until you
   are done.
2. Take the client out of reach in the configuration: exclude its current
   name, or remove its prefix, and save.
3. Make sure nothing can still write with the old configuration. That takes
   two things:
   - **every worker has the new configuration:** each worker logs
     `governed connector instances loaded` after a reload, and must not have
     logged `governed connector refresh failed` since you saved;
   - **every write that started before has ended:** in the trail of each run
     that called `disable_client` or `enable_client` on this connector, the
     **Tool called** step is followed by **Tool answered**. A **Tool called**
     with no answer is a write still running, or one whose worker stopped in
     the middle.

   Restarting every worker after you saved gives you both: a worker reads the
   current configuration before it runs anything and does not start if it
   cannot, and a worker that has stopped sends nothing more. Wait until the
   old workers are gone.
4. Make the change in Keycloak, a rename included, then bring the client back
   into reach and grant the mandates again if you still want them.

Waiting a fixed time instead of step 3 is only a mitigation, not a safe
procedure. Nothing bounds how long a write takes: it makes up to five
requests, the 30-second limit applies to each request, not to the write as a
whole, and a paused process has no limit at all. The platform does not tell
you when the old configuration is out of use; the log lines and the trail are
the evidence. Neither covers a request Keycloak has already received and is
still processing.

Disabling a client stops new tokens and refreshes. An access token already
issued stays valid until it expires, wherever a service validates it offline.

## Preparing Keycloak

The connector logs in as a client, never as a user. In the realm you want to
manage, create a confidential client for it:

1. Turn **Client authentication** on and **Service accounts** on. Every other
   flow can stay off.
2. Copy the client secret from the **Credentials** tab.
3. Assign the service account the `realm-management` roles `view-clients` and,
   for the writes, `manage-clients`. These roles reach every client in the
   realm, and `manage-clients` can also rotate secrets and edit redirect URIs;
   the connector's own refusals are what keep it to your reach and to the
   enabled flag. Without `manage-clients` the reads work and every write is
   refused by Keycloak (`connector_upstream_refused_auth`).
4. On Keycloak 26.8.3, also give the client the admin API audience: in its
   **Client scopes** tab, choose **Add client scope**, select `kc-admin-api`
   and add it as **Default**. Without it Keycloak refuses every read with 401,
   which the connector reports as `connector_upstream_refused_auth`.
   Keycloak 17 has no such scope and needs no such step.

Keycloak 26.2 can narrow an administrator to specific clients with
fine-grained admin permissions (v2). That profile is not yet supported by this
connector: it has not been proven against a real server, so use the roles
above on every version.

The `master` realm is refused. Manage the clients of the realm they live in.

## Configuring an instance

On the console: Integrations → Connectors → New Keycloak realm. The form takes
the fields below, and the reach as two lists of names, one a line. It refuses
on screen what the server refuses: the `master` realm, more than 10 prefixes
or 100 exclusions, a name with a control character or past 255 bytes, a name
listed twice.

Beside the reach, the form shows how many active standing approvals release
each write, counted when the form opened, and says that they reach clients
that enter a prefix later. If any is active and you add a prefix or remove an
exclusion, the form names what those approvals will also reach once you save.
Revoke them first if they should not (see
[Standing approvals](standing-approvals.md)).

Removing an instance does not revoke its standing approvals: they are bound
to the tool, which is named after the instance. A new instance saved under the
same name and scope is released by them again. For a new instance the form
counts them for the name and scope you type, before you save, and says so
when it cannot count.

The same configuration through the administration API (see
[Automating configuration](automating-configuration.md)):

```http
PUT /api/v1/admin/integrations/connectors/instances/sso?scopeKind=area&company=acme&area=security
{
  "connector": "keycloak",
  "scopeKind": "area", "company": "acme", "area": "security",
  "token": "<the connector client's secret>",
  "keycloak": {
    "baseUrl": "https://sso.example",
    "realm": "customers",
    "clientId": "fuseone-agent",
    "clientPrefixes": ["teste-"],
    "excludedClientIds": ["teste-core"]
  }
}
```

The fields:

- **Base URL** (`baseUrl`): the server root as the platform reaches it, including any
  context path.
  - `https://sso.example` for Keycloak 17 and later on Quarkus;
  - `https://sso.example/auth` for the legacy distribution or a proxy that
    serves under `/auth`.

  Plain http is accepted for an in-cluster address.
- **Realm**, and the **client id** of the connector's client.
- **Token:** the client secret. It is sealed on save, and reads answer only
  `hasToken`.
- **Client prefixes** (`clientPrefixes`): at most 10. With none, the
  instance reaches no client.
- **Excluded clientIds** (`excludedClientIds`): at most 100 exact names.

Changing the base URL, the realm or the connector's client id requires the
secret again. A stored secret never follows a changed endpoint.

## Upgrading from 0.163.0

0.163.0 kept a list of managed clients, each with its internal id. That list
is no longer read: an instance saved by 0.163.0 reaches no client until you
enter its prefixes, so it fails closed rather than open. An approval card
still pending from 0.163.0 is refused as `connector_contract_changed`; the
agent asks again.

If you roll back to 0.163.0, its workers ignore the prefixes and reach no
client either. Saving the instance from the 0.163.0 console drops the prefixes
and exclusions; enter them again after upgrading.

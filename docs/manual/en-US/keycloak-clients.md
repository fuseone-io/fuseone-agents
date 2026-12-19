---
title: Keycloak clients
summary: Let an agent read, disable and re-enable the clients of one Keycloak realm that you list, by name, with a person behind every write.
section: integrations
tags: keycloak, identity, sso, oidc, connector, security
order: 28
---

# Keycloak clients

This connector gives an agent a narrow hold on one Keycloak realm: only the
clients you list, read by name, and disabled or re-enabled when a person
decides. The use case is a fast response: take an application off Keycloak
during an incident without waiting for an administrator to open the console.

## What the agent can do

- **`list_clients`** reads every managed client and reports its state:
  - `present`: the client exists and is supported;
  - `missing`: its internal id no longer exists;
  - `renamed`: the internal id now carries another clientId;
  - `unsupported`: the client uses Authorization Services or is under secret
    rotation.
- **`get_client`** reads one managed client by the clientId the agent names.
- **`disable_client`** disables one managed client, so Keycloak issues it no
  new tokens.
- **`enable_client`** re-enables one managed client.

Both writes take the clientId and a short `reason`, which the person deciding
sees on the card.

The agent never names a realm, an address or an internal id. Asking for a
client that is not on your list is refused before Keycloak is contacted.
Keycloak's built-in clients and the connector's own client are refused even if
you list them. The built-in clients are `account`, `account-console`,
`admin-cli`, `broker`, `realm-management` and `security-admin-console`.

Client names and descriptions come back marked untrusted, like any text an
external system returns.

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

A mandate is granted per tool, not per client: it covers every client on the
list, including clients you add later. Each change to the list is recorded
with the clients added and removed and the number of active mandates on each
write.

## How a write behaves

- **Already in that state:** success with `changed: false`, and nothing is
  sent. A retry never fails because the first attempt worked.
- **Client gone or renamed** since you listed it: `connector_snapshot_changed`.
  The connector never looks a client up by name.
- **Unsupported client** (Authorization Services, or secret rotation in
  progress): `connector_guard_refused`, before anything is written. Keycloak's
  update would delete the authorization settings or drop the previous secret.
- **Something else moved** after the write (the service account, Authorization
  Services or the client's attributes): `connector_needs_attention`, naming
  what moved. Look at the client in Keycloak.
- **No clear answer** from Keycloak (a timeout, a network error or a 5xx): the
  connector reads the client again and reports what it finds. A 4xx is
  Keycloak's final refusal and is not retried.

The writes send only `enabled` and the service-account flag as just read.
Keycloak has no compare-and-set on this endpoint, and nothing bounds the time
between the connector's read and its write. A change made to the client in
between is undone by the write:

- Authorization Services turned on are deleted again, with their policies and
  permissions;
- a secret rotation started on Keycloak 26 loses its rotation data, and with
  it the previous secret applications may still be using;
- the service account switched on or off is set back to what was read.

The check after the write cannot see any of these, because the write leaves
each field as it was read. This is an accepted risk. **While a client is on
the managed list, do not change its Authorization Services, its secret
rotation or its service account.**

Taking a client off the list does not protect it at once. Each worker reloads
the connector configuration every 30 seconds; a worker whose reload fails
keeps the old list until a reload succeeds; and a write already running
finishes with the list it started with. To make one of those changes safely:

1. Stop new writes: revoke the standing mandates on `disable_client` and
   `enable_client` for this connector, and approve no Keycloak card until you
   are done.
2. Take the client off the managed list and save.
3. Make sure nothing can still write with the old list. That takes two
   things:
   - **every worker has the new list:** each worker logs
     `governed connector instances loaded` after a reload, and must not have
     logged `governed connector refresh failed` since you saved;
   - **every write that started before has ended:** in the trail of each run
     that called `disable_client` or `enable_client` on this connector, the
     **Tool called** step is followed by **Tool answered**. A **Tool called**
     with no answer is a write still running, or one whose worker stopped in
     the middle.

   Restarting every worker after you saved gives you both: a worker reads the
   current list before it runs anything and does not start if it cannot, and
   a worker that has stopped sends nothing more. Wait until the old workers
   are gone.
4. Make the change in Keycloak, then put the client back on the list and grant
   the mandates again if you still want them.

Waiting a fixed time instead of step 3 is only a mitigation, not a safe
procedure. Nothing bounds how long a write takes: the 30-second limit applies
to each request, not to the write as a whole, and a paused process has no
limit at all. The platform does not tell you when the old list is out of use;
the log lines and the trail are the evidence. Neither covers a request
Keycloak has already received and is still processing.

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
   the connector's own refusals are what keep it to your list and to the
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
the fields below, and each managed client as its clientId plus its internal id.
It refuses on screen what the server refuses: the `master` realm, a built-in
client, the connector's own client, a client listed twice, an internal id that
is not a UUID.

Beside the managed list, the form shows how many active standing approvals
release each write, counted when the form opened. If any is active and you add
a client, the form names the clients those approvals will also reach once you
save. Revoke them first if they should not (see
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
    "managedClients": [
      { "id": "6f1c2a8e-3b4d-4e5f-8a9b-0c1d2e3f4a5b", "clientId": "portal" }
    ]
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
- **Managed clients:** for each one, the clientId and Keycloak's internal id.
  The internal id appears in the client's URL in the Keycloak admin console.
  It is what the connector actually targets, so a rename in Keycloak never
  silently changes which client the agent reaches.

Changing the base URL, the realm or the connector's client id requires the
secret again. A stored secret never follows a changed endpoint.

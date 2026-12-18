---
title: Keycloak clients
summary: Let an agent read the clients of one Keycloak realm that you list, by name, without exposing the realm or any secret.
section: integrations
tags: keycloak, identity, sso, oidc, connector, security
order: 28
---

# Keycloak clients

This connector gives an agent a narrow view of one Keycloak realm: only the
clients you list, read by name.

## What the agent can do

- **`list_clients`** reads every managed client and reports its state:
  - `present`: the client exists and is supported;
  - `missing`: its internal id no longer exists;
  - `renamed`: the internal id now carries another clientId;
  - `unsupported`: the client uses Authorization Services or is under secret
    rotation.
- **`get_client`** reads one managed client by the clientId the agent names.

The agent never names a realm, an address or an internal id. Asking for a
client that is not on your list is refused before Keycloak is contacted.
Keycloak's built-in clients and the connector's own client are refused even if
you list them. The built-in clients are `account`, `account-console`,
`admin-cli`, `broker`, `realm-management` and `security-admin-console`.

Client names and descriptions come back marked untrusted, like any text an
external system returns.

## Preparing Keycloak

The connector logs in as a client, never as a user. In the realm you want to
manage, create a confidential client for it:

1. Turn **Client authentication** on and **Service accounts** on. Every other
   flow can stay off.
2. Copy the client secret from the **Credentials** tab.
3. Assign the service account the `realm-management` role `view-clients`.
   This role reaches every client in the realm; the connector's own refusals
   are what keep it to your list.
4. On Keycloak 26.8.3, also give the client the admin API audience: in its
   **Client scopes** tab, choose **Add client scope**, select `kc-admin-api`
   and add it as **Default**. Without it Keycloak refuses every read with 401,
   which the connector reports as `connector_upstream_refused_auth`.
   Keycloak 17 has no such scope and needs no such step.

Keycloak 26.2 can narrow an administrator to specific clients with
fine-grained admin permissions (v2). That profile is not yet supported by this
connector: it has not been proven against a real server, so use the role
above on every version.

The `master` realm is refused. Manage the clients of the realm they live in.

## Configuring an instance

The console form is not available yet. Configure the instance through the
administration API (see [Automating configuration](automating-configuration.md)):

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

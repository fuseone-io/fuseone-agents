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
3. Give the service account its permissions, according to your version:
   - **Keycloak 17 to 26.1:** assign the `realm-management` role
     `view-clients`. This role reaches every client in the realm, so here the
     connector's own refusals are what keep it to your list.
   - **Keycloak 26.2 and later:** you can narrow it instead. Enable admin
     permissions on the realm and grant the service account `view` on the
     managed clients only, without `view-clients`. Holding the broad role
     would void the narrower grant.

The `master` realm is refused. Manage the clients of the realm they live in.

## Configuring an instance

Go to **Integrations → Connectors → New Keycloak clients** and fill in:

- **Base URL:** the server root as the platform reaches it, including any
  context path.
  - `https://sso.example` for Keycloak 17 and later on Quarkus;
  - `https://sso.example/auth` for the legacy distribution or a proxy that
    serves under `/auth`.

  Plain http is accepted for an in-cluster address.
- **Realm**, and the **client id** of the connector's client.
- **Client secret:** sealed on save, and shown afterwards only as stored or
  missing.
- **Managed clients:** for each one, the clientId and Keycloak's internal id.
  The internal id appears in the client's URL in the Keycloak admin console.
  It is what the connector actually targets, so a rename in Keycloak never
  silently changes which client the agent reaches.

Changing the base URL, the realm or the connector's client id requires the
secret again. A stored secret never follows a changed endpoint.

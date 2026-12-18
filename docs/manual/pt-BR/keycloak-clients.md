---
title: Clients do Keycloak
summary: Deixe um agente ler, pelo nome, os clients de um realm do Keycloak que você listar, sem expor o realm nem nenhum secret.
section: integrations
tags: keycloak, identidade, sso, oidc, conector, segurança
order: 28
---

# Clients do Keycloak

Este conector dá a um agente uma visão restrita de um realm do Keycloak: só os
clients que você listar, lidos pelo nome.

## O que o agente pode fazer

- **`list_clients`** lê todos os clients gerenciados e informa o estado de
  cada um:
  - `present`: o client existe e é suportado;
  - `missing`: o id interno não existe mais;
  - `renamed`: o id interno agora tem outro clientId;
  - `unsupported`: o client usa Authorization Services ou está em rotação de
    secret.
- **`get_client`** lê um client gerenciado pelo clientId que o agente
  informar.

O agente nunca informa realm, endereço nem id interno. Pedir um client que não
está na sua lista é recusado antes de qualquer contato com o Keycloak. Os
clients embutidos do Keycloak e o client do próprio conector são recusados
mesmo que você os liste. Os embutidos são `account`, `account-console`,
`admin-cli`, `broker`, `realm-management` e `security-admin-console`.

Nomes e descrições dos clients voltam marcados como não confiáveis, como
qualquer texto devolvido por um sistema externo.

## Preparando o Keycloak

O conector entra como client, nunca como usuário. No realm que você quer
gerenciar, crie um client confidencial para ele:

1. Ative **Client authentication** e **Service accounts**. Os demais fluxos
   podem ficar desligados.
2. Copie o secret do client na aba **Credentials**.
3. Atribua à service account o papel `view-clients` do client
   `realm-management`. Esse papel alcança todos os clients do realm; são as
   recusas do próprio conector que o mantêm dentro da sua lista.
4. No Keycloak 26.8.3, dê também ao client a audiência da API de
   administração: na aba **Client scopes** dele, escolha **Add client scope**,
   selecione `kc-admin-api` e adicione como **Default**. Sem isso o Keycloak
   recusa toda leitura com 401, que o conector informa como
   `connector_upstream_refused_auth`. O Keycloak 17 não tem esse escopo e
   dispensa esse passo.

O Keycloak 26.2 consegue restringir um administrador a clients específicos com
as permissões finas de administração (v2). Esse perfil ainda não é suportado
pelo conector, porque não foi comprovado contra um servidor real. Use o papel
acima em qualquer versão.

O realm `master` é recusado. Gerencie os clients no realm onde eles estão.

## Configurando uma instância

O formulário no console ainda não está disponível. Configure a instância pela
API de administração (veja [Automatizando a configuração](automating-configuration.md)):

```http
PUT /api/v1/admin/integrations/connectors/instances/sso?scopeKind=area&company=acme&area=security
{
  "connector": "keycloak",
  "scopeKind": "area", "company": "acme", "area": "security",
  "token": "<o secret do client do conector>",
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

Os campos:

- **URL base** (`baseUrl`): a raiz do servidor como a plataforma a alcança, com o caminho
  de contexto, se houver.
  - `https://sso.example` para o Keycloak 17 em diante, em Quarkus;
  - `https://sso.example/auth` para a distribuição antiga ou um proxy que
    serve sob `/auth`.

  http simples é aceito para endereço dentro do cluster.
- **Realm**, e o **client id** do client do conector.
- **Token:** o secret do client. É selado ao salvar, e as leituras respondem
  só `hasToken`.
- **Clients gerenciados:** para cada um, o clientId e o id interno do
  Keycloak. O id interno aparece na URL do client no console de administração
  do Keycloak. É ele que o conector realmente usa, então renomear o client no
  Keycloak nunca muda, sem aviso, qual client o agente alcança.

Mudar a URL base, o realm ou o client id do conector exige informar o secret
de novo. Um secret armazenado nunca acompanha um endpoint que mudou.

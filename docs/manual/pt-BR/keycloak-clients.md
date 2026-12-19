---
title: Clients do Keycloak
summary: Deixe um agente ler, desativar e reativar, pelo nome, os clients de um realm do Keycloak que você listar, com uma pessoa por trás de cada escrita.
section: integrations
tags: keycloak, identidade, sso, oidc, conector, segurança
order: 28
---

# Clients do Keycloak

Este conector dá a um agente um acesso restrito a um realm do Keycloak: só os
clients que você listar, lidos pelo nome e desativados ou reativados quando uma
pessoa decide. O caso de uso é a resposta rápida: tirar uma aplicação do
Keycloak durante um incidente sem esperar um administrador abrir o console.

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
- **`disable_client`** desativa um client gerenciado, e o Keycloak deixa de
  emitir tokens novos para ele.
- **`enable_client`** reativa um client gerenciado.

As duas escritas recebem o clientId e um `reason` curto, que a pessoa que
decide vê no card.

O agente nunca informa realm, endereço nem id interno. Pedir um client que não
está na sua lista é recusado antes de qualquer contato com o Keycloak. Os
clients embutidos do Keycloak e o client do próprio conector são recusados
mesmo que você os liste. Os embutidos são `account`, `account-console`,
`admin-cli`, `broker`, `realm-management` e `security-admin-console`.

Nomes e descrições dos clients voltam marcados como não confiáveis, como
qualquer texto devolvido por um sistema externo.

## Quem libera uma escrita

Toda escrita precisa da decisão de uma pessoa: a aprovação no card ou um
mandato permanente que essa pessoa assinou. Uma política de permissão não
basta; sem decisão, a chamada responde `connector_needs_decision`. Alguém
pedindo num canal é um pedido, não uma decisão.

A **desativação rápida** é um mandato permanente em `disable_client`: enquanto
ele vale, a chamada roda na hora e o ledger registra quem o assinou.
Recomendamos **não** dar mandato em `enable_client`. Desativar fecha o acesso,
que é a direção segura num incidente; reativar abre de novo, e é exatamente o
que um atacante pediria.

O mandato é concedido por ferramenta, não por client: ele cobre todos os
clients da lista, inclusive os que você adicionar depois. Cada mudança na
lista fica registrada com os clients adicionados e removidos e com quantos
mandatos ativos existem em cada escrita.

## Como uma escrita se comporta

- **Já está no estado pedido:** sucesso com `changed: false`, e nada é
  enviado. Repetir a chamada nunca falha porque a primeira funcionou.
- **Client sumiu ou foi renomeado** desde que você o listou:
  `connector_snapshot_changed`. O conector nunca procura um client pelo nome.
- **Client não suportado** (Authorization Services ou rotação de secret em
  andamento): `connector_guard_refused`, antes de qualquer escrita. A
  atualização do Keycloak apagaria a configuração de autorização ou
  descartaria o secret anterior.
- **Outra coisa mudou** depois da escrita (a service account, o Authorization
  Services ou os atributos do client): `connector_needs_attention`, com o nome
  do que mudou. Confira o client no Keycloak.
- **Sem resposta clara** do Keycloak (timeout, erro de rede ou 5xx): o conector
  lê o client de novo e informa o que encontrou. Um 4xx é a recusa final do
  Keycloak e não é repetido.

As escritas enviam só `enabled` e a flag da service account como acabou de ser
lida. O Keycloak não tem compare-and-set nesse endpoint, e nada limita o tempo
entre a leitura do conector e a escrita. Uma mudança feita no client nesse
intervalo é desfeita pela escrita:

- o Authorization Services ativado é apagado de novo, com suas políticas e
  permissões;
- uma rotação de secret iniciada no Keycloak 26 perde os dados da rotação e,
  com eles, o secret anterior que aplicações ainda podem estar usando;
- a service account ligada ou desligada volta ao valor que foi lido.

A verificação depois da escrita não enxerga nenhum desses casos, porque a
escrita deixa cada campo como foi lido. Esse é um risco aceito. **Enquanto um
client estiver na lista de gerenciados, não altere o Authorization Services, a
rotação de secret nem a service account dele.**

Tirar o client da lista não o protege na hora. Cada worker recarrega a
configuração dos conectores a cada 30 segundos; um worker cuja recarga falha
fica com a lista antiga até uma recarga dar certo; e uma escrita que já começou
termina com a lista com que começou. Para fazer uma dessas mudanças com
segurança:

1. Pare as escritas novas: revogue os mandatos permanentes em
   `disable_client` e `enable_client` deste conector e não aprove nenhum card
   do Keycloak até terminar.
2. Tire o client da lista de gerenciados e salve.
3. Garanta que nada ainda possa escrever com a lista antiga. Isso exige duas
   coisas:
   - **todos os workers estão com a lista nova:** cada worker registra
     `governed connector instances loaded` após uma recarga, e não pode ter
     registrado `governed connector refresh failed` desde que você salvou;
   - **toda escrita que começou antes terminou:** na trilha de cada execução
     que chamou `disable_client` ou `enable_client` neste conector, o passo
     **Ferramenta chamada** é seguido de **Ferramenta respondeu**. Uma
     **Ferramenta chamada** sem resposta é uma escrita ainda em andamento, ou
     uma cujo worker parou no meio.

   Reiniciar todos os workers depois de salvar garante as duas coisas: um
   worker lê a lista atual antes de executar qualquer coisa, e não sobe se não
   conseguir; e um worker parado não envia mais nada. Espere os workers
   antigos saírem.
4. Faça a mudança no Keycloak, depois coloque o client de volta na lista e
   conceda os mandatos de novo, se ainda quiser.

Esperar um tempo fixo no lugar do passo 3 é só uma mitigação, não um
procedimento seguro. Nada limita quanto tempo uma escrita leva: o limite de 30
segundos vale para cada requisição, não para a escrita inteira, e um processo
pausado não tem limite nenhum. A plataforma não avisa quando a lista antiga
saiu de uso; as linhas de log e a trilha são a evidência. Nenhuma das duas
cobre uma requisição que o Keycloak já recebeu e ainda está processando.

Desativar um client impede tokens e refreshes novos. Um access token já emitido
continua válido até expirar, onde quer que um serviço o valide offline.

## Preparando o Keycloak

O conector entra como client, nunca como usuário. No realm que você quer
gerenciar, crie um client confidencial para ele:

1. Ative **Client authentication** e **Service accounts**. Os demais fluxos
   podem ficar desligados.
2. Copie o secret do client na aba **Credentials**.
3. Atribua à service account os papéis `view-clients` e, para as escritas,
   `manage-clients` do client `realm-management`. Esses papéis alcançam todos
   os clients do realm, e `manage-clients` também pode rotacionar secrets e
   editar redirect URIs; são as recusas do próprio conector que o mantêm
   dentro da sua lista e da flag `enabled`. Sem `manage-clients` as leituras
   funcionam e toda escrita é recusada pelo Keycloak
   (`connector_upstream_refused_auth`).
4. No Keycloak 26.8.3, dê também ao client a audiência da API de
   administração: na aba **Client scopes** dele, escolha **Add client scope**,
   selecione `kc-admin-api` e adicione como **Default**. Sem isso o Keycloak
   recusa toda leitura com 401, que o conector informa como
   `connector_upstream_refused_auth`. O Keycloak 17 não tem esse escopo e
   dispensa esse passo.

O Keycloak 26.2 consegue restringir um administrador a clients específicos com
as permissões finas de administração (v2). Esse perfil ainda não é suportado
pelo conector, porque não foi comprovado contra um servidor real. Use os
papéis acima em qualquer versão.

O realm `master` é recusado. Gerencie os clients no realm onde eles estão.

## Configurando uma instância

No console: Integrações → Conectores → Novo realm Keycloak. O formulário recebe
os campos abaixo e cada client gerenciado como clientId mais id interno. Ele
recusa na tela o que o servidor recusa: o realm `master`, um client nativo, o
client do próprio conector, um client listado duas vezes, um id interno que
não é UUID.

Ao lado da lista de clients gerenciados, o formulário mostra quantas aprovações
permanentes ativas liberam cada escrita, contadas quando ele foi aberto. Se
houver alguma ativa e você adicionar um client, o formulário nomeia os clients
que essas aprovações passam a alcançar quando você salvar. Revogue-as antes, se
não deveriam (veja [Aprovações permanentes](standing-approvals.md)).

Remover uma instância não revoga as aprovações permanentes dela: elas estão
presas à ferramenta, que leva o nome da instância. Uma instância nova salva com
o mesmo nome e escopo volta a ser liberada por elas. Para uma instância nova, o
formulário as conta para o nome e o escopo que você digita, antes de salvar, e
avisa quando não consegue contar.

A mesma configuração pela API de administração (veja
[Automatizando a configuração](automating-configuration.md)):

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

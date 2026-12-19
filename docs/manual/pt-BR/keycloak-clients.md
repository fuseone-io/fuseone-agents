---
title: Clients do Keycloak
summary: Deixe um agente ler, desativar e reativar, pelo nome, os clients de um realm do Keycloak cujo clientId comece com um prefixo que você escolher, com uma pessoa por trás de cada escrita.
section: integrations
tags: keycloak, identidade, sso, oidc, conector, segurança
order: 28
---

# Clients do Keycloak

Este conector dá a um agente um acesso restrito a um realm do Keycloak: só os
clients no alcance dele, nomeados pelo clientId e desativados ou reativados
quando uma pessoa decide. O caso de uso é a resposta rápida: tirar uma
aplicação do Keycloak durante um incidente sem esperar um administrador abrir o
console.

## Quais clients estão no alcance

Você define o alcance por nome:

- **Prefixos de clientId:** todo client cujo clientId comece com um deles está
  no alcance, por exemplo `teste-` ou `parceiro-`. A comparação é letra a
  letra: o clientId do Keycloak diferencia maiúsculas, então `Teste-a` não
  está sob `teste-`.
- **clientIds excluídos:** nomes exatos que ficam fora do alcance mesmo
  começando com um prefixo.
- **Sempre recusados**, seja qual for a configuração: os clients embutidos do
  Keycloak (`account`, `account-console`, `admin-cli`, `broker`,
  `realm-management` e `security-admin-console`) e o client do próprio
  conector.

O alcance é avaliado pelo nome que o client tem quando uma chamada começa.
Criar um client sob um prefixo o coloca no alcance na hora; renomear um client
o tira ou o coloca. Uma exclusão vale para um nome, não para um client: um
client excluído que é renomeado para outro nome sob um prefixo fica no alcance
com o nome novo.

Você nunca copia ids internos do Keycloak. O conector procura o client pelo
clientId exato na hora de agir.

## O que o agente pode fazer

- **`list_clients`** lista os clients no alcance, em ordem de clientId, com o
  id interno de cada um, se está ativado e o estado:
  - `present`: o client pode ser desativado e reativado;
  - `unsupported`: o client usa Authorization Services ou está em rotação de
    secret.

  Uma resposta traz no máximo 100 clients e diz `truncated` quando há mais; o
  agente então afunila com `clientIdPrefix`, que precisa começar com um dos
  seus prefixos.
- **`get_client`** lê um client no alcance pelo clientId que o agente
  informar.
- **`disable_client`** desativa um client no alcance, e o Keycloak deixa de
  emitir tokens novos para ele.
- **`enable_client`** reativa um client no alcance.

As duas escritas recebem o clientId e um `reason` curto, que a pessoa que
decide vê no card.

O agente nunca informa realm, endereço nem id interno. Um nome fora do alcance
é recusado antes de qualquer contato com o Keycloak, com
`connector_guard_refused` e a regra que recusou: `out_of_reach`, `excluded` ou
`built_in`. Um nome com caractere de controle, espaço nas pontas ou mais de 255
bytes é recusado como `connector_bad_arguments`, também antes de qualquer
contato.

Tudo o que uma leitura devolve vem do Keycloak, inclusive os clientIds, e volta
marcado como não confiável: quem pode criar ou renomear um client no realm
escolhe esses nomes.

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
clients no alcance, **inclusive os que entrarem num prefixo depois, por
criação ou renomeação, feitas por qualquer pessoa que possa criar ou editar
clients no realm**. Escolha prefixos que só os clients que você quer cobrir
usem, e exclua qualquer nome sob eles que nunca possa ser tocado. Cada mudança
nos prefixos e nas exclusões fica registrada com o que entrou e saiu e com
quantos mandatos ativos existem em cada escrita.

## Como uma escrita se comporta

- **Já está no estado pedido:** sucesso com `changed: false`, e nada é
  enviado. Repetir a chamada nunca falha porque a primeira funcionou.
- **Nenhum client com esse nome:** `connector_upstream_not_found`.
- **Renomeado ou apagado** entre a busca do conector e a primeira leitura:
  `connector_snapshot_changed`, e nada é escrito. O conector nunca procura o
  nome uma segunda vez.
- **Client não suportado** (Authorization Services ou rotação de secret em
  andamento): `connector_guard_refused` com `unsupported`, antes de qualquer
  escrita. A atualização do Keycloak apagaria a configuração de autorização ou
  descartaria o secret anterior.
- **Outra coisa mudou** depois da escrita (o clientId, a service account, o
  Authorization Services ou os atributos do client):
  `connector_needs_attention`, com o nome do que mudou. Confira o client no
  Keycloak.
- **Sem resposta clara** do Keycloak (timeout, erro de rede ou 5xx): o conector
  lê o client de novo e informa o que encontrou, com a mesma comparação. Um 4xx
  é a recusa final do Keycloak e não é repetido.

As escritas enviam só `enabled` e a flag da service account como acabou de ser
lida. O Keycloak não tem compare-and-set nesse endpoint, e nada limita o tempo
entre a leitura do conector e a escrita. Uma mudança feita no client nesse
intervalo é desfeita pela escrita, ou não a impede:

- o Authorization Services ativado é apagado de novo, com suas políticas e
  permissões;
- uma rotação de secret iniciada no Keycloak 26 perde os dados da rotação e,
  com eles, o secret anterior que aplicações ainda podem estar usando;
- a service account ligada ou desligada volta ao valor que foi lido;
- **renomear o client para fora do alcance não impede a escrita:** o conector
  age sobre o client que encontrou, que nessa hora já tem um nome fora do
  alcance. A verificação depois da escrita informa `connector_needs_attention`
  se o nome novo ainda estiver lá; esse aviso vem depois da ação, não a
  impede. Uma renomeação desfeita antes da verificação não é vista.

A verificação depois da escrita não enxerga os três primeiros casos, porque a
escrita deixa cada campo como foi lido. São riscos aceitos. **Enquanto um
client estiver no alcance, não altere o Authorization Services, a rotação de
secret nem a service account dele, e não o renomeie fora do procedimento
abaixo.**

Tirar o client do alcance não o protege na hora, e **renomear sozinho não
protege nada**: renomear não é salvar a configuração, então nada abaixo mostra
quando passou a valer, e uma escrita que já passou da busca continua agindo
sobre o client renomeado. Cada worker recarrega a configuração dos conectores
a cada 30 segundos; um worker cuja recarga falha fica com a configuração
antiga até uma recarga dar certo; e uma escrita que já começou termina com a
configuração com que começou. Para fazer uma dessas mudanças com segurança:

1. Pare as escritas novas: revogue os mandatos permanentes em
   `disable_client` e `enable_client` deste conector e não aprove nenhum card
   do Keycloak até terminar.
2. Tire o client do alcance na configuração: exclua o nome atual dele, ou
   remova o prefixo, e salve.
3. Garanta que nada ainda possa escrever com a configuração antiga. Isso exige
   duas coisas:
   - **todos os workers estão com a configuração nova:** cada worker registra
     `governed connector instances loaded` após uma recarga, e não pode ter
     registrado `governed connector refresh failed` desde que você salvou;
   - **toda escrita que começou antes terminou:** na trilha de cada execução
     que chamou `disable_client` ou `enable_client` neste conector, o passo
     **Ferramenta chamada** é seguido de **Ferramenta respondeu**. Uma
     **Ferramenta chamada** sem resposta é uma escrita ainda em andamento, ou
     uma cujo worker parou no meio.

   Reiniciar todos os workers depois de salvar garante as duas coisas: um
   worker lê a configuração atual antes de executar qualquer coisa, e não sobe
   se não conseguir; e um worker parado não envia mais nada. Espere os workers
   antigos saírem.
4. Faça a mudança no Keycloak, inclusive uma renomeação, depois traga o
   client de volta ao alcance e conceda os mandatos de novo, se ainda quiser.

Esperar um tempo fixo no lugar do passo 3 é só uma mitigação, não um
procedimento seguro. Nada limita quanto tempo uma escrita leva: ela faz até
cinco requisições, o limite de 30 segundos vale para cada requisição, não para
a escrita inteira, e um processo pausado não tem limite nenhum. A plataforma
não avisa quando a configuração antiga saiu de uso; as linhas de log e a
trilha são a evidência. Nenhuma das duas cobre uma requisição que o Keycloak
já recebeu e ainda está processando.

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
   dentro do seu alcance e da flag `enabled`. Sem `manage-clients` as leituras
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
os campos abaixo e o alcance como duas listas de nomes, um por linha. Ele
recusa na tela o que o servidor recusa: o realm `master`, mais de 10 prefixos
ou 100 exclusões, um nome com caractere de controle ou com mais de 255 bytes,
um nome listado duas vezes.

Ao lado do alcance, o formulário mostra quantas aprovações permanentes ativas
liberam cada escrita, contadas quando ele foi aberto, e avisa que elas
alcançam os clients que entrarem num prefixo depois. Se houver alguma ativa e
você adicionar um prefixo ou remover uma exclusão, o formulário nomeia o que
essas aprovações passam a alcançar quando você salvar. Revogue-as antes, se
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
    "clientPrefixes": ["teste-"],
    "excludedClientIds": ["teste-core"]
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
- **Prefixos de clientId** (`clientPrefixes`): no máximo 10. Sem nenhum, a
  instância não alcança nenhum client.
- **clientIds excluídos** (`excludedClientIds`): no máximo 100 nomes exatos.

Mudar a URL base, o realm ou o client id do conector exige informar o secret
de novo. Um secret armazenado nunca acompanha um endpoint que mudou.

## Atualizando a partir da 0.163.0

A 0.163.0 guardava uma lista de clients gerenciados, cada um com o id interno.
Essa lista não é mais lida: uma instância salva pela 0.163.0 não alcança
nenhum client até você informar os prefixos dela, ou seja, falha fechada, não
aberta. Um card de aprovação ainda pendente da 0.163.0 é recusado como
`connector_contract_changed`; o agente pede de novo.

Se você voltar para a 0.163.0, os workers dela ignoram os prefixos e também
não alcançam nenhum client. Salvar a instância pelo console da 0.163.0 apaga
os prefixos e as exclusões; informe-os de novo depois de atualizar.

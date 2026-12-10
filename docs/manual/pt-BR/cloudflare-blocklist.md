---
title: Lista de bloqueio Cloudflare
summary: Deixe um agente bloquear um atacante na borda da Cloudflare, dentro de guardas que vivem em código e bloqueios que expiram por desenho.
section: integrations
tags: cloudflare, firewall, block list, security, connector
order: 19
---

# Lista de bloqueio Cloudflare

O conector dá ao agente um poder estreito: adicionar o endereço de um
atacante a uma lista de IPs da Cloudflare que uma regra de firewall já
bloqueia na borda. Ele escreve essa lista e nada mais — nunca regras, zonas
ou DNS — e as guardas que o limitam vivem no código da plataforma, não em
prompt nenhum.

## O desenho em volta

O conector é uma peça de um desenho em três partes; as outras duas vivem na
infraestrutura do próprio operador:

1. **Uma regra de firewall** na conta Cloudflare com a expressão
   `ip.src in $sua_lista → Block`. A regra é gerenciada onde o operador
   gerencia a Cloudflare (Terraform, dashboard); o conector nunca a toca.
2. **Este conector**, que adiciona entradas à lista que a regra lê.
3. **Um job de expiração** operado por você (um cron em qualquer lugar), que
   remove entradas cujo comentário diga que já são velhas o bastante.
   Bloqueios feitos aqui são temporários por desenho: um engano se desfaz
   sozinho, e um atacante real que voltar é simplesmente bloqueado de novo.

## O contrato do comentário

Toda entrada escrita pelo conector carrega o comentário

```
fuseone:auto:<timestamp RFC3339> <motivo>
```

O timestamp é o que o job de expiração confia; o motivo são as palavras do
agente, achatadas em uma linha e limitadas. Entrada sem o prefixo
`fuseone:auto:` foi adicionada por uma pessoa, e nem este conector nem o job
de expiração devem tocá-la.

## O que o block_ip recusa, em código

- Qualquer coisa que não seja um endereço IP literal: CIDR, hostname, lixo.
- Endereços privados, loopback, link-local, multicast e não-especificados —
  incondicionalmente; nenhuma configuração reabre isso.
- As **faixas protegidas** da instância: CIDRs que o operador lista para a
  saída da própria instalação e para faixas de anonimizador compartilhadas
  por muitos clientes reais.
- O endereço quando as entradas automáticas do dia já atingiram o **teto
  diário** da instância — contado da própria lista.

Endereço que já está na lista retorna sucesso sem uma segunda escrita, então
a lista nunca cresce duplicatas. Toda recusa é uma falha limpa de ferramenta,
com código registrado no run.

O `unblock_ip` é a direção contrária, sob a guarda mais estrita de todas:
remove **somente entradas que o próprio conector escreveu** — o comentário
`fuseone:auto:`. Entrada de pessoa, ou faixa mais larga de pessoa cobrindo o
endereço, é decisão de pessoa: a chamada é recusada e o endereço continua
bloqueado. Endereço fora da lista já está no estado desejado e retorna
sucesso dizendo isso. E remover proteção sempre carrega a identidade de uma
decisão humana: um unblock cuja chamada nenhum clique e nenhum mandato
liberou é recusado em código, diga o que disser uma policy de allow — cada
remoção é nomeada, contada e limitada pelo seu caminho de decisão.

## Configurando uma instância

Integrações → Conectores → Nova lista de bloqueio Cloudflare. Account ID e
List ID nomeiam a única lista; o API token é selado ao salvar e nunca
retorna — o card só diz se há um guardado. O token precisa de exatamente uma
permissão na Cloudflare: editar filter lists da conta. Não dê mais nada, e a
instrução "escreva só a lista" deixa de ser promessa.

## Governança

`cloudflare.<instância>.block_ip` é efeito de escrita. Por padrão nenhum card
de aprovação é levantado — o caso de uso é a madrugada em que nenhum humano
está acordado — mas uma policy pode exigir um, e uma policy com alcance
"agentes" entrega a ferramenta a exatamente um agente. O ledger do run
registra cada bloqueio e cada recusa de qualquer forma.

## Listas extras: allow e reference

Uma instância também pode nomear outras listas de IP da mesma conta, cada uma
com um papel:

- **allow** — o conector adiciona entradas liberadas por uma decisão, como os
  endereços de um parceiro, e pode remover as que ele mesmo adicionou;
- **reference** — o conector só lê, como uma lista de exceção.

A lista de bloqueio continua sendo o List ID da instância, e nada nela muda.
Uma instância sem listas extras oferece exatamente as três tools de bloqueio
acima.

No console, a ficha da instância (Integrações → Conectores) tem a seção
**Listas extras**: adicione uma linha por lista com o nome, o List ID e o
papel e, numa allow list, a faixa mais larga aceita em IPv4 e IPv6: /24
recusa uma /23 e aceita uma /24, uma /25 e qualquer faixa mais estreita (vazio
usa /16 e /32). Uma linha nova começa como lista de referência. **Tamanho
máximo das listas** define o `maxEntries`; vazio usa 10000. Salvar a ficha
envia as listas que ela mostra, então remover todas as linhas as remove.

Pela API, são os campos `cloudflare.lists` e `cloudflare.maxEntries` da
instância:

```json
"lists": [
  { "name": "partners", "listId": "<id>", "role": "allow", "minPrefixV4": 16, "minPrefixV6": 32 },
  { "name": "exceptions", "listId": "<id>", "role": "reference" }
],
"maxEntries": 50000
```

Um save pela API sem `lists` mantém as listas guardadas; um array vazio as
remove. Uma lista não pode repetir o
ID da lista de bloqueio, e o nome `block` é reservado. A única permissão do
token, edição das listas de filtro da conta, já alcança todas as listas da
conta; quais delas o conector toca é esta configuração que diz.

`maxEntries` é o máximo de entradas que uma lista da instância pode ter e
ainda ser lida inteira. Sem o campo vale 10000, o limite fora dos planos
Enterprise, e o máximo é 500000. Toda tool que lê uma lista inteira (as de
bloqueio, `check_ip`, `allow_ips`, `remove_allowed`) falha com
`connector_list_too_large` numa lista acima disso, em vez de lê-la pela
metade, assim como uma chamada de `allow_ips` que faria a lista passar do
limite. A exceção é o `list_entries`: ele lê uma página por chamada e pagina
uma lista de qualquer tamanho. Aumente o `maxEntries` numa conta Enterprise
cujas listas tenham mais entradas. Salvar sem ele mantém o valor guardado.

O `check_ip` sem `list` lê todas as listas da instância inteiras, uma depois
da outra: no tamanho padrão são até 20 requisições por lista. Com listas
grandes, diga em qual procurar.

Com listas extras, a instância também oferece:

| Tool | Efeito | O que faz |
|---|---|---|
| `list_entries` | leitura | Lê uma página (até 500) de uma lista extra com os comentários, e o `nextCursor` da próxima |
| `check_ip` | leitura | Diz em quais listas, incluindo a de bloqueio, um endereço está, ou uma faixa que o contém; `list` restringe a uma, `block` para a de bloqueio |
| `allow_ips` | escrita | Adiciona até 10000 endereços e faixas CIDR a uma allow list numa chamada |
| `remove_allowed` | escrita | Remove de uma allow list uma entrada com o comentário do conector |

O que o `allow_ips` recusa, em código:

- a chamada inteira quando uma entrada não é endereço nem CIDR, se sobrepõe a
  espaço de uso especial da IANA (privado, compartilhado, loopback,
  link-local, documentação, benchmarking, reservado, NAT64 e afins) ou
  multicast, ou é mais larga que o mínimo da lista (`/16` para IPv4 e `/32`
  para IPv6, salvo configuração). Nada é escrito: o que a pessoa aprovou é
  exatamente o que entra;
- uma chamada com mais de 10000 entradas, seja por clique ou por standing
  approval. O teto diário de uma standing approval conta chamadas, não
  entradas, então é isso que limita o quanto uma aprovação abre;
- qualquer chamada que nenhum clique e nenhuma standing approval liberou.
  Abrir acesso carrega a identidade de uma decisão, como remover um bloqueio.

Uma chamada vai numa requisição só, porque a Cloudflare mantém uma operação
em lote pendente por conta; um CSV com mais de 10000 linhas vai em várias
chamadas. Entradas que a lista já cobre são puladas e informadas. As entradas
são escritas com o comentário `fuseone:allow:<timestamp RFC3339> <motivo>` e
não expiram: o job de expiração só remove `fuseone:auto:`. O
`remove_allowed` só tira entradas com esse comentário.

Uma allow list que o conector escreve é do conector. A Cloudflare substitui
uma entrada idêntica na escrita, comentário incluído, então uma entrada que
uma pessoa adiciona à mão enquanto o conector escreve a mesma pode ficar com
o comentário do conector, e aí o `remove_allowed` consegue removê-la. Mantenha
as entradas que pessoas cuidam à mão numa lista própria, como lista de
referência.

`allow_ips` e `remove_allowed` seguem as políticas de aprovação, e uma
standing approval pode liberar `allow_ips` para um agente. Endereços lidos de
uma mensagem do Slack são não confiáveis, então a checagem de taint ainda
manda a chamada para uma pessoa ou para uma standing approval.

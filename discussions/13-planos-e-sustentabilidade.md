# Planos e sustentabilidade — Tokens Stivetec

Documento de decisão comercial. Baseado em **preços oficiais consultados em
06/12/2026** e em **três turnos medidos de ponta a ponta** em produção.

---

## 1. Custo real medido (a base de tudo)

Três tarefas reais executadas no motor `native:stivetec`, com a chave emitida
pelo backend, passando pelo gateway na VPS:

| Tarefa | Passos | Entrada | Cache | Saída | Custo (peak) |
|---|---|---|---|---|---|
| Navegar 2 sites + relatório | 12 | 165.170 | 130.304 | 3.022 | US$ 0,0149 |
| Navegar + síntese | 14 | 183.475 | 161.920 | 2.933 | US$ 0,0110 |
| Relatório em PDF (2 pág.) | 13 | 216.706 | 183.424 | 3.177 | US$ 0,0149 |

**Média: US$ 0,0136 por tarefa (peak) · US$ 0,0068 (off-peak)**

### O que determina o custo

**O cache, não o tamanho do contexto.** 79–88% da entrada vem do cache, cobrado
a US$ 0,006/1M em vez de US$ 0,30/1M — **50× mais barato**.

Consequência prática: **o custo escala com o número de chamadas**, não com o
volume de dados. Cada passo recria o prefixo, mas ele vem do cache. Subir
`MaxSteps` de 40 para 80 custa ~US$ 0,001 por passo adicional.

O contexto final dos três testes ficou em 1,6–2,3% de 1M. **Compactação nunca
acontece nessa faixa.**

---

## 2. Preços de referência (consultados hoje)

### DeepSeek — o mais barato para este uso

| Modelo | Cache hit | Cache miss | Output |
|---|---|---|---|
| `deepseek-flash` (peak) | US$ 0,006 | US$ 0,30 | US$ 1,20 |
| `deepseek-flash` (off-peak) | US$ 0,003 | US$ 0,15 | US$ 0,60 |

Off-peak = metade do preço. Peak: 01–04h e 06–10h UTC, seg–sex.
Todo o resto (incluindo fins de semana) é off-peak.

### OpenRouter — acesso multi-modelo

- **0% de markup** sobre o preço do provedor
- **5,5% de taxa** sobre compra de crédito (Standard), mínimo US$ 0,80
- **8%** no plano Business
- Grátis: 50 requisições/dia por modelo (sobe para 1.000 com US$ 10 em créditos)

### Command Code GOAT — assinatura, não API

- **US$ 10/mês** → até US$ 100 em créditos (multiplicador até 10×)
- 30+ modelos (GLM, DeepSeek, Kimi, Qwen, MiniMax)
- Limites rolantes de 5h e semanais
- **Não é revendível**: é assinatura pessoal, com termos próprios

---

## 3. Estrutura de custo da Stivetec

### Custos fixos mensais

| Item | Custo |
|---|---|
| VPS (já existente, compartilhada) | ~US$ 0 (rateio) |
| OmniRoute (self-hosted) | US$ 0 |
| Chromium/Playwright | US$ 0 |
| **Total fixo** | **~US$ 0** |

Esta é a vantagem estrutural do desenho: **não há custo fixo por usuário**. O
custo é 100% variável e proporcional ao uso.

### Custo variável por tarefa

| Perfil de uso | Tarefas/mês | Custo peak | Custo off-peak |
|---|---|---|---|
| Leve | 50 | US$ 0,68 | US$ 0,34 |
| Moderado | 200 | US$ 2,71 | US$ 1,36 |
| Intenso | 600 | US$ 8,14 | US$ 4,07 |
| Pesado | 1.500 | US$ 20,35 | US$ 10,18 |

Cálculo: US$ 0,0136 × tarefas (peak) · US$ 0,0068 × tarefas (off-peak).

---

## 4. Proposta de planos

### Princípio

O plano **não** vende tokens. Vende **tarefas resolvidas**, com teto de custo
interno. O usuário vê tokens; o limite é em dólar.

Isso é o que permite oferecer "ilimitado" no grátis: modelos gratuitos custam
zero, então uso gratuito não consome o teto.

### Tabela

| | **Grátis** | **Pro** | **Business** |
|---|---|---|---|
| Preço | R$ 0 | R$ 39/mês | R$ 129/mês |
| Teto interno de custo | US$ 0,50 | US$ 5,00 | US$ 20,00 |
| Modelos | só `stv/eco` (DeepSeek flash) | `stv/eco` + `stv/pro` | todos + roteamento por tarefa |
| Tarefas estimadas/mês | ~35 | ~370 | ~1.470 |
| Concorrência | 1 | 2 | 4 |
| Suporte | comunidade | e-mail | prioritário |
| **Margem no pior caso** | — | **~87%** | **~85%** |

### Por que esses números

**Grátis (US$ 0,50 de teto):** cobre ~35 tarefas. É generoso para experimentar,
insuficiente para uso profissional. Custo real máximo: US$ 0,50 — o teto
**garante** o limite.

**Pro (US$ 5,00):** ~370 tarefas. A R$ 39 (~US$ 7), o pior caso deixa
US$ 2 de margem (29%). No cenário realista (off-peak, cache quente), o custo
cai para ~US$ 2,50 → margem de 64%.

**Business (US$ 20,00):** ~1.470 tarefas. A R$ 129 (~US$ 23), pior caso deixa
US$ 3 (13%). Apertado — recomendo subir para R$ 149 ou baixar o teto para
US$ 15.

---

## 5. A conta que precisa fechar

### Cenário pessimista (tudo em peak, sem cache)

| Plano | Receita | Custo máx. | Margem |
|---|---|---|---|
| Pro | US$ 7,00 | US$ 5,00 | US$ 2,00 (29%) |
| Business | US$ 23,00 | US$ 20,00 | US$ 3,00 (13%) |

### Cenário realista (50% off-peak, cache de 80%)

| Plano | Receita | Custo médio | Margem |
|---|---|---|---|
| Pro | US$ 7,00 | US$ 2,50 | US$ 4,50 (64%) |
| Business | US$ 23,00 | US$ 10,00 | US$ 13,00 (57%) |

### Cenário pessimista de ocupação (100 usuários Pro “no teto”)

- Receita: US$ 700
- Custo: US$ 500
- **Margem: US$ 200 (29%)**

Sustentável, mas fina. O teto é o que impede o prejuízo — sem ele, um único
usuário abusivo consumiria mais que a receita.

---

## 6. Comparação competitiva

| Produto | Preço | O que entrega |
|---|---|---|
| **Stivetec Pro** | **R$ 39** | agente completo + navegador + PDF + ACP |
| Command Code GOAT | ~R$ 55 | créditos em 30+ modelos, só código |
| Claude Pro | ~R$ 110 | chat, sem agente local |
| Cursor Pro | ~R$ 110 | IDE, sem navegador |
| ChatGPT Plus | ~R$ 110 | chat, sem execução local |

**Posicionamento:** somos o mais barato que executa tarefas reais no computador
do usuário — navega, lê arquivos, roda comandos, gera PDF. Não competimos em
qualidade de modelo puro; competimos em **tarefa concluída**.

A diferença de preço vem do desenho: DeepSeek flash como worker é ~20× mais
barato que GPT-4-class, e o cache reduz mais 50×.

---

## 7. Onde o modelo quebra

Sendo direto sobre os riscos:

**1. DeepSeek pode subir preço.** Hoje US$ 0,30/1M de miss é excepcionalmente
baixo. Se dobrar, a margem do Pro cai de 64% para ~43%. Mitigação: os combos
já têm fallback para OpenRouter.

**2. Cache hit depende do padrão de uso.** Turnos com muita exploração (como o
primeiro teste, 79% de cache) custam 30% mais que turnos lineares (88%). A
média usada aqui é conservadora.

**3. Tarefas longas custam mais.** Os três testes foram de ~13 passos. Uma
tarefa de 40 passos custaria ~3× mais (US$ 0,04). O teto protege, mas o usuário
pode consumir o mês em 3 tarefas grandes.

**4. Um usuário pode consumir o teto inteiro.** Se alguém rodar 370 tarefas num
mês, o custo é US$ 5 e a margem zera. Isso é por design — o teto é o limite de
prejuízo.

---

## 8. Recomendação

**Comece com dois planos: Grátis e Pro.** Business só quando houver demanda real
B2B — o pior caso dele (13% de margem) não justifica o risco agora.

**Teto do Pro: US$ 5,00.** É o ponto onde R$ 39 ainda deixa margem confortável
no cenário realista e não gera prejuízo no pessimista.

**Ajuste o preço para R$ 39**, não R$ 29. A R$ 29 (~US$ 5,27) o pior caso deixa
apenas US$ 0,27 de margem — qualquer variação de câmbio ou de preço do provedor
zera ou inverte o resultado.

**Monitore o cache hit rate por usuário.** É o indicador que mais afeta a
margem. Usuário com cache abaixo de 70% custa quase o dobro — vale investigar
se está trocando de modelo ou de workspace a cada tarefa.

**O Grátis é o funil, não o produto.** US$ 0,50 de teto custa no máximo US$ 0,50
por usuário/mês. Com 100 usuários grátis, o custo máximo é US$ 50 — aceitável
como CAC.

---

## 9. Testes adicionais (medidos em 06/12/2026)

Quatro tarefas reais executadas em produção, com a chave emitida pelo backend:

| Tarefa | Passos | Chamadas | Entrada | Cache | Saída | Custo peak | Custo off |
|---|---|---|---|---|---|---|---|
| **Código** (ler, testar, corrigir) | 19 | 13 | 157.675 | 91% | 11.414 | **US$ 0,0186** | US$ 0,0093 |
| **Longa** (8 sites) | 21 | 23 | 494.943 | 84% | 7.186 | **US$ 0,0345** | US$ 0,0173 |
| Navegação (sem síntese) | 9 | 10 | 156.921 | 85% | 2.031 | US$ 0,0103 | US$ 0,0052 |
| Navegação (com síntese) | 10 | 12 | 185.150 | 73% | 2.709 | US$ 0,0191 | US$ 0,0095 |

**Máximo observado: US$ 0,0345 (peak) — a tarefa de 8 sites.**

### O que esses números revelam

**1. Tarefa de código é mais barata do que o esperado.** Apesar de 19 passos, o
custo ficou em US$ 0,0186 — próximo da navegação simples. Motivo: 91% de cache
(o mesmo projeto relido) e saída concentrada em poucos arquivos.

O custo real está na **saída**, não na entrada: 11.414 tokens de saída contra
2.031 da navegação. Se o modelo escrever muito código, a saída domina.

**2. Tarefa longa cresce de forma sublinear.** 8 sites → US$ 0,0345, contra 2
sites → US$ 0,0149. Quatro vezes mais sites por **2,3×** o custo. O cache
absorve o crescimento do prefixo.

Extrapolando: 20 sites ficaria em ~US$ 0,06. O teto de US$ 5 cobre ~145
tarefas de 8 sites.

**3. A síntese custa pouco.** A chamada isolada é 8.397 in / 745 out =
**US$ 0,00144**, ou ~7,6% de um turno típico.

O teste controlado (mesma tarefa on/off) mostrou +85%, mas **não isola** o
efeito: o X renderizou diferente nas duas execuções (cache 85% vs 73%, e 2
chamadas a mais no worker). O delta é o efeito combinado, não só da síntese.

---

## 10. Estimativas revisadas com base nos testes

### Custo médio por tipo de tarefa

| Tipo | Custo peak | Custo off-peak |
|---|---|---|
| Pergunta simples / 1 arquivo | ~US$ 0,005 | ~US$ 0,003 |
| Navegação 2 sites | US$ 0,0149 | US$ 0,0074 |
| Código (ler, testar, corrigir) | US$ 0,0186 | US$ 0,0093 |
| Relatório em PDF | US$ 0,0149 | US$ 0,0074 |
| Navegação 8 sites | US$ 0,0345 | US$ 0,0173 |
| **Média ponderada (mix realista)** | **~US$ 0,018** | **~US$ 0,009** |

### Planos com o custo medido (não mais estimado)

| | Grátis | Pro | Business |
|---|---|---|---|
| Preço | R$ 0 | R$ 39 (~US$ 7,09) | R$ 129 (~US$ 23,45) |
| Teto interno | US$ 0,50 | US$ 5,00 | US$ 20,00 |
| Tarefas no pior caso (US$ 0,0345) | 14 | 144 | 579 |
| Tarefas no caso típico (US$ 0,018) | 27 | 277 | 1.111 |
| Margem pior caso | −US$ 0,50 | **US$ 2,09 (29%)** | US$ 3,45 (15%) |
| Margem com uso a 75% do teto | — | **US$ 3,34 (47%)** | US$ 8,45 (36%) |

**Mudança importante:** com o custo real medido, o Pro cobre **277 tarefas
típicas**, não as 370 que eu estimara usando só a média de navegação. A margem
no uso intenso (75% do teto) fica em 47%, saudável. No limite absoluto (100% do
teto), 29%.

### Ajuste recomendado

**Teto do Pro: US$ 5,00 está correto**, mas a margem típica (30%) é mais
apertada do que o documento anterior sugeria. Duas opções:

1. **Manter R$ 39 / US$ 5** — margem de 29-30%, aceitável para SaaS com custo
   variável.
2. **Subir para R$ 49 (~US$ 8,91)** — margem de 44-58%, mais folga para
   absorver aumento de preço do provedor.

Recomendo a **opção 2** se houver espaço no mercado; a 1 se o posicionamento for
"mais barato que a concorrência".

### O risco que os dados confirmam

A tarefa de código teve **11.414 tokens de saída** — 5× a navegação. Se um
usuário trabalhar só com código, o custo por tarefa sobe.

Simulação: 50 tarefas de código num mês = US$ 0,93 (peak). Ainda dentro do teto,
mas 65% do limite consumido em 18% das tarefas.

**O teto de US$ 5 é o que impede o prejuízo** — um usuário rodando 270 tarefas
de código consumiria US$ 5,00 e a margem zeraria. Isso é por design.

---

## 11. Decisão final: escada em 3 planos (Grátis · Essencial · Pro)

Considerando o público-alvo brasileiro (usuário de escritório em horário comercial):

### Vantagem cambial e de fuso horário (DeepSeek off-peak no Brasil)

Os horários de pico da DeepSeek (`01:00–04:00` e `06:00–10:00 UTC`, seg–sex)
correspondem ao horário comercial chinês. Em **horário de Brasília (BRT, UTC-3)**:

- **Seg–Sex, `07:00` às `22:00`**: **100% off-peak** (50% de desconto)
- **Sex `07:00` até Dom `22:00`**: **100% off-peak** contínuo
- Peak apenas de madrugadas/noites: `22:00–01:00` (dom–qui) e `03:00–07:00` (seg–sex)

Na prática, praticamente **todo o uso comercial brasileiro paga tarifa off-peak**
(**~US$ 0,009 por tarefa típica** em vez de US$ 0,018).

### Estrutura adotada no backend (`updates-backend`)

| | **Grátis (`free`)** | **Essencial (`essencial`)** | **Pro (`pro`)** |
|---|---|---|---|
| Preço | R$ 0 | **R$ 29/mês** (~US$ 5,27) | **R$ 49/mês** (~US$ 8,91) |
| Teto interno | **US$ 0,50/mês** | **US$ 2,50/mês** | **US$ 5,00/mês** |
| Combo no gateway | `stv/eco` | `stv/eco` | `stv/pro` + `stv/eco` |
| Tarefas típicas (BRT off-peak / peak) | ~55 / ~27 | ~277 / ~138 | ~555 / ~277 |
| Rateio no OmniRoute | sem diário · **US$ 0,25/sem** | **US$ 0,25/dia** · **US$ 0,83/sem** | **US$ 0,50/dia** · **US$ 1,67/sem** |
| Margem a 75% do teto | — | **US$ 3,40 (64%)** | **US$ 5,16 (58%)** |
| Margem no teto 100% (bruta / pós-5% taxa) | −US$ 0,50 | **53% / 48%** | **44% / 39%** |

### Por que o rateio do OmniRoute foi alterado

A regra anterior (`mensal / 30` diário e `mensal / 4` semanal) daria **US$ 0,0167/dia**
no plano Grátis — menor que uma única tarefa longa (US$ 0,0345) ou de código (US$ 0,0186).
Em `OmniRouteClient::applyMonthlyCostLimit`:

- Planos `< US$ 1,00` (`free`): `dailyUsageLimitUsd = null` e `weeklyUsageLimitUsd = mensal / 2` (`US$ 0,25`)
- Planos `>= US$ 1,00` (`essencial`, `pro`): `dailyUsageLimitUsd = mensal / 10` e `weeklyUsageLimitUsd = mensal / 3`

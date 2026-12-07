# Combos do OmniRoute — política de roteamento Stivetec

Esta pasta versiona a configuração de roteamento aplicada no OmniRoute da VPS
(`llm.stivetec.com`). O gateway guarda os combos no próprio SQLite; este arquivo
é a fonte de verdade legível e serve para recriá-los.

Aplicar (na VPS, como usuário `stivetec-llm`):

```bash
export PATH="/home/stivetec-llm/.nvm/versions/node/v22.22.2/bin:$PATH"
export HOME=/home/stivetec-llm NVM_DIR=/home/stivetec-llm/.nvm

omniroute combo delete stv/eco --yes
omniroute combo delete stv/pro --yes

omniroute combo create stv/eco --strategy priority --models \
  "deepseek/deepseek-flash,openrouter/deepseek/deepseek-v4-flash-0731"

omniroute combo create stv/pro --strategy priority --models \
  "deepseek/deepseek-v4-pro,deepseek/deepseek-flash"
```

> `combo delete` **exige `--yes`**. Sem a flag o comando não apaga e sai com
> sucesso silencioso — já causou confusão (os combos "recriados" mantinham os
> modelos antigos).

## `stv/eco` — tarefas simples / plano gratuito

| Campo | Valor |
|---|---|
| Estratégia | `priority` |
| 1º | `deepseek/deepseek-flash` |
| 2º (fallback) | `openrouter/deepseek/deepseek-v4-flash-0731` |

**Validado (06/12/2026):** `finish_reason=tool_calls`, 1 chamada
`read_file({"path": "/etc/hostname"})`, 306 tokens in / 42 out.

## `stv/pro` — tarefas complexas / plano pago

| Campo | Valor |
|---|---|
| Estratégia | `priority` |
| 1º | `deepseek/deepseek-v4-pro` |
| 2º (fallback) | `deepseek/deepseek-flash` |

**Validado:** `finish_reason=tool_calls`, 369 tokens in / 67 out.

## Por que DeepSeek e não OpenRouter

A conta OpenRouter está no tier gratuito e bateu no **limite diário de modelos
grátis**:

```
{"code":429,"message":"Rate limit exceeded: free-models-per-day.
 Add 10 credits to unlock 1000 free model requests per day"}
```

Os 12 modelos `:free` com tool calling existem no catálogo, mas não são
utilizáveis de forma confiável hoje. A chave DeepSeek direta tem saldo
(US$ 22,76) e **tool calling nativo confirmado** em `deepseek-flash`,
`deepseek-chat` e `deepseek-reasoner`.

A OpenRouter permanece como fallback no `stv/eco`.

## Modelos embutidos do OmniRoute — indisponíveis nesta VPS

Dependem de navegador/CLI e falharam:

```
HTTP503  cloudflare-playground/...   needs Playwright and its Chromium browser
HTTP503  ddgw/gpt-5.4-mini           needs the browser pool
```

Instalar Playwright custaria ~400 MB + navegador headless — desproporcional.

## Gestão — confirmada

O backend PHP administra o gateway por loopback com
`x-omniroute-internal-service-token`:

```bash
curl -H "x-omniroute-internal-service-token: $TOKEN" \
  http://127.0.0.1:9352/api/combos        # 200
```

Rotas para o provisionamento de contas:
`POST /api/keys`, `DELETE /api/keys/{id}`, `GET /api/usage/quota`,
`GET /api/usage/budget`.

## Custo observado

| Combo | Tokens (in/out) | Ordem de grandeza |
|---|---|---|
| `stv/eco` | 306 / 42 | fração de centavo |
| `stv/pro` | 369 / 67 | fração de centavo |

A diferença entre eco e pro é o **modelo**, não o volume — o system prompt do
harness (~4,7k tokens) domina o custo de entrada. O teto de custo por usuário é
viável nessa ordem de grandeza.

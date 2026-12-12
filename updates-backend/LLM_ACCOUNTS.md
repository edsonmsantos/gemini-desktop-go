# Modo "Tokens Stivetec" — contas e provisionamento

O cliente recebe uma **chave própria** no gateway de IA e fala **direto** com ele
em `/v1`. O backend só provisiona a chave, aplica o plano e informa consumo.

Este modo é **aditivo**: não substitui os motores existentes (ACP agy/commandcode/
opencode, motor nativo com chave própria, provedores personalizados).

## Por que o backend não faz proxy da inferência

Duas razões, ambas estruturais:

1. **Worker exhaustion.** Uma resposta SSE longa ocupa um worker do PHP-FPM até o
   fim do stream. Com N usuários simultâneos o pool esgota e o backend inteiro
   para — inclusive updates e licenças.
2. **Sem atribuição de uso.** Proxy com uma chave única faz o gateway ver todas
   as requisições com a mesma identidade. Sem chave por conta não há quota,
   isolamento nem auditoria.

Por isso: backend em loopback para **gestão**, cliente direto para **inferência**.

## Fluxo

```
Desktop ──(id token / código)──► /api/llm/credentials
        ◄──(baseURL, apiKey, plano, combo)
        ──(SSE, chave própria)──► https://llm.stivetec.com/v1
```

O gateway responde em `llm_native`. A gestão (`/api/*`) fica bloqueada na borda
pública (404) e só é alcançável em loopback pelo backend.

## Rotas

| Rota | Auth | Função |
|---|---|---|
| `POST /api/llm/credentials` | identidade da licença | provisiona (idempotente) e devolve chave + plano + consumo |
| `POST /api/llm/usage` | identidade da licença | consumo do mês (tokens, % do limite) + janelas `daily`/`weekly`/`monthly` em percentual, lidas do gateway |
| `GET /api/llm/summary?days=` | `X-Update-Token` | visão administrativa agregada |

A identidade é a mesma de `/api/license/verify`, resolvida por
`src/LicenseResolver.php`:

1. `idToken` (Google, verificado por assinatura) — manda sobre o e-mail;
2. `activationCode` + `email`;
3. apenas `email`, quando `require_id_token = false`.

## Limite é em CUSTO, nunca em tokens

| | Interno | Usuário vê |
|---|---|---|
| Unidade | USD (custo) | tokens |
| Onde | `llm_accounts.monthly_cost_limit_micros` | `llm_usage_cache.*_tokens` |
| Aplicado por | OmniRoute (limites diário/semanal da chave) | — |

Motivo: modelos gratuitos têm preço zero. Um teto de **tokens** penalizaria
exatamente quem usa grátis (muitos tokens, custo zero). Com teto de **custo**, o
mesmo plano rende muito mais quando o roteamento escolhe modelos baratos.

A UI expõe uma barra de "X% do plano" e os tokens do mês. Nunca o valor em USD.

### Como o limite é aplicado

O OmniRoute **não** tem teto mensal: expõe `dailyUsageLimitUsd`,
`weeklyUsageLimitUsd` e `fiveHourUsageLimitUsd` por chave. Convertemos o teto
mensal conforme a faixa do plano:
- Grátis (`< US$ 1,00`): sem limite diário (evita bloquear na 1ª tarefa por fração de centavos) e semanal = mensal / 2 (`US$ 0,25/semana`).
- Pagos (`>= US$ 1,00`): diário = mensal / 10 e semanal = mensal / 3 (suporta picos de uso sem estourar o mês de uma vez).

A escrita é `PATCH /api/keys/{id}`. **`/api/keys/{id}/usage-limits` é SOMENTE
LEITURA** (405 em qualquer escrita) — descoberto testando contra o gateway real.

## De onde vêm os números

| Dado | Origem | Por quê |
|---|---|---|
| **Custo** | gateway (`dailySpentUsd`) | é o que o gateway cobra de fato |
| **Tokens** | cliente (`recordClientUsage`) | o gateway não os expõe por chave |

O gateway **não expõe tokens por chave**:
- `/api/usage/analytics` agrega todas as chaves e **ignora** `apiKeyId`;
- `/api/usage/logs` devolve texto sem chave, sem tokens e sem filtro.

O desktop já conta tokens com precisão no `tokenmeter`, então reporta o delta do
turno em `POST /api/llm/usage/report`. O backend soma; o custo continua vindo do
gateway. Assim um cliente adulterado não consegue alterar seu próprio teto, que
depende do custo real cobrado.

⚠️ `refreshUsage()` grava **apenas custo** (`setLlmUsageCost`). Usar
`replaceLlmUsageDay` ali zeraria os tokens já reportados — foi um bug real,
corrigido e coberto por teste.

## Modelos sem preço (fail-closed)

`deepseek-flash` não tem linha de preço no catálogo do OmniRoute. Com a política
padrão (`fail_closed`), usar esse modelo **bloquearia a chave pelo resto da
janela**. Mitigação aplicada na VPS:

```
USAGE_LIMIT_IGNORE_UNPRICED=true
```

Sem isso, o primeiro turno com `deepseek-flash` travaria o usuário.

## Schema

`llm_accounts` — uma linha por licença (`license_id` UNIQUE), com plano, status,
limite em micros e o id/nome da chave no gateway.

`llm_usage_cache` — agregado por `(account_id, day)`: tokens (entrada, cache,
saída), custo em micros e número de requisições.

Não reaproveita `telemetry_usage_daily`: aquela é keyed por `device_id`, não tem
`license_id` e **soma cumulativos duas vezes** em heartbeats repetidos no mesmo
dia.

## Chave em claro

A chave do gateway precisa ser entregue ao cliente, mas **não fica no banco**:
vai para `data/llm-keys/account-<id>.key` com permissão `0600`. O banco é copiado
em backups com mais frequência que esse diretório.

## Configuração

```php
'llm_enabled'                => true,
'omniroute_base_url'         => 'http://127.0.0.1:20128', // gestão (loopback)
'omniroute_service_token'    => '',                       // ou _file
'llm_public_base_url'        => 'https://llm.stivetec.com/v1', // cliente
'llm_plan_cost_limit_free'      => 0.50,   // USD/mês (R$ 0)
'llm_plan_cost_limit_essencial' => 2.50,   // USD/mês (R$ 29/mês)
'llm_plan_cost_limit_pro'       => 5.00,   // USD/mês (R$ 49/mês)
'llm_combo_free'                => 'stv/eco',
'llm_combo_essencial'           => 'stv/eco',
'llm_combo_pro'                 => 'stv/pro',
```

Todas com default no código, para um `config.php` antigo continuar funcionando.

## Testes

```bash
php tests/llm_account.php     # 16 verificações (sem HTTP, gateway falso)
bash tests/llm_routes.sh      # 13 verificações (HTTP, gateway falso)
```

Cobrem: provisionamento idempotente, limite aplicado em USD, credencial com
combo correto, uso agregado, troca de plano, conta suspensa, `llm_enabled=false`,
gateway não configurado, licença inexistente e exigência de identidade nos dois
modos de `require_id_token`.

Nenhum teste toca o gateway real.

## Painel `/admin/accounts`

Em **Painel → Tokens** (`/admin/accounts`), no molde de `/admin/telemetry`:

- **Estado do gateway**: online/offline e combos disponíveis.
- **Cartões**: contas ativas, suspensas, no limite, sem chave, tokens no mês e
  **custo no mês em USD** (aqui o dólar aparece porque é visão interna).
- **Tabela por conta**: e-mail, plano, status, tokens do mês, barra de limite
  consumido (com o valor em USD ao lado) e custo.
- **Ações por conta**: trocar plano/status (`POST /admin/accounts/{id}/plan`,
  reaplica o limite na chave) e sincronizar consumo
  (`POST /admin/accounts/{id}/sync`).

CSRF em todos os formulários; `requireLogin()` na rota.

## Sincronização automática (systemd timer)

`scripts/sync-llm-usage.php` roda a cada 15 minutos, lendo o custo do gateway e
gravando em `llm_usage_cache`. Os tokens **não** vêm daqui — são reportados pelo
cliente.

```bash
# instalar (uma vez, na VPS)
cp systemd/gemini-llm-sync.{service,timer} /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now gemini-llm-sync.timer
```

Verificado em produção: `status=0/SUCCESS`, custo atualizado, tokens preservados.
O serviço roda como `stivetec-gemini` com `ProtectSystem=full` e escrita restrita
a `data/`.

## Pendente

Nada bloqueante. Melhorias possíveis:
- Teto mensal real no gateway (hoje é aproximado por diário/semanal).
- Tokens por chave, se o OmniRoute passar a expor em `/api/usage/*`.
- Tokens por chave: depende do OmniRoute expor isso em `/api/usage/*`. Enquanto
  não expõe, o cliente reporta (ver "De onde vêm os números").

## Estado do deploy (06/12/2026)

Rotas ativas em `https://gemini.stivetec.com`, validadas em produção:

```
POST /api/llm/credentials   → 200 (baseURL + chave + plano + combo)
POST /api/llm/usage         → 200 (tokens + costPercent)
POST /api/llm/usage/report  → 200 (delta de tokens do cliente)
GET  /api/llm/summary       → 401 sem token, 200 com X-Update-Token
```

Turno real validado: motor `native:stivetec` executou `read_file`, respondeu
corretamente, e o consumo foi gravado (14.615 in / 163 out, custo US$ 0,013).

---

# Cliente desktop

## Ativação

Em Configurações → Motor de IA, selecionar **Tokens Stivetec (roteado)**. É uma
opção **adicional** — os motores existentes continuam funcionando.

## Fluxo

```
1. GET  /api/stivetec/status   → credencial + consumo (cache em disco)
2. POST /api/stivetec/sync     → força nova credencial
3. Turno: newNativeProvider()  → usa baseURL+chave devolvidos pelo backend
```

O desktop **não** chama o backend para inferência: a chave é usada direto no
gateway, evitando ocupar workers do PHP-FPM.

## Pacote `internal/llmcred`

| Item | Comportamento |
|---|---|
| Cache | `~/.geminidesktop/llm_cred-<hash-do-servidor>.json`, `0600` |
| Escopo | por BaseURL — trocar de backend não reutiliza credencial antiga |
| Identidade | `license.DefaultIdentityWithToken()` (e-mail + id_token Google) |
| Erros tipados | `ErrNotAuthenticated`, `ErrNotLicensed`, `ErrDisabled`, `ErrSuspended`, `ErrLimitReached` |
| Invalidação | `Invalidate()` remove o cache após 401/403 do gateway |

## Comportamento em falha

- **Credencial indisponível**: o turno falha com mensagem clara ("Não foi
  possível usar seus tokens: …") e orienta trocar de motor ou regularizar a
  licença. Nunca degrada em silêncio.
- **Uso indisponível com credencial válida**: o modo continua utilizável; a UI
  mostra o aviso, sem bloquear o trabalho.
- **Backend fora do ar**: `available: false` com o motivo em `error`.

## UI

Painel no seletor de motor mostrando:
- plano e tokens do mês (a unidade visível é **sempre** tokens);
- barra de "% do plano" (o valor em USD nunca aparece);
- ao passar o mouse sobre o pill de cota, as três janelas em percentual:
  mensal, semanal e diária (com o tempo de renovação quando a diária esgota);
- aviso a partir de 80% do limite;
- botão "Sincronizar credencial".

Erros de cota (HTTP 429 com `usage_limit_exceeded`) são traduzidos em
`llm.FriendlyError` antes de chegar à UI e ao Telegram: o usuário vê "O limite
diário de uso do seu plano foi atingido. A cota renova em 1h41…" em vez do JSON
cru do gateway.

## Testes

```bash
go test ./internal/llmcred/    # 5 testes: cache, identidade, classificação de erro
go test ./internal/server/ -run TestStivetec   # integração ponta a ponta
```

A integração cobre: status com backend falso, provider usando a credencial,
sync forçado, catálogo com `native:stivetec` e backend fora do ar.

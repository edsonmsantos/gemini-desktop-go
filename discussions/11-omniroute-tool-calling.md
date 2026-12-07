# Discussão — Modelos do OmniRoute sem acesso a arquivos (05/12/2026)

## Contexto

Usando o Gemini Desktop com o motor **nativo** apontando para o **OmniRoute**
(`http://localhost:20128/v1`), os modelos gratuitos roteados pelo gateway
aparentavam **não ter acesso aos arquivos** do projeto. O usuário pediu
"leia e entenda esse projeto" e o modelo respondeu pedindo que o conteúdo
fosse colado no chat.

Configuração no momento do diagnóstico (`~/.geminidesktop/config.json`):

```json
"engine": {
  "type": "native",
  "provider": "custom",
  "baseURL": "http://localhost:20128/v1",
  "reasoningEffort": "medium"
}
```

## Diagnóstico

### 1. As ferramentas **foram enviadas** — o app não é o problema

Inspeção dos logs de chamada do próprio OmniRoute (`~/.omniroute/call_logs/`),
50 requisições capturadas. Em **todas**, o app enviou 13 ferramentas:

```
ask_user_question, edit_file, glob_files, grep_search, list_dir,
list_subagents, mcp_tools, read_file, run_command, subagent,
todo_write, web_fetch, write_file
```

Ou seja: `read_file`, `list_dir`, `grep_search` estavam no payload. O modelo
recebeu as ferramentas.

### 2. Nenhum modelo devolveu `tool_calls` estruturado

Varredura das 50 respostas: **zero** continham `"tool_calls"`.

Em vez da chamada estruturada, os modelos escrevem a chamada **como texto**:

| Modelo servido | Saída |
|---|---|
| `cloudflare-playground/zai-org/glm-5.2` | `list_dir("/tmp")` |
| `cloudflare-playground/moonshotai/kimi-k2.6` | `list_dir(path="/tmp")` |
| `cloudflare-playground/moonshotai/kimi-k2.7-code` | `[\n  {\n    "name": "list_dir",\n    "arguments": "{\"path\": \"/tmp\"}"\n  }\n]` |

O motor nativo só executa ferramentas quando recebe `tool_calls` no formato
OpenAI. Texto puro é apenas texto — nada é executado, e o modelo "conclui"
que não tem acesso ao sistema de arquivos.

### 3. Modelos servidos eram de playground, sem credencial real

Todos os modelos que responderam com sucesso vieram de
`cloudflare-playground` (conta `noauth`). Os modelos que teriam tool calling
real falharam por infraestrutura do OmniRoute:

| Erro | Significado |
|---|---|
| `503 Devin agentic bridge is not configured` | `DEVIN_AGENTIC_HOME` não configurado |
| `502 Invalid ZCode app-server hello` | app-server do ZCode inválido |
| `503 Codex app-server transport is not configured` | falta URL/token do Codex |
| `499` (cliente cancelou) | turno abortado |

`deepseek-flash` retornou `No active credentials for provider: deepseek` —
sem chave configurada no OmniRoute.

### 4. Capacidade declarada × capacidade real

O endpoint `/v1/models` do OmniRoute declara `"tool_calling": true` para os
combos `auto/*`, inclusive os que roteiam para playground. A declaração não
corresponde ao comportamento: os modelos de playground recebem as tools mas
não emitem `tool_calls`.

Apenas estes declararam `tool_calling: false` (honestos):

```
ddgw/gpt-5.4-mini, ddgw/gpt-5.6-luna, ddgw/claude-haiku-4-5,
ddgw/mistral-small-2603, ddgw/tinfoil/gpt-oss-120b, ddgw/tinfoil/gemma4-31b,
veoaifree-web/veo, veoaifree-web/seedance, veo-free/veo, veo-free/seedance,
aihorde/526Mix-Animated, aihorde/A-Zovya RPG Inpainting
```

### 5. O app troca o modelo silenciosamente

Log recorrente:

```
[llm] modelo "deepseek-chat" não pertence ao provedor ativo; usando "auto/best-coding"
[llm] modelo "deepseek-flash" não pertence ao provedor ativo; usando "auto/best-coding"
```

O `resolveNativeModel` valida o modelo contra o catálogo do provedor e cai no
default. Isso **mascara** qual modelo realmente respondeu — o usuário acha que
está usando X e está usando `auto/best-coding`, que roteia para playground.

## Conclusão

O problema **não é do Gemini Desktop**: as ferramentas são enviadas
corretamente. O problema é que os modelos gratuitos roteados pelo OmniRoute
(playground `cloudflare-playground`) **não emitem chamadas de ferramenta
estruturadas**, apenas escrevem a chamada como texto.

## Opções para contornar

### A. Credencial real para o orquestrador (recomendado)

Configurar um provedor com tool calling nativo de verdade no OmniRoute
(DeepSeek direto é a opção mais barata) e usar esse modelo como
**orquestrador**, que executa `read_file`, `list_dir`, `run_command`.

### B. Arquitetura híbrida: orquestrador + analista

O app **já suporta** isso hoje, sem código novo:

- **Orquestrador** (tool calling real) lê os arquivos e controla a máquina.
- **Analista** (modelo grátis) recebe o conteúdo **já lido** no prompt e
  devolve a análise.

Implementado via a ferramenta `subagent`, que aceita `model` e
`preset: "research"` (restringe o filho a ferramentas `read`/`fetch`):

```json
{
  "description": "Analisar arquitetura",
  "prompt": "<conteúdo do arquivo já lido pelo orquestrador>",
  "model": "cfp/deepseek-ai/deepseek-v4-flash-0731",
  "preset": "research"
}
```

Desde que o **orquestrador** saiba chamar ferramentas, o analista nunca
precisa emitir `tool_calls` — ele recebe texto pronto.

### C. Corrigir a troca silenciosa de modelo

O fallback em `resolveNativeModel` deveria **avisar na UI** em vez de trocar
em silêncio, ou usar o primeiro modelo real do provedor em vez de um combo
`auto/*` que esconde o destino.

### D. Evitar combos `auto/*` com OmniRoute

Enquanto o OmniRoute rotear para playground, escolher o modelo **concreto**
(`cfp/...`, `ddgw/...`) em vez de `auto/*` — assim fica explícito quem
respondeu e se tem tool calling.

## Teste rápido de sanidade

Antes de usar um modelo para orquestrar, verificar se ele emite `tool_calls`:

```bash
curl -s -H "Authorization: Bearer $OMNIROUTE_KEY" \
  -H 'Content-Type: application/json' \
  http://localhost:20128/v1/chat/completions -d '{
    "model": "SEU_MODELO",
    "messages": [{"role":"user","content":"Liste /tmp com list_dir."}],
    "tools": [{"type":"function","function":{
      "name":"list_dir","description":"Lista arquivos",
      "parameters":{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}
    }}],
    "stream": false
  }' | python3 -c "import json,sys;d=json.load(sys.stdin);m=d['choices'][0]['message'];print('TOOL_CALLS OK' if m.get('tool_calls') else 'SEM tool_calls — NAO serve para orquestrar')"
```

## Achados extras (fora do escopo desta discussão)

- `auto/*` combos ocultam o provedor real; útil para resiliência, ruim para
  diagnóstico.
- O OmniRoute declara `tool_calling: true` para modelos de playground que não
  o fazem — a UI do app confia nesse flag.
- Erros de infraestrutura do OmniRoute (Devin/ZCode/Codex) aparecem como 5xx
  no app e não são distinguíveis de falha do modelo.

## Status

- **Nada foi alterado** no código nesta investigação (a pedido do usuário).
- Pendências relacionadas, tratadas à parte: CRUD de provedores personalizados
  e correção visual dos `<select>` no tema escuro.

---

# Adendo — Modelos gratuitos com tool calling (06/12/2026)

Com o CRUD de provedores pronto, foram adicionadas chaves de **OpenRouter** e
**OpenCode Go** dentro do OmniRoute. Objetivo: achar modelos gratuitos que
realmente emitam `tool_calls`, resolvendo o problema original.

## Teste empírico (não confiar no flag `tool_calling`)

Metodologia: chamada direta com uma ferramenta `list_dir` e verificação de
`choices[0].message.tool_calls`. Depois, um ciclo completo de agente
(pedido → `tool_calls` → resultado da tool → resposta final) e por fim
consistência em 3 tarefas distintas (ler / listar / buscar).

### OpenRouter `:free` — 9 de 10 aprovados

| Modelo | tool_calls | Ciclo de agente | Escolha correta (3 tarefas) | Contexto |
|---|---|---|---|---|
| `openrouter/~recursive/flint-latest:free` | sim | OK | 3/3 | 262k |
| `openrouter/recursive/flint-v1.1:free` | sim | OK | 3/3 | 262k |
| `openrouter/liquid/lfm-3-1.7b:free` | sim | OK | 3/3 | 262k |
| `openrouter/particle-ai/particle-1:free` | sim | OK | 3/3 | 1M |
| `openrouter/nvidia/nemotron-3.5-super-vl:free` | sim | OK | 3/3 | 1M |
| `openrouter/nvidia/nemotron-3.5-lightning:free` | sim | OK | 3/3 | 1M |
| `openrouter/nvidia/nemotron-3-ultra-550b-a55b:free` | sim | OK | 3/3 | 1M |
| `openrouter/baidu/ernie-5.5-flash-preview:free` | sim | OK | 2/3 | 1M |
| `openrouter/nvidia/nemotron-3-nano-omni-30b-a3b-reasoning:free` | sim | OK | 2/3 | 256k |
| `openrouter/scaledown/toolcall:free` | sim | **resposta vazia** | — | 1M |
| `openrouter/google/gemma-4-26b-a4b-it:free` | 429 | — | — | — |
| `openrouter/google/gemma-4-31b-it:free` | 429 (cooldown) | — | — | — |

### OpenCode Go — não utilizável

Todos os modelos retornaram erro do upstream:

```
400: Model "<x>" isn't included in OpenCode Go
403: An active OpenCode Go subscription is required
```

O catálogo em `/v1/models` lista 105 modelos, mas nenhum está liberado para
esta credencial. Não serve como fonte de modelos gratuitos.

## Validação no app real

Criada conversa no Gemini Desktop com `openrouter/baidu/ernie-5.5-flash-preview:free`
e o pedido "leia dados.txt e diga o conteúdo":

```
13.40s TOOL read_file -> pending
13.42s TOOL read_file -> in_progress
13.42s TOOL read_file -> completed | 'Arquivo: /tmp/tooltest/dados.txt ...'
resposta final: 'O arquivo `dados.txt` contém exatamente: conteudo-secreto-abc123'
>>> LEU O ARQUIVO? True
```

O laço completo funciona: o modelo emite `tool_calls`, o harness executa
`read_file`, devolve o resultado e o modelo responde com o conteúdo real.

## Recomendação

Para o motor nativo, cadastrar um provedor apontando para o OmniRoute e
selecionar um destes modelos:

- **melhor equilíbrio**: `openrouter/particle-ai/particle-1:free` (1M ctx, 3/3)
- **alternativas sólidas**: `openrouter/~recursive/flint-latest:free`,
  `openrouter/recursive/flint-v1.1:free`
- **maior janela**: `openrouter/nvidia/nemotron-3-ultra-550b-a55b:free` (1M)

Evitar: `scaledown/toolcall:free` (emite tool call mas devolve resposta vazia)
e os `gemma-4-*:free` (rate limit/cooldown).

## Ressalva operacional

Todos os `:free` da OpenRouter compartilham cota por conta. Nos testes houve
`429` esporádico sob concorrência — em uso real com turnos longos, é esperado
rate limit. Para trabalho contínuo, manter um modelo pago como fallback.


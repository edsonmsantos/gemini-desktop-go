# Browser Bridge

Permite que agentes de IA (ZCode, Antigravity CLI, OpenCode, qualquer cliente MCP) **leiam e interajam com a aba ativa do seu Brave real** — com seus logins, sem reiniciar o navegador e sem flags de debug.

```
┌──────────────────────┐  ws://127.0.0.1:9223 (token)   ┌─────────────────────┐
│ Extensão Brave (MV3) │ ◄────────────────────────────► │ Daemon Node (local) │
│ tabs, scripting,     │   {id, cmd, args} ⇄ resultado  │ • WS server         │
│ debugger             │                                │ • HTTP server (UI)  │
└──────────────────────┘                                │ • SQLite Cache (48h)│
                                                        │ • MCP server (stdio)│
                                                        └─────────┬───────────┘
                                                                  │ stdio
                                                   ┌──────────────┴──────────────┐
                                                   │  ZCode   •   Antigravity    │
                                                   └─────────────────────────────┘
```

- A extensão sabe **qual é a aba que você está** (ativa da última janela focada — mesmo com o terminal em foco) e executa tudo nela.
- O daemon traduz chamadas MCP em comandos; se dois clientes de IA abrirem o daemon ao mesmo tempo, o segundo vira "modo agente" e repassa ao primeiro (nenhuma porta extra, nada duplicado).
- **Cache Centralizado de 48h**: Todas as leituras de páginas, respostas de API e capturas de tela são armazenadas localmente em SQLite WAL e disco para zero-token replay, auditoria e consultas instantâneas.
- **Painel Web Integrado**: Interface gráfica interativa em `http://127.0.0.1:9223/cache` para busca textual ampla, inspeção de dados de backend e visualização de imagens em alta resolução.

## Filosofia

> A máxima do projeto é **"parecer humano controlando o site para o site"**.

O que o site não percebe pode — e deve — ser feito do modo mais eficiente possível:
- **1. Zona INVISÍVEL ao site**: leitura por injeção no DOM, extração de texto, snapshot estruturado e uploads via CDP (`DOM.setFileInputFiles`) operam com eficiência máxima, sem simulação desnecessária.
- **2. Zona OBSERVÁVEL pelo site**: eventos de input (cliques, digitação, rolagem, arrasto) são **trusted por padrão** via CDP Input com cadência humana portada do `input_real.py` (micro-pausas, lognormal, jitter e overshoot corrigido), recorrendo a eventos sintéticos apenas em fallback se o depurador for bloqueado.
- **3. Faixa de depuração do navegador**: visível apenas para o usuário na interface do navegador — perfeitamente aceitável e transparente.

### Novidades da v2 (extensão v0.3.1 + daemon em Go)

- **Extensão v0.3.0** — as regras que estavam em manuais viraram comportamento da ferramenta: `snapshot` (observação compacta com **referências estáveis** `[abc12]`, que só expiram com navegação), `act` (ações em lote com **auto-espera** após cada passo, interrompendo no 1º erro), `extract` (JSON estruturado de spec/tabela), `tab` (gestão de abas), `save` (conteúdo vai para o daemon gravar em disco sem passar pelo contexto), `input` experimental via CDP (eventos `isTrusted`) e `screenshot` com **fallback CDP para aba inativa** + redução de largura. Os comandos legados seguem 100% intactos (contrato em [API v2 da extensão](#api-v2-da-extensão-contrato-para-o-daemon-v2)).
- **Daemon v2 em Go** — binário único sem Node (~19 MB, `CGO_ENABLED=0`, cross-compile Windows/Linux): mesmo protocolo e porta, REST **com token obrigatório** (sem CORS aberto), barreira de aprovação (`mode: ask`) para tools de ação, skills **instaláveis por fora** (`skills install` — nada embutido no binário) e extensão embutida (`extension extract`). Detalhes em [Daemon v2 (Go)](#daemon-v2-go).
- **Status da transição**: o daemon **Node continua sendo o runner padrão** em uso até o corte; o binário Go já está pronto e validado (28 tools via MCP, gates e smoke verde). Migração: recarregue a extensão em `brave://extensions`, compile o binário (abaixo) e registre no `agy`.

---

## Como usar (você)

Depois de configurado, é conversa normal com o agente — ele aciona as tools sozinho:

| Você pede | O agente faz |
| --- | --- |
| *"O que está na minha aba atual?"* | `browser_active_tab` + `browser_get_content` e resume |
| *"Tira um print do que estou vendo"* | `browser_screenshot` e te mostra a imagem |
| *"Quais elementos posso clicar nesta tela?"* | `browser_som_screenshot` ou `browser_get_interactives` com marcações numeradas |
| *"Abre o sistema corporativo e pesquisa o cadastro"* | navega pelo menu, preenche campos e pesquisa — aguardando os carregamentos |
| *"Capture os dados que vieram do backend"* | `browser_get_api_data` extrai o JSON puro da API XHR/Fetch |
| *"Consulte no cache o que vimos há pouco"* | `browser_get_cached` busca no SQLite local por conteúdo, CPF, termo ou URL |
| *"Monitora o console dessa página enquanto recarrego"* | `browser_console` (start/get/stop) |
| *"Quais requisições essa página faz?"* | `browser_network` com `captureBody` |

Dica para sistemas legados com iframe: diga ao agente *"o conteúdo carrega em iframe"* uma vez — ou confie nele: se o texto vier curto ou só com menus, ele repete com `frame:"all"` (ver [AGENTS.md](AGENTS.md)).

---

## Como usar (a IA)

As regras de operação para agentes estão no **[AGENTS.md](AGENTS.md)**: ordem das chamadas, pinagem de aba, suporte a frames, consumo de JSON de APIs vs raspagem de DOM, uso de Set-of-Mark visual e etiqueta com sistemas lentos (1 clique → esperar → ler). Se você mantém um repositório ou skill de domínio, referencie o AGENTS.md dele a este.

---

## Requisitos

- Node.js ≥ 18 (daemon atual) e **Go ≥ 1.24** (daemon v2)
- Brave (ou Chrome/Edge — é Chromium)

---

## Instalação

```bash
cd browser-bridge
npm install
npm run build
npm run token     # mostra o token de pareamento (gerado na 1ª execução)
```

### Daemon v2 em Go (opcional na transição)

```bash
go build -o "$HOME/bin/browser-bridge" .          # Linux/macOS
# Windows: CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o browser-bridge.exe .

"$HOME/bin/browser-bridge" version
# registrar no agy (quando decidir cortar o Node):
agy mcp add browser-bridge "$HOME/bin/browser-bridge" mcp
```

---

## Configurar o Brave

1. Abra `brave://extensions`
2. Ative **Developer mode** (canto superior direito)
3. **Load unpacked** → selecione a pasta `browser-bridge/extension`
4. A página de opções da extensão abre sozinha: **cole o token** (`npm run token`) e clique em **Salvar e reconectar**
5. O ícone da extensão na barra deve mostrar o badge **ON**

> Se a página de opções não abrir: clique no ícone da extensão (é um popup de configuração/status) ou use o atalho para abrir as configurações da extensão.

---

## Configurar o ZCode

O servidor já está configurado no **escopo usuário** — funciona em qualquer projeto. O ZCode lê de `~/.zcode/cli/config.json`:

```json
{
  "mcp": {
    "servers": {
      "browser-bridge": {
        "type": "stdio",
        "command": "node",
        "args": ["/caminho/absoluto/browser-bridge/dist/index.js"]
      }
    }
  }
}
```

> ⚠️ ZCode **não** lê um `.mcp.json` na raiz do projeto (isso é convenção de outros clientes). Workspace scope seria `<repo>/.zcode/config.json` com a mesma estrutura `mcp.servers`.

Reinicie o ZCode — em **Settings → MCP** o servidor `browser-bridge` deve aparecer conectado, e as tools `browser_*` ficam disponíveis para o agente.

---

## Configurar o Antigravity

**Via CLI (`agy`):**

```bash
agy mcp add browser-bridge "node" "/caminho/absoluto/browser-bridge/dist/index.js"
agy mcp list          # deve aparecer como "enabled"
```

**Teste por linha de comando** (modo print, prompt único não-interativo):

```bash
agy -p "Use a tool browser_active_tab do MCP browser-bridge e diga a aba ativa" \
    --dangerously-skip-permissions
```

**Via IDE:** Agent Panel → ⚙ (Settings) → **MCP** → **Manage MCP Servers** → adicione ao objeto `mcpServers`:

```json
{
  "mcpServers": {
    "browser-bridge": {
      "command": "node",
      "args": ["/caminho/absoluto/browser-bridge/dist/index.js"]
    }
  }
}
```

O primeiro cliente que abrir o daemon vira o "primário"; os demais conectam como agentes e compartilham a mesma extensão e a mesma base de dados.

---

## Tools disponíveis

| Tool | O que faz |
| --- | --- |
| `browser_status` | Diagnóstico da ponte (modo, extensão conectada, porta, token) |
| `browser_active_tab` | Informações da aba ativa atual |
| `browser_list_tabs` | Lista todas as abas abertas no navegador |
| `browser_select_tab` | Define a aba alvo padrão para ações subsequentes |
| `browser_get_content` | Título, URL, estrutura, texto legível e links da página |
| `browser_get_interactives` | Árvore enxuta de elementos interativos com `targetId` ([1], [2]...) — economiza até 95% de tokens |
| `browser_get_html` | HTML bruto renderizado no DOM (suporta iframes com `frame:"all"`) |
| `browser_screenshot` | Captura de tela limpa da área visível em PNG ou JPEG de alta definição |
| `browser_som_screenshot` | Set-of-Mark visual: screenshot com marcadores numerados auto-removidos em <50ms (máxima discrição) |
| `browser_get_api_data` | Intercepta e decodifica respostas JSON de APIs backend (XHR/Fetch) sem telemetria nem ruído de DOM |
| `browser_get_cached` | Consulta ou recupera conteúdo textual, JSONs ou imagens salvas no cache SQLite de 48h sem re-acessar a rede |
| `browser_cache_stats` | Estatísticas em tempo real do cache de 48h (entradas ativas, espaço em disco e distribuição por tipo) |
| `browser_evaluate` | Executa JavaScript na página (main world com fallback para CDP em caso de bloqueio por CSP) |
| `browser_click` | Clica por `targetId` numérico, seletor CSS ou texto visível |
| `browser_type` | Digita em campos por `targetId` ou seletor (compatível com React; `submit:true` pressiona Enter) |
| `browser_press_key` | Dispara teclas como Enter, Tab, Escape, setas no elemento focado |
| `browser_scroll` | Rola a página para cima ou para baixo |
| `browser_navigate` | Navega para uma URL e aguarda o carregamento completo |
| `browser_wait_for` | Aguarda texto ou seletor aparecer na página com timeout configurável |
| `browser_console` | Gravação e inspeção de logs de console (`start`, `get`, `clear`, `stop`) |
| `browser_network` | Gravação e inspeção de requisições de rede com suporte a corpo (`captureBody`) |

---

## Input Realista (`input_real.py`)

Companion tool de **input de mouse/teclado em nível de sistema operacional**, indistinguível de humano — os eventos chegam ao navegador com `isTrusted: true`. Motivação: o bridge sintético (`browser_click`, `browser_type`, `evaluate` com `dispatchEvent`) produz eventos `isTrusted: false`, e UIs desconfiadas (modais do Reddit, editores ricos, botões de confirmação) os **filtram**. Quando o clique/digitação sintético "não pega" numa UI, esta é a rota de escape.

**Requisitos (por máquina):** sessão **X11** (recusa Wayland — backend futuro: ydotool/uinput), `xdotool`, `xclip` e `pynput` no venv.

```bash
# deps de sistema (uma vez por máquina)
sudo apt install -y xdotool xclip

# pynput no venv global-ai (venv não é versionado — recriar por máquina;
# máquinas sem ensurepip instalam Python deps via uv)
~/.local/bin/uv venv ~/.venvs/global-ai           # se ainda não existe
~/.local/bin/uv pip install --python ~/.venvs/global-ai/bin/python pynput

# diagnóstico de configuração em 1 passo (não move o mouse)
~/.venvs/global-ai/bin/python scripts/input_real.py check
# → {"ok": true, "pronto": true, "itens": {sessao_x11, display, xdotool, xclip, pynput, mouse, abort_esc}}
```

**Comandos** (saída sempre em JSON; segurar **Esc** aborta qualquer ação em andamento):

| Comando | O que faz |
| --- | --- |
| `pos` | posição atual do cursor |
| `move X Y` | trajetória de Bézier com tremor de mão e overshoot ocasional + correção |
| `click [X Y]` | pausa de mira humana + press/release real (`--clicks 2/3` para duplo/triplo clique) |
| `type "texto"` | digitação caractere a caractere com cadência lognormal (~45 wpm ≈ 272ms/char), typos ocasionais corrigidos e pausas de pontuação |
| `key enter\|tab\|...` | tecla de controle real |
| `scroll 0 4` | roda física em entinhos (dy positivo = para baixo) |

Detalhes que importam:

- Chars **fora do keymap** (ã, é, í, —) vão por **colagem de 1 char** com clipboard salvo e restaurado — remapeamento core do X11 não chega no Chromium (que só enxerga keymaps XKB).
- O input vai para a **janela focada / sob o cursor**: ative a janela alvo (`xdotool windowactivate`) e posicione o cursor dentro dela antes de `scroll`/`key` — rodar a roda fora rola outro app.
- O **mouse físico é sequestrado** durante a execução — mantenha sequências curtas e avise quem estiver usando a máquina.

Para agentes: receita de calibração página→tela em 1 passo, integração com o bridge e regras de segurança no **[AGENTS.md](AGENTS.md)**. Página de teste com log de eventos (`isTrusted`, coordenadas, cadência): `tests/input-test.html`. Validado em produção: modal de flair do r/slavelabour confirmado com clique real após ignorar cliques sintéticos.

---

## Motor de Cache Persistente de 48 Horas

O Browser Bridge integra um subsistema local de persistência e auditoria projetado para economia drástica de tokens e reprocessamento instantâneo sem necessidade de re-navegação.

### 1. Arquitetura e Armazenamento Local
- **Banco de Dados SQLite**: Salvo em `~/.browser-bridge/cache.db` operando em modo WAL (`Write-Ahead Logging`) e sincronização normal para leituras e gravações ultra-rápidas (<2ms).
- **Armazenamento de Mídia**: Imagens (`screenshot` e `som_screenshot`) são armazenadas em disco em `~/.browser-bridge/storage/YYYY-MM-DD/` com nomes únicos baseados em hash criptográfico.
- **Gravação Centralizada no Daemon**: O `HostBridge` intercepta de forma transparente todas as ações processadas no navegador. Seja uma captura solicitada pelo agente, pela IDE ou por comandos diretos, o payload é persistido centralmente com deduplicação temporal automática (<2s).
- **Furtividade Máxima no Navegador**: Nenhum dado é gravado no `chrome.storage` ou cookies da extensão. O navegador opera limpo e sem vestígios de auditoria local.
- **Retenção (TTL 48h)**: Registros com mais de 48 horas e seus arquivos binários associados no disco são limpos automaticamente em background.

### 2. Busca Abrangente em Todo o Conteúdo (Full-Content Search)
A consulta no cache pesquisa simultaneamente em:
- **`payload`**: Todo o corpo do documento, JSON bruto parseado de APIs, árvore interativa ou texto extraído. Permite localizar entradas pesquisando diretamente por nomes, identificadores, números de documento, chaves de JSON ou trechos de notícias.
- **`title`**: Título da página ou aba.
- **`url`**: Endereço web completo ou endpoint de API.

Exemplo de consulta no terminal via API REST:
```bash
curl -s "http://127.0.0.1:9223/api/query?query=TermoDeBusca" | jq .
```

Ou diretamente pelo MCP:
```json
{
  "name": "browser_get_cached",
  "arguments": {
    "query": "TermoDeBusca",
    "contentType": "api_data"
  }
}
```

### 3. Detecção Binária de Mídia (Magic Bytes)
O serviço de imagens não depende de extensões declaradas: analisa diretamente a assinatura binária dos primeiros bytes (`0x89 50 4E 47` para PNG, `0xFF D8 FF` para JPEG e `0x52 49 46 46` para WebP). O endpoint `/api/image` responde com o cabeçalho `Content-Type` exato e `Content-Length`, assegurando renderização perfeita em qualquer navegador e leitor de imagens.

---

## Painel Web Interativo (`/cache`)

O daemon disponibiliza um painel visual moderno e responsivo para inspeção e auditoria:

👉 **URL Local**: `http://127.0.0.1:9223/cache`  
(Também acessível pelo botão **"🗄️ Abrir Gerenciador de Cache (48h)"** no popup da extensão)

### Funcionalidades do Painel:
- **Contadores em Tempo Real**: Métricas de entradas ativas, espaço ocupado em disco (SQLite + imagens), volume de respostas JSON de API e capturas de tela.
- **Busca em Tempo Real**: Campo de busca com debounce automático pesquisando em todo o conteúdo textual, títulos e URLs.
- **Filtros por Domínio e Tipo**: Isole registros por host (ex.: portais de notícias, sistemas internos) ou por categoria (`api_data`, `interactives`, `screenshot`, `som_screenshot`, `content`, `html`).
- **Galeria Visual com Carregamento Imediato**: Miniaturas em alta definição geradas a partir das capturas reais da tela.
- **Modal de Detalhes Completo**:
  - Exibição de imagens em alta resolução com botão para download imediato (`.png` / `.jpg`).
  - Visualizador de código com formatação de JSON estruturado e payloads de texto.
  - Botão **"📋 Copiar"** para transferir o conteúdo diretamente para a área de transferência.
- **Gerenciamento de Armazenamento**: Ações para exclusão individual de registros, limpeza de itens expirados ou expurgo total do cache.

---

## API REST Local do Daemon

> **Daemon v2 (Go)**: todas as rotas exigem token (`Authorization: Bearer <token>` ou `?token=`), sem CORS aberto — mudança de segurança em relação ao Node. A tabela abaixo descreve o daemon Node legado.

O daemon Node.js expõe uma API REST local na porta configurada (padrão `9223`):

| Endpoint | Método | Descrição |
| --- | --- | --- |
| `/api/stats` | `GET` | Retorna diagnóstico geral, contagem por tipo e total de bytes consumidos. |
| `/api/query` | `GET` | Consulta filtrada. Parâmetros: `query` (termo no payload/título/URL), `domain`, `contentType`, `limit`. |
| `/api/entry` | `GET` | Retorna o registro completo pelo `id` (inclui payload textual ou flag `hasImage`). |
| `/api/image` | `GET` | Streaming da imagem decodificada pelo `id` com `Content-Type` e `Content-Length` corretos. |
| `/api/delete` | `POST` | Remove um registro específico pelo `id` e apaga seu arquivo de imagem correspondente no disco. |
| `/api/clean-expired`| `POST` | Executa a limpeza forçada de registros anteriores a 48 horas. |
| `/api/clear-all` | `POST` | Expurga todo o banco de cache e esvazia a pasta de mídia local. |

---

## Manipulação de Frames e Iframes

Diversas tools suportam o parâmetro `frame` para interagir com páginas corporativas e sistemas legados que carregam conteúdo em múltiplos iframes:

- Omitido ou `"main"` — opera apenas no documento raiz (padrão).
- `"all"` — varre todos os frames da página. `browser_get_content` e `browser_get_html` retornam o conteúdo separado por frame; `browser_click` e `browser_type` encontram o elemento em qualquer frame automaticamente.
- `"trecho-da-url"` — seleciona o iframe cuja URL contém o trecho informado.
- Número — direciona diretamente ao `frameId`.

`browser_wait_for` e `browser_press_key` também respeitam o direcionamento por frame. Se o `browser_get_content` retornar apenas menus ou estrutura vazia, utilize `frame: "all"`.

---

## Testes Automatizados

Para validar todo o ecossistema sem necessidade de abrir o navegador:

```bash
npm run smoke
```

O comando inicia um daemon primário, simula uma extensão conectada, conecta um cliente MCP em modo agente e exercita as 21 tools com dezenas de asserções funcionais.

Para os comandos v2 da extensão: `node scripts/smoke-v2.mjs` e `npm run test:unit` (testes unitários das funções puras com `node:test`).

Para depurar o daemon diretamente (sem MCP), use o cliente WS mínimo [`bb.mjs`](bb.mjs): `node bb.mjs <cmd> '{"json":"args"}' [saida.png]`.

---

## API v2 da extensão (contrato para o daemon v2)

Comandos WebSocket consumidos pelo daemon a partir da extensão MV3 (`{ type: "cmd", id, cmd, args }` → `{ type: "result", id, ok, data | error }`):

| Comando | Parâmetros (`args`) | Resposta (`data`) | Descrição |
| --- | --- | --- | --- |
| `tab` | `{ op: "list" \| "new" \| "close" \| "activate" \| "current", tabId?, url?, background? }` | `{ tabs: [...] }`, `tabInfo`, ou `{ closed: tabId }` | Gerenciamento unificado de abas (listar, criar, fechar, ativar e consultar aba atual). |
| `snapshot` | `{ tabId?, scopeSelector?, textMaxChars?=4200, viewportOnly?=true }` | `{ tabId, url, title, hash, frames: [{ frameId, url, refs: [...], text, textChars }], totalChars }` | Snapshot compacto multi-frame com refs estáveis alfanuméricas [a-z0-9]{5} e hash SHA-1 do texto concatenado. |
| `act` | `{ tabId?, steps: [{ op: "click"\|"type"\|"fill"\|"select"\|"press"\|"hover"\|"scroll"\|"drag"\|"upload"\|"watch"\|"wait"\|"waitFor"\|"navigate", ref?, selector?, id?, value?, key?, from?, to?, files?, until?, humanize?, once?, exact?, budgetMs?, pollMs?, clicks?, ms?, text?, url? }], return?="diff" \| "full" \| "none", textMaxChars?, humanize? }` | `{ ok: true, results: [...], snapshot?, diff? }` ou `{ ok: false, stepIndex, error, staleRefs?, resultsParciais: [...] }` | Execução em lote de passos com motor trusted e cadência humana por padrão, fallback sintético se o debugger falhar. Diff destaca overlays modais. |
| `watch` | `{ tabId?, until: [{ appear?, gone?, settle? }], budgetMs?=30000, pollMs?=400 }` | `{ ok: boolean, matched: {...}, waitedMs, budgetMs }` | Sentido/atenção com budget longo executado diretamente na extensão sem sobrecarregar o cliente. |
| `extract` | `{ tabId?, spec?: [{ name, selector, attr?, all?, max? }], table?: { selector, columns: [{ name, selector, attr? }] }, frame? }` | `{ items: { name: valor }, rows: [{ col: valor }], counts: { items, rows } }` | Extração estruturada pontual de dados e tabelas sem overhead de trafegar o DOM completo. |
| `save` | `{ tabId?, kind: "html" \| "pdf" \| "screenshot" \| "mhtml", format?, quality? }` | `{ kind, data: string\|base64, mimeType, filenameSuggestion }` | Exportação de conteúdo em HTML completo (cap 5MB), PDF (via CDP), captura ou MHTML. |
| `screenshot` (v2) | `{ tabId?, format?, quality?, maxWidth?, som? }` | `{ tabId, url, title, mimeType, data, width?, height?, via: "visibleTab" \| "cdp" }` | Captura de tela com fallback automático para CDP em abas inativas/minimizadas, downscale via OffscreenCanvas e suporte a SoM. |
| `input` | `{ op: "click" \| "type" \| "key" \| "scroll", x?, y?, text?, key?, clicks?, dx?, dy? }` | `{ ok: true, via: "cdp-input", note }` | Despacho experimental de eventos trusted de mouse e teclado em nível de CDP. |
| `ping` | `{}` | `{ pong: true }` | Verificação de conectividade e keepalive do Service Worker. |

---

## Solução de problemas

- **"Nenhuma extensão do navegador está conectada"**: Verifique se o Brave está aberto, se a extensão está carregada em `brave://extensions` e se o token confere com o gerado por `npm run token`.
- **Badge OFF na barra do navegador**: Certifique-se de que a porta nas opções da extensão confere com `BROWSER_BRIDGE_PORT` (padrão 9223).
- **"Falha ao injetar na aba"**: Páginas internas protegidas (`chrome://`, `brave://`, Web Store) não permitem injeção de scripts por segurança do Chromium. Navegue para qualquer página HTTP ou HTTPS.
- **Screenshot em branco ou falhando**: A janela do navegador não pode estar minimizada e a aba alvo precisa estar aberta na janela focada.
- **Aviso amarelo de depuração no topo da tela**: Ativado temporariamente quando o depurador CDP é requisitado (ex.: `browser_console`, `browser_network` ou `browser_get_api_data`). É um comportamento nativo e visual de segurança do Chromium.
- **Porta em uso ao iniciar**: O daemon primário já está ativo em segundo plano; qualquer nova instância inicia automaticamente em modo agente transparente.

---

## Variáveis de ambiente

| Variável | Padrão | Descrição |
| --- | --- | --- |
| `BROWSER_BRIDGE_PORT` | `9223` | Porta do servidor WebSocket e da interface HTTP local |
| `BROWSER_BRIDGE_TOKEN` | — | Permite definir um token estático (substitui a leitura de `token.txt`) |
| `BROWSER_BRIDGE_DIR` | `~/.browser-bridge` | Diretório base para armazenamento do banco SQLite, tokens e mídia |

---

## Segurança e Privacidade

- **Escuta Exclusivamente Local**: O servidor WebSocket e HTTP escuta **apenas em `127.0.0.1`**.
- **Autenticação Obrigatória**: Conexões exigem o token secreto gerado em `~/.browser-bridge/token.txt` e validação da origem `chrome-extension://`.
- **Comunicação por stdio com o Agente**: O protocolo MCP opera por stdio local, sem portas expostas externamente.
- **Isolamento de Dados**: Nenhuma informação de navegação, credenciais ou capturas de tela é enviada para servidores remotos; todo o processamento e retenção ocorrem 100% na sua máquina.

---

## Daemon v2 (Go)

O daemon v2 foi reimplementado em Go puro (`CGO_ENABLED=0`), unificando o relay WebSocket, cache SQLite 48h, API REST com autenticação obrigatória por token, barreira de aprovação para modo `ask`, servidor MCP stdio de alto desempenho, extração de extensão embutida e gerenciador de skills instaláveis.

### Compilação (Build)

```bash
# Compilar binário nativo no diretório bin/
go build -o bin/browser-bridge .

# Cross-compilação Windows / Linux (CGO_ENABLED=0)
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o bin/browser-bridge .
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o bin/browser-bridge.exe .
```

### Subcomandos Disponíveis

- **`browser-bridge mcp`** (padrão sem subcomando):
  Executa a eleição de porta (assume como primário ou conecta como shadow agent) e inicia o servidor MCP via stdio. Encerra graciosamente em menos de 2s quando o cliente de IA fecha o stdin (EOF), prevenindo processos órfãos.
- **`browser-bridge serve`**:
  Inicia o daemon standalone (servidor WS para extensão/agentes, API REST e painel web de cache) em primeiro plano. Finaliza limpo com SIGINT/SIGTERM.
- **`browser-bridge token`**:
  Imprime no terminal o token de autenticação (de `~/.browser-bridge/token.txt` ou variável `BROWSER_BRIDGE_TOKEN`).
- **`browser-bridge version`**:
  Exibe a versão atual do daemon.
- **`browser-bridge install browsers [--browser brave|chrome|edge|chromium|all] [--remove] [--update-url <url>]`**:
  Instala a política empresarial `ExtensionSettings` no sistema operacional para que o navegador instale e atualize a extensão automaticamente. No Windows grava em `HKCU\Software\Policies` sem privilégios de administrador; no Linux grava em `/etc/*/policies/managed/`.
- **`browser-bridge doctor [--json]`:
  Executa um diagnóstico completo de uma linha por item: estado do daemon, porta, extensão conectada, ID determinístico esperado, políticas por navegador, agy no PATH e token de segurança.
- **`browser-bridge update-host bundle --base-url <https> [--out <dir>]`**:
  Empacota a extensão em formato CRX3 assinado (`ext.crx`) e gera o manifesto `update.xml` para hospedar em VPS próprio com domínio HTTPS.
- **`browser-bridge extension extract [--dir <destino>]`**:
  Extrai a extensão do navegador embutida no binário para `~/.browser-bridge/extension` (ou pasta indicada) para carregamento manual descompactado.
- **`browser-bridge extension id`**:
  Exibe o ID fixo global e estável da extensão (`jdmlnlfgfkhlpfemlbokahlichlbefkc`).
- **`browser-bridge skills list [--from <dir|zip>] [--into <dir>]`**:
  Lista as skills disponíveis na fonte informada e indica quais já se encontram instaladas em `~/.agents/skills/`.
- **`browser-bridge skills install [--from <dir|zip>] [--name <skill>]... [--all] [--force] [--into <dir>]`**:
  Instala pastas de skills para `~/.agents/skills/`. Jamais sobrescreve sem `--force`. Suporta fontes em diretório ou arquivos `.zip`.

**Flags Globais:**
- `--port <num>`: Define a porta TCP local (padrão `9223` ou `BROWSER_BRIDGE_PORT`).
- `--dir <path>`: Define o diretório de dados e cache (padrão `~/.browser-bridge` ou `BROWSER_BRIDGE_DIR`).

---

## Distribuição e Instalação Automática

O Browser Bridge v0.4.0 foi desenhado para operar como produto único e integrado, permitindo instalação e pareamento automático em máquinas virgens sem necessidade de DevVault ou toolchains pré-instaladas.

### 1. Chave Fixa e ID Determinístico Global
A extensão possui chave RSA-2048 pré-configurada e commitada no repositório.
- **Trade-off documentado**: A chave privada RSA fica pública no projeto open-source. Ela serve exclusivamente para conferir um **Extension ID globalmente estável** (`jdmlnlfgfkhlpfemlbokahlichlbefkc`) e permitir que o binário assine pacotes CRX3 válidos para políticas corporativas sem dependência de chaves secretas locais.

### 2. Pareamento Automático por Origin
- **/extension**: Aceita conexões WebSocket originadas de `chrome-extension://jdmlnlfgfkhlpfemlbokahlichlbefkc` **sem exigir token manual**. Caso a extensão do usuário ainda utilize um ID antigo de desenvolvimento, o token continua aceito com compatibilidade total de transição.
- **/agent**: Aceita conexões sem token para ferramentas locais de automação (CLI/MCP stdio). Upgrades WebSocket contendo qualquer cabeçalho `Origin` (como páginas web maliciosas) exigem obrigatoriamente token válido, bloqueando tentativas de hijacking por sites visitados.

### 3. Receita para Máquina Virgem (4 Passos)
1. **Baixe ou compile o binário**:
   ```bash
   go build -o browser-bridge .
   ```
2. **Instale a política no navegador** (Brave, Chrome, Edge ou Chromium):
   ```bash
   ./browser-bridge install browsers --browser brave
   ```
3. **Reinicie o navegador**: A extensão será instalada e habilitada automaticamente.
4. **Conecte seu assistente/agente**:
   Adicione o servidor MCP ao seu cliente favorito (Antigravity, Gemini Desktop, Claude Code, ZCode) apontando para o comando `browser-bridge mcp`. O pareamento ocorre de forma transparente.

### 4. Hospedagem Estática do Bundle em VPS (Nginx)
Para distribuir a extensão corporativamente através de um domínio HTTPS:
1. Gere o bundle assinado:
   ```bash
   ./browser-bridge update-host bundle --base-url https://meu-dominio.com/bb --out ./dist
   ```
2. Exemplo de bloco no Nginx:
   ```nginx
   server {
       server_name meu-dominio.com;
       listen 443 ssl http2;
       
       location /bb/ {
           alias /var/www/browser-bridge/dist/;
           types {
               application/x-chrome-extension crx;
               application/xml xml;
           }
           autoindex off;
       }
   }
   ```
3. Aponte o instalador para o seu VPS:
   ```bash
   ./browser-bridge install browsers --update-url https://meu-dominio.com/bb/update.xml
   ```

### 5. Segurança Explícita
- **Origin como Barreira Web**: O cabeçalho `Origin` é gerado e protegido pelo navegador contra spoofing por scripts de páginas web normais. Ele garante que páginas acessadas pelo usuário não possam enviar comandos para o daemon local sem possuir o token.
- **Modelo de Ameaça Local**: Malware executando na máquina do usuário local tem acesso ao mesmo nível de privilégio do usuário e pode ler arquivos ou executar binários; a barreira por Origin protege a fronteira Web ↔ Sistema Operacional.
- **Modo Restrito (`requireToken`)**: Usuários que desejam autenticação estrita em todas as conexões podem ativar `"requireToken": true` em `config.json`.
- **Rotas de Atualização Públicas**: O endpoint `/update` e o download do CRX são públicos por definição, condizente com software de código aberto.

---

### Configuração e Barreira de Aprovação (`config.json`)

O daemon lê o arquivo de configuração em `~/.browser-bridge/config.json`:

```json
{
  "port": 9223,
  "mode": "allow",
  "requireToken": false,
  "allowedExtensionIds": [
    "jdmlnlfgfkhlpfemlbokahlichlbefkc"
  ],
  "updateBaseUrl": "",
  "deniedDomains": [
    "malicious.com",
    "banco-bloqueado.com.br"
  ]
}
```

- **`requireToken`** (default `false`): Quando `true`, exige token mesmo para conexões de agentes sem cabeçalho `Origin`.
- **`allowedExtensionIds`**: Lista de IDs de extensões autorizados para pareamento automático por Origin (padrão: `["jdmlnlfgfkhlpfemlbokahlichlbefkc"]`).
- **`updateBaseUrl`**: URL base customizada para os manifestos de atualização (padrão: `http://127.0.0.1:{port}/update`).

- **`mode`**:
  - `"allow"` (padrão): Ferramentas executam diretamente sem interrupção.
  - `"ask"`: Ferramentas classificadas como **ação** (`browser_navigate`, `browser_act`, `browser_save`, `browser_eval`, e legadas como `click`, `type`, `press_key`, `scroll`, `evaluate`) seguram a execução por até 90s, registram aprovação pendente e emitem alerta no stderr. A aprovação é realizada via REST em `POST /api/approvals/{id} {"approve": true}`. Ferramentas de leitura continuam liberadas sem travas.
  - *Override por ambiente*: A variável `BROWSER_BRIDGE_MODE=ask` ou `BROWSER_BRIDGE_MODE=allow` sobrepõe a configuração.
- **`deniedDomains`**:
  - Lista de domínios restritos. Tentativas de navegação ou ação direcionadas a estes domínios são rejeitadas imediatamente, mesmo quando em modo `allow`.

### REST API e Painel Web Autenticados

Todas as rotas da API REST exigem autenticação obrigatória via cabeçalho `Authorization: Bearer <token>` ou parâmetro de query `?token=<token>`. Requisições sem token recebem HTTP `401 Unauthorized` e cabeçalhos abertos como `Access-Control-Allow-Origin: *` foram completamente removidos por segurança.

Para acessar o painel de gerenciamento de cache:
```text
http://127.0.0.1:9223/cache?token=<seu_token>
```
*(No popup da extensão, utilize a URL contendo o parâmetro `?token=` para login automático)*.

### Tabela de Ferramentas MCP v2

| Ferramenta v2 | Tipo | Descrição |
| --- | --- | --- |
| `browser_status` | Leitura | Diagnóstico da ponte: modo do daemon (primário/agente), conexão da extensão, porta e total de aprovações pendentes. |
| `browser_tab` | Misto | Gerencia abas do navegador (`op`: `list`, `current`, `new`, `close`, `activate`, `back`, `forward`, `reload`). `list` e `current` são leitura; demais são ação. |
| `browser_navigate` | Ação | Navega para uma URL `http://` ou `https://` validada e aguarda carregamento. |
| `browser_snapshot` | Leitura | Captura snapshot contextual com frames, elementos interativos numerados e texto visível clipped (salva no cache como `snapshot`). |
| `browser_act` | Ação | Executa lista de ações sequenciais na aba e retorna resultados com diff/snapshot opcional. |
| `browser_extract` | Leitura | Extrai dados estruturados ou tabelas da página em formato JSON puro. |
| `browser_screenshot` | Leitura | Captura print da tela em PNG/JPEG com suporte a Set-of-Mark (`som: true`), limite de largura (`maxWidth`) e captura da página inteira (`fullPage: true` via CDP). |
| `browser_save` | Ação | Salva a página como arquivo no disco (`html`, `pdf`, `screenshot`, `mhtml`) em `~/Downloads/browser-bridge` e retorna `{path, bytes, kind}` sem despejar conteúdo no chat. |
| `browser_fetch` | Ação | Realiza requisição HTTP no contexto/sessão da página (cookies incluídos) e grava em disco (`~/Downloads/browser-bridge`). Retorna metadados sem carregar conteúdo no chat. |
| `browser_viewport` | Ação | Controla a resolução da viewport da aba (emulação de dispositivo móvel/desktop ou reset). |
| `browser_eval` | Ação | Avalia expressão JavaScript com suporte a `await` e timeout estendido de 45s. |
| `browser_network` | Misto | Captura tráfego de rede via depurador (`start`, `get`, `clear`, `stop`). `get` é leitura; demais ações. |
| `browser_cache` | Leitura | Interface unificada de consulta ao cache persistente SQLite de 48h (`stats`, `get`, `query`). |

*(As 17 ferramentas legadas originais como `browser_get_content`, `browser_click`, `browser_type`, `browser_get_api_data` etc. continuam registradas com paridade total para suporte incondicional a skills legadas).*


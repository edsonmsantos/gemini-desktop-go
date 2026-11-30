# AGENTS.md — browser-bridge

Instruções para agentes de IA usando a ponte MCP `browser_*`. Leia antes de operar.

## A Máxima do Projeto e Doutrina das 3 Zonas

> **"Parecer humano controlando o site PARA O SITE."**

A exigência de forma humana NÃO é impeditiva: o que o site não percebe, pode — e deve — ser feito do jeito mais eficiente:
1. **Zona INVISÍVEL ao site**: leitura por injeção no DOM, extração de texto, snapshot, upload de arquivos via CDP (`DOM.setFileInputFiles`) e preenchimento de dados operam com eficiência máxima (zero tokens desperdiçados com simulação desnecessária).
2. **Zona OBSERVÁVEL pelo site**: eventos de input (clique, digitação, rolagem, foco, arrasto) são **trusted com cadência humana por padrão** (eventos reais `isTrusted: true` via CDP com atrasos lognormais, pausas de mira e jitter). O caminho sintético é utilizado automaticamente como fallback apenas se o depurador estiver bloqueado pelo usuário.
3. **Faixa de depuração do navegador**: visível apenas para o usuário na barra superior da janela — perfeitamente aceitável e transparente.

### Regra prática de operação
- Ações observáveis são **trusted com cadência humana por padrão**; utilize `humanize: false` (por step ou lote) para modo rápido quando o site não possuir proteções anti-bot.
- Utilize `watch` (`browser_watch` ou `act {op: "watch"}`) para sistemas lentos ou corporativos (ex.: SIGO 30–45s: aguarde até 60–90s por `{gone: "Buscando Indivíduos"}` antes de concluir não-consta).

## O que você tem

Tools `browser_*` controlam o **navegador real do usuário** (Brave/Chromium) — a aba
ativa dele, com os logins dele. Isso é privilégio: cada clique é como se o usuário
tivesse clicado. Opere com parcimônia e transparência.

## Ordem de operação

1. **`browser_status` primeiro** — se disser "NÃO conectada", pare e instrua o usuário:
   abrir o navegador, conferir token nas opções da extensão. Não tente "resolver" sozinho.
2. **`browser_active_tab` / `browser_list_tabs`** para encontrar a aba alvo.
3. **`browser_select_tab` sempre que for trabalhar vários comandos numa mesma aba.**
   A "aba ativa" segue o usuário em tempo real: se ele trocar de aba no meio da sua
   tarefa, seus comandos iriam para o lugar errado. Com a aba pinada, isso não acontece.
   (Se um comando retornar frames de outra página, foi isso que aconteceu — pinte a aba
   e repita.)
4. **Sites com iframe** (menu num documento e conteúdo em outro — comum em sistemas
   legados): o texto do documento principal vem curto/só menus. Repita com
   `frame:"all"` para ver tudo, ou `frame:"trecho-da-url"` para mirar um frame
   (ex.: `"bo_consultado"`). Se o `click`/`type` falhar com "frame ambíguo", refine o filtro.

## Fluxo da Arquitetura v2 (snapshot ➔ act ➔ extract)
O fluxo moderno opera via `snapshot` (coleta multi-frame com refs alfanuméricas estáveis), `act` (lote de passos com auto-espera) e `extract` (extração estruturada).
As refs são registradas na extensão e expiram automaticamente a cada navegação da aba (`onCommitted`).
O comando `act` interrompe o lote imediatamente no primeiro erro ou elemento ausente (`notFound`), retornando o índice exato da falha e o diff/snapshot resultante.

## Economia máxima de tokens e eficiência

1. **`browser_get_interactives` para decidir cliques e digitação**:
   - Em vez de ler todo o texto ou HTML da página (15k–40k tokens), use `browser_get_interactives`.
   - Ele retorna apenas os elementos acionáveis na viewport visível (`button`, `input`, links, `cursor: pointer`, modais) com IDs numéricos enxutos `[1]`, `[2]`, `[3]`.
   - Consome ~300 tokens e permite disparar diretamente `browser_click(targetId: 1)` ou `browser_type(targetId: 2, textValue: "...")`.

2. **Web com ícones sem texto / layouts hostis: use `browser_som_screenshot` (Set-of-Mark)**:
   - Em páginas onde botões são vetores SVG sem texto acessível, use `browser_som_screenshot`.
   - Ele sobrepõe marcadores visuais `[1]`, `[2]`, `[3]` sobre os elementos, captura a imagem e remove os marcadores do DOM em menos de 50ms (furtividade total).
   - Identifique visualmente o marcador e clique diretamente com `browser_click(targetId: N)`.

3. **Dados estruturados: prefira `browser_get_api_data` à raspagem de DOM**:
   - Sites modernos (React, Vue, tabelas dinâmicas, buscas) fazem requisições de backend que devolvem JSON puro.
   - Chame `browser_get_api_data` para obter o payload limpo da API (telemetria e trackers são filtrados automaticamente).
   - Elimina erros de parsing de seletores CSS e economiza até 95% de tokens.

4. **Cache persistente de 48h em disco + SQLite (`browser_get_cached` e `browser_cache_stats`)**:
   - Tudo o que o `browser-bridge` obtém (textos, árvores de elementos, respostas de API e capturas de tela) é automaticamente indexado num banco SQLite local com TTL de 48h e salvo no disco.
   - **Economia e Auditoria**: Se você precisar reprocessar dados de uma página já visitada ou analisar um print anterior, chame `browser_get_cached` em vez de navegar novamente até o site.
   - **Recuperação de imagens sob demanda**: Chame `browser_get_cached(id: N, includeImage: true)` para resgatar imagens ou screenshots do disco em base64 sem sobrecarregar a rede ou gerar novos acessos.
   - **Diagnóstico**: Use `browser_cache_stats` para verificar total de entradas ativas, espaço em disco e distribuição por tipo de conteúdo.
   - **Furtividade total**: O cache reside 100% no daemon local Node.js (`~/.browser-bridge/cache.db` e `storage/`), sem salvar nada no storage do navegador nem deixar vestígios no DOM da aplicação.

## Protocolo obrigatório de fallback (Nova Arquitetura ➔ Mecanismo Antigo)

Se um site tiver layout atípico, elementos não mapeados ou se a nova arquitetura falhar, **NUNCA desista ou interrompa a tarefa**: execute imediatamente o mecanismo clássico de fallback:

| Nova Arquitetura (Tentar primeiro - mais econômica) | Quando ocorre a falha | Mecanismo Antigo (Fallback Obrigatório) |
| --- | --- | --- |
| `browser_get_api_data` | Site é estático (SSR) ou não chamou API JSON | Use `browser_get_content` (leitura textual clássica) ou `browser_get_html` |
| `browser_get_interactives` | Elemento alvo não apareceu na lista da viewport | Use `browser_get_content` ou `browser_evaluate` com seletor |
| `browser_click(targetId: N)` | Elemento mudou ou targetId não encontrado | Use `browser_click(selector: "...")` ou `browser_click(text: "...")` |
| `browser_type(targetId: N)` | Campo não aceitou foco por ID | Use `browser_type(selector: "...")` |
| `browser_som_screenshot` | Marcadores não legíveis ou layout quebrou | Use `browser_screenshot` tradicional |

## Etiqueta de navegação (sistemas lentos, ex.: governamentais)

- **1 clique → esperar → ler.** Nunca repita o clique porque "demorou": sistemas
  legacy atualizam sem feedback e o segundo clique executa duas vezes a ação.
- Espere com `sleep` externo (5–15s) ou `browser_wait_for` (texto/seletor esperado).
- **Nunca faça loop de espera longo dentro de `browser_evaluate`** — o tool call tem
  timeout de ~30s e o loop morre sem retorno (já aconteceu na prática). Polling interno
  só com orçamento ≤15s.
- Links `javascript:` em menus exigem `.click()` nativo (dispara o href); clique
  sintetizado via `dispatchEvent` não navega. `browser_click` já usa a sequência certa;
  via `evaluate`, use `el.click()`.
- Antes de interagir com um formulário, **mapeie os campos** (`browser_evaluate`
  listando `input/select/button` com name/id) — evita digitar no campo errado.

## Ações que exigem instrução explícita do usuário

Nunca faça por conta própria: logout/"Sair", login (nem preencher credenciais),
enviar/excluir/aprovar formulários, comprar/gastar créditos, responder mensagens.
Leitura e navegação são livres.

## Modais e diálogos

Sistemas legados abrem modais de confirmação (ex.: "digite a matrícula ou deixe vazio").
Eles ficam no **mesmo frame** — leia o texto do frame após a ação e trate o modal
(`click` no botão certo, ex.: "Enviar"/"Cancelar") antes de continuar.

## Screenshots

`browser_screenshot` captura a área **visível** da aba alvo: a janela precisa estar
aberta (não minimizada) e a aba ser a ativa da janela. PNGs grandes chegam como
artefato no cliente — tudo bem, o agente consegue ler. Com `fullPage: true`, captura a página inteira além da viewport via CDP (incompatível com SoM).

## Chrome e Downloads com Sessão (BB5)

- **`browser_fetch`**: downloads com sessão da página (cookies inclusos); prefira same-origin (navegue à página alvo antes) para evitar bloqueios de CORS.
- **`browser_tab` (`back`/`reload`)**: use `op: "back"` ou `op: "reload"` pós-modal para restaurar ou recuperar o estado de navegação com auto-espera.
- **`browser_viewport`**: ajuste dimensões ou emule mobile (`mobile: true`) para testar layouts responsivos; use `reset: true` para restaurar.

## Input REALISTA em nível de SO (`scripts/input_real.py`)

Quando o input SINTÉTICO do bridge (`browser_click`/`browser_type`/`evaluate`) não é
aceito pela UI — modais que filtram eventos `isTrusted: false`, editores ricos, botões
de confirmação do Reddit — use input REAL de sistema. `scripts/input_real.py`
(X11: pynput + xdotool; recusa Wayland; pynput no venv `~/.venvs/global-ai`):

```bash
~/.venvs/global-ai/bin/python scripts/input_real.py pos
~/.venvs/global-ai/bin/python scripts/input_real.py move X Y [--dur 0.5]
~/.venvs/global-ai/bin/python scripts/input_real.py click [X Y] [--clicks 3]
~/.venvs/global-ai/bin/python scripts/input_real.py type "texto" [--wpm 45] [--typos 0.012]
~/.venvs/global-ai/bin/python scripts/input_real.py key enter|tab|backspace
~/.venvs/global-ai/bin/python scripts/input_real.py scroll 0 4   # dy+ = roda p/ baixo
```

Realismo: trajetória de Bézier c/ tremor e overshoot ocasional, cadência lognormal
de digitação (45 wpm ≈ 272ms/char medido), typos ocasionais corrigidos, pausas de
pontuação. Chars fora do keymap (ã é í —) vão por **colagem de 1 char** (clipboard
salvo e restaurado) — remaps core não chegam no Chromium (só XKB). Saída sempre
JSON. **Esc aborta** qualquer ação em andamento.

### Configuração por máquina (uma vez — `check` diagnostica tudo)

```bash
sudo apt install -y xdotool xclip
~/.local/bin/uv pip install --python ~/.venvs/global-ai/bin/python pynput
~/.venvs/global-ai/bin/python scripts/input_real.py check
# → {"ok": true, "pronto": true, "itens": {...}}  — se "pronto": false, o itens diz o que falta
```

A máquina precisa de sessão **X11** (`check` marca sessao_x11; em Wayland a tool
recusa — backend ydotool planejado). O venv `~/.venvs/global-ai` não é versionado:
recriar por máquina antes do `pip install` do pynput.

Receita de integração bridge → input real (calibração em 1 passo):
1. `evaluate`: instalar `window.__mm` listener de `mousemove` na página alvo;
2. `input_real.py move PONTO_QUALQUER_SOBRE_A_JANELA` → ler `__mm` → offset tela↔client;
3. `evaluate`: `getBoundingClientRect()` do elemento → client + offset = coords de tela;
4. `input_real.py click X Y` → evento chega com `isTrusted: true`.

Regras de segurança:
- **O mouse/teclado físico é sequestrado** durante a execução — avise o usuário antes
  de sequências longas e mantenha-as curtas.
- Ativar a janela alvo antes (`xdotool windowactivate`) e conferir com
  `xdotool getactivewindow getwindowname`; se o foco mudar no meio, tudo erra o alvo.
- Posicionar o cursor **dentro da janela alvo** antes de `scroll`/`key` — o input vai
  para o que está sob o cursor/focado (rodar wheel fora = roda outro app).
- Validado 09/11: modal de flair do r/slavelabour (que ignora cliques sintéticos)
  confirmado com clique real; digitação PT-BR 100% exata no campo.

## Privacidade

O conteúdo das páginas é do usuário e pode ser sensível (sistemas policiais, saúde,
jurídico). **Nunca envie conteúdo de página para serviços externos** (busca na web,
APIs remotas, colas). A análise é local, no contexto da conversa.

## Exemplo de skill de domínio

Veja `~/.agents/skills/sigo-pcms/SKILL.md` (SIGO — Polícia Civil de MS) como modelo de
como empacotar conhecimento específico de um sistema sobre estas regras gerais.

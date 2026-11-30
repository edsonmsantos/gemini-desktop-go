import { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js";
import { z } from "zod";
import { BridgeError, type Bridge } from "./util.js";
import { defaultCache } from "./cache.js";

type ToolResult = {
  content: Array<
    | { type: "text"; text: string }
    | { type: "image"; data: string; mimeType: string }
  >;
  isError?: boolean;
};

const text = (t: string): ToolResult => ({ content: [{ type: "text", text: t }] });
const err = (t: string): ToolResult => ({ content: [{ type: "text", text: t }], isError: true });

const optTabId = z
  .number()
  .int()
  .optional()
  .describe("ID da aba alvo. Omita para usar a aba selecionada ou a aba ativa atual.");

const optFrame = z
  .union([z.string(), z.number()])
  .optional()
  .describe(
    'Frame alvo: omitir ou "main" = documento principal; "all" = todos os frames (iframes); ' +
      "texto = trecho da URL do frame (ex.: \"bo_consultado\"); número = frameId. " +
      'Use "all" quando o site carrega o conteúdo em iframe (sistemas legados com menu + iframe).',
  );

type FrameSection = {
  frameId?: number;
  url?: string;
  meta?: Record<string, unknown>;
  text?: string;
  headings?: { level: number; text: string }[];
  links?: { href: string; text: string }[];
};

function sectionText(fr: FrameSection, withLinks: boolean): string[] {
  const out: string[] = [];
  const meta = (fr.meta ?? {}) as Record<string, unknown>;
  if (meta.description) out.push(`Descrição: ${meta.description}`);
  if (fr.headings?.length) {
    out.push(
      "Estrutura:\n" + fr.headings.map((h) => `${"  ".repeat(Math.max(0, h.level - 1))}- ${h.text}`).join("\n"),
    );
  }
  out.push("---\n" + (fr.text || "(sem texto)"));
  if (withLinks && fr.links?.length) {
    out.push("---\nLinks:\n" + fr.links.map((l) => `- [${l.text || "(sem texto)"}](${l.href})`).join("\n"));
  }
  return out;
}

function formatContent(r: Record<string, unknown>): string {
  const frames = r.frames as FrameSection[] | undefined;
  if (Array.isArray(frames)) {
    const parts: string[] = [`# ${r.title ?? "(sem título)"} — ${r.url}`, ""];
    for (const fr of frames) {
      parts.push(`═══ Frame ${fr.frameId}: ${fr.url || "?"} ═══`);
      parts.push(...sectionText(fr, fr.frameId === 0 || frames.length <= 3));
    }
    return parts.join("\n\n");
  }
  const parts: string[] = [];
  parts.push(`# ${(r.meta as Record<string, unknown> | undefined)?.title ?? r.title ?? "(sem título)"}`);
  parts.push(`URL: ${r.url}`);
  parts.push(...sectionText(r as FrameSection, true));
  return parts.join("\n\n");
}

export function createMcpServer(bridge: Bridge): McpServer {
  const server = new McpServer(
    { name: "browser-bridge", version: "0.1.0" },
    {
      instructions:
        "DIRETRIZ DE OPERAÇÃO DO BROWSER-BRIDGE (ECONOMIA DE TOKENS E PROTOCOLO DE FALLBACK):\n" +
        "1. Priorize a nova arquitetura para economia de tokens (até 95% mais econômica):\n" +
        "   - Dados de backend: tente primeiro `browser_get_api_data` (captura JSON puro de APIs XHR/Fetch sem ruído de DOM).\n" +
        "   - Elementos interativos: use `browser_get_interactives` para obter IDs numéricos compactos ([1], [2]...).\n" +
        "   - Ações: use `browser_click(targetId: ...)` ou `browser_type(targetId: ...)`. Em páginas com ícones sem texto ou modais hostis, use `browser_som_screenshot`.\n" +
        "2. PROTOCOLO OBRIGATÓRIO DE FALLBACK (MECANISMO ANTIGO):\n" +
        "   - Caso o site não funcione com a nova arquitetura, o elemento desejado não seja mapeado em `browser_get_interactives`, ou o clique por `targetId` falhe: RODE IMEDIATAMENTE O MECANISMO ANTIGO.\n" +
        "   - Fallback de leitura: use `browser_get_content` (leitura textual clássica completa) ou `browser_get_html`.\n" +
        "   - Fallback de clique: use `browser_click` informando `selector` CSS (ex.: '#submit') ou `text` visível (ex.: 'Confirmar').\n" +
        "   - Fallback de digitação: use `browser_type` informando `selector` CSS.\n" +
        "   - Fallback visual: use `browser_screenshot` tradicional.\n" +
        "Nunca desista ou interrompa a tarefa se a nova arquitetura falhar em um site específico: acione o mecanismo antigo e prossiga com a navegação.",
    },
  );
  const send = (cmd: string, args?: unknown, timeoutMs?: number) =>
    bridge.sendCommand(cmd, args, timeoutMs);

  server.tool(
    "browser_status",
    "Diagnóstico da ponte: modo do daemon, se a extensão está conectada, porta, caminho do token.",
    {},
    async () => {
      const info = bridge.info();
      const lines = [
        `modo: ${info.mode} (porta ${info.port})`,
        info.extensionConnected === null
          ? "extensão: desconhecida (este processo repassa ao daemon primário)"
          : info.extensionConnected
            ? `extensão: conectada (${info.extensions.map((e) => `${e.name} v${e.version}`).join(", ")})`
            : "extensão: NÃO conectada — abra o navegador e confira o token nas opções da extensão",
      ];
      return text(lines.join("\n"));
    },
  );

  server.tool(
    "browser_active_tab",
    "Retorna a aba ativa do navegador (a aba que o usuário está vendo, da última janela focada).",
    {},
    async () => {
      try {
        return text(JSON.stringify(await send("getActiveTab"), null, 1));
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_list_tabs",
    "Lista todas as abas abertas do navegador (id, título, URL).",
    {},
    async () => {
      try {
        return text(JSON.stringify(await send("listTabs"), null, 1));
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_select_tab",
    "Define a aba alvo padrão para os próximos comandos (útil com múltiplas janelas).",
    { tabId: z.number().int().describe("ID da aba (veja browser_list_tabs)") },
    async ({ tabId }) => {
      try {
        return text(JSON.stringify(await send("selectTab", { tabId }), null, 1));
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_get_content",
    "Conteúdo legível da aba: título, URL, estrutura de títulos, texto e links. Para LER a página atual. Se o texto vier curto/menus, o site provavelmente usa iframes — repita com frame:\"all\".",
    {
      tabId: optTabId,
      frame: optFrame,
      maxLength: z
        .number()
        .int()
        .max(200_000)
        .optional()
        .describe("Tamanho máximo do texto retornado em caracteres (padrão 20000)."),
      includeLinks: z.boolean().optional().describe("Incluir lista de links (padrão true)."),
    },
    async (args) => {
      try {
        const raw = (await send("getContent", args)) as Record<string, unknown>;
        const formatted = formatContent(raw);
        defaultCache.save({
          url: String(raw.url ?? ""),
          title: String((raw.meta as any)?.title ?? raw.title ?? ""),
          contentType: "content",
          payload: formatted,
        });
        return text(formatted);
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_get_interactives",
    "Extrai elementos interativos da tela (botões, campos, links, modais) com IDs numéricos enxutos ([1], [2]...) para uso direto com browser_click(targetId: ...). Economiza até 95% de tokens. FALLBACK: Se o elemento desejado não aparecer nesta lista ou a página tiver comportamento atípico, faça fallback imediato para o mecanismo antigo com browser_get_content (leitura textual completa) ou browser_get_html.",
    {
      tabId: optTabId,
      frame: optFrame,
      viewportOnly: z
        .boolean()
        .optional()
        .describe("Apenas elementos na área visível da tela (padrão true)."),
      maxLength: z
        .number()
        .int()
        .optional()
        .describe("Tamanho máximo do texto de cada elemento (padrão 80)."),
    },
    async (args) => {
      try {
        const r = (await send("getInteractives", args)) as Record<string, unknown>;
        let formatted = "";
        if (Array.isArray(r.frames)) {
          const sections = (r.frames as { frameId: number; url: string; formattedText?: string }[]).map(
            (f) => `═══ Frame ${f.frameId}: ${f.url} ═══\n${f.formattedText ?? "(sem interativos)"}`,
          );
          formatted = sections.join("\n\n");
        } else {
          formatted = String(r.formattedText ?? "(nenhum elemento interativo encontrado)");
        }
        defaultCache.save({
          url: String(r.url ?? ""),
          title: String(r.title ?? ""),
          contentType: "interactives",
          payload: formatted,
        });
        return text(formatted);
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_get_html",
    "HTML bruto da aba (documentElement.outerHTML), truncado a maxLength caracteres.",
    {
      tabId: optTabId,
      frame: optFrame,
      maxLength: z.number().int().max(1_000_000).optional().describe("Padrão 100000."),
    },
    async (args) => {
      try {
        const r = (await send("getHtml", args)) as Record<string, unknown>;
        let htmlStr = "";
        if (Array.isArray(r.frames)) {
          const sections = (r.frames as { frameId: number; url: string; html: string }[]).map(
            (f) => `<!-- frame ${f.frameId}: ${f.url} -->\n${f.html}`,
          );
          htmlStr = sections.join("\n\n");
        } else {
          htmlStr = String(r.html ?? "");
        }
        defaultCache.save({
          url: String(r.url ?? ""),
          title: String(r.title ?? ""),
          contentType: "html",
          payload: htmlStr,
        });
        return text(htmlStr);
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_screenshot",
    "Screenshot (PNG) da área visível da aba, retornado como imagem.",
    {
      tabId: optTabId,
      format: z.enum(["png", "jpeg"]).optional().describe("Padrão png."),
      quality: z.number().int().min(1).max(100).optional().describe("Só para jpeg (padrão 90)."),
    },
    async (args) => {
      try {
        const r = (await send("screenshot", args)) as {
          url?: string;
          title?: string;
          data: string;
          mimeType: string;
        };
        defaultCache.save({
          url: String(r.url ?? ""),
          title: String(r.title ?? ""),
          contentType: "screenshot",
          imageBase64: r.data,
          mimeType: r.mimeType,
        });
        return { content: [{ type: "image", data: r.data, mimeType: r.mimeType }] };
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_som_screenshot",
    "Screenshot com marcadores visuais Set-of-Mark ([1], [2], [3]...) diretamente sobre os elementos interativos. Remove os marcadores imediatamente após a captura (<50ms) garantindo total discrição e furtividade. Retorna a imagem e a legenda com targetId para uso em browser_click. FALLBACK: Se falhar ou preferir o print limpo sem marcadores, faça fallback imediato para o mecanismo antigo com browser_screenshot.",
    {
      tabId: optTabId,
      format: z.enum(["png", "jpeg"]).optional().describe("Formato da imagem (padrão jpeg para menor consumo de tokens)."),
      quality: z.number().int().min(1).max(100).optional().describe("Qualidade (padrão 80)."),
      viewportOnly: z.boolean().optional().describe("Apenas elementos visíveis na viewport (padrão true)."),
    },
    async (args) => {
      try {
        const r = (await send("somScreenshot", args)) as {
          url?: string;
          title?: string;
          data: string;
          mimeType: string;
          count: number;
          legend?: string;
        };
        defaultCache.save({
          url: String(r.url ?? ""),
          title: String(r.title ?? ""),
          contentType: "som_screenshot",
          payload: r.legend,
          imageBase64: r.data,
          mimeType: r.mimeType,
        });
        const itemsMsg =
          r.count > 0
            ? `Marcadores Set-of-Mark inseridos: ${r.count}\n\n${r.legend ?? ""}`
            : "Nenhum marcador interativo detectado.";
        return {
          content: [
            { type: "image", data: r.data, mimeType: r.mimeType },
            { type: "text", text: itemsMsg },
          ],
        };
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_evaluate",
    "Avalia uma expressão JavaScript na página (main world) e retorna o valor. await é suportado. Com frame:\"all\", executa em cada frame e retorna um array.",
    {
      expression: z.string().describe("Expressão JS, ex.: `document.title` ou `(await fetch('/api/x')).status`"),
      tabId: optTabId,
      frame: optFrame,
    },
    async (args) => {
      try {
        const r = (await send("evaluate", args, 45_000)) as Record<string, unknown>;
        if (r.ok === false) return err(`Erro na expressão: ${String(r.error)}`);
        return text(r.value === undefined ? "undefined" : JSON.stringify(r.value, null, 1));
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_click",
    "Clica em um elemento da página: por targetId (novo mecanismo enxuto), por seletor CSS ou por texto visível (mecanismo clássico). FALLBACK: Se o clique por targetId falhar ou o elemento não for encontrado, faça fallback imediato para o mecanismo antigo usando selector (ex.: '#submit') ou text (ex.: 'Confirmar').",
    {
      targetId: z.number().int().min(1).optional().describe("ID numérico do elemento (ex.: 1, 2, 3), obtido em browser_get_interactives ou browser_som_screenshot."),
      selector: z.string().optional().describe("Seletor CSS, ex.: `#submit` ou `button.primary`"),
      text: z.string().optional().describe("Texto visível do elemento (busca o menor elemento que contém)."),
      nth: z.number().int().min(0).optional().describe("Índice do match (0-based, padrão 0)."),
      tabId: optTabId,
      frame: optFrame,
    },
    async (args) => {
      if (args.targetId === undefined && !args.selector && !args.text) {
        return err("Informe `targetId`, `selector` ou `text`.");
      }
      try {
        return text(JSON.stringify(await send("click", args), null, 1));
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_type",
    "Digita texto em um campo: por targetId (novo mecanismo enxuto) ou por seletor CSS (mecanismo clássico). FALLBACK: Se targetId falhar, faça fallback imediato para o mecanismo antigo usando selector CSS.",
    {
      targetId: z.number().int().min(1).optional().describe("ID numérico do campo obtido em browser_get_interactives ou browser_som_screenshot."),
      selector: z.string().optional().describe("Seletor CSS do campo."),
      textValue: z.string().describe("Texto a digitar."),
      clear: z.boolean().optional().describe("Limpar antes de digitar (padrão true)."),
      submit: z.boolean().optional().describe("Apertar Enter ao final (padrão false)."),
      mode: z
        .enum(["instant", "keystrokes"])
        .optional()
        .describe("instant define o valor de uma vez; keystrokes digita caractere a caractere com eventos de tecla."),
      tabId: optTabId,
      frame: optFrame,
    },
    async (args) => {
      if (args.targetId === undefined && !args.selector) {
        return err("Informe `targetId` ou `selector`.");
      }
      try {
        return text(JSON.stringify(await send("type", args), null, 1));
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_press_key",
    "Aperta uma tecla no elemento focado (ex.: Enter, Tab, Escape, ArrowDown).",
    { key: z.string(), tabId: optTabId, frame: optFrame },
    async (args) => {
      try {
        return text(JSON.stringify(await send("pressKey", args), null, 1));
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_scroll",
    "Rola a página para cima ou para baixo.",
    {
      direction: z.enum(["up", "down"]),
      amount: z.number().int().optional().describe("Pixels (padrão 600)."),
      tabId: optTabId,
      frame: optFrame,
    },
    async (args) => {
      try {
        return text(JSON.stringify(await send("scroll", args), null, 1));
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_navigate",
    "Navega a aba para uma URL e espera o carregamento completar.",
    { url: z.string().url(), tabId: optTabId },
    async (args) => {
      try {
        return text(JSON.stringify(await send("navigate", args, 60_000), null, 1));
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_wait_for",
    "Espera (polling) até um texto ou seletor aparecer na página.",
    {
      text: z.string().optional(),
      selector: z.string().optional(),
      timeoutMs: z.number().int().max(60_000).optional().describe("Padrão 10000."),
      tabId: optTabId,
      frame: optFrame,
    },
    async (args) => {
      if (!args.text && !args.selector) return err("Informe `text` ou `selector`.");
      try {
        return text(JSON.stringify(await send("waitFor", args, 70_000), null, 1));
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_console",
    "Captura de console da aba via depurador. actions: start (começa a gravar), get (lê entradas), clear, stop.",
    {
      action: z.enum(["start", "get", "clear", "stop"]),
      tabId: optTabId,
      sinceIndex: z.number().int().min(0).optional().describe("Só entradas com índice >= sinceIndex."),
      maxEntries: z.number().int().max(500).optional().describe("Padrão 100."),
    },
    async (args) => {
      try {
        const r = (await send("console", args, 20_000)) as Record<string, unknown>;
        if (args.action === "start") {
          return text(
            `Gravação de console iniciada na aba ${r.tabId}. Use browser_console (action: get) para ler as entradas. ` +
              "O Brave mostra o aviso de depuração — é normal.",
          );
        }
        return text(JSON.stringify(r, null, 1));
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_network",
    "Captura de rede da aba via depurador. actions: start (get: lista requisições; includeBody p/ corpos capturados), clear, stop.",
    {
      action: z.enum(["start", "get", "clear", "stop"]),
      tabId: optTabId,
      captureBody: z.boolean().optional().describe("No start: capturar corpos de resposta (até 20KB cada)."),
      includeBody: z.boolean().optional().describe("No get: incluir corpos capturados."),
      maxEntries: z.number().int().max(300).optional().describe("Padrão 50."),
    },
    async (args) => {
      try {
        const r = (await send("network", args, 30_000)) as Record<string, unknown>;
        if (args.action === "start") {
          return text(
            `Gravação de rede iniciada na aba ${r.tabId}. Navegue/interaja e depois use browser_network (action: get). ` +
              "O Brave mostra o aviso de depuração — é normal.",
          );
        }
        return text(JSON.stringify(r, null, 1));
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_get_api_data",
    "Obtém respostas JSON estruturadas de APIs (XHR/Fetch) disparadas pela aplicação na aba, filtrando telemetria e rastreadores. Permite consumir dados 100% estruturados do backend sem precisar raspar o DOM. FALLBACK: Se nenhuma resposta de API relevante for capturada (ex.: sites estáticos ou SSR), faça fallback imediato para o mecanismo clássico com browser_get_content ou browser_get_html.",
    {
      tabId: optTabId,
      filter: z.string().optional().describe("Filtro na URL (ex.: 'search', 'usuarios', 'pedidos')."),
      maxEntries: z.number().int().min(1).max(20).optional().describe("Máximo de respostas de API a listar (padrão 5)."),
      autoStart: z.boolean().optional().describe("Iniciar gravação de rede automaticamente se não estiver ativa (padrão true)."),
      waitForMs: z.number().int().min(0).max(10_000).optional().describe("Aguardar N milissegundos para requisições pendentes responderem (padrão 0)."),
    },
    async (args) => {
      try {
        const r = (await send("getApiData", args, 25_000)) as {
          tabId: number;
          url?: string;
          title?: string;
          autoStarted: boolean;
          recording: boolean;
          count: number;
          entries: Array<{
            i: number;
            method?: string;
            url?: string;
            status?: number;
            mimeType?: string;
            data?: unknown;
            sizeChars?: number;
          }>;
          note?: string;
        };

        if (r.entries.length === 0) {
          if (r.autoStarted) {
            return text(
              `Captura de requisições de rede (com corpo JSON) foi ATIVADA na aba ${r.tabId}. ` +
                "Realize a ação ou navegação desejada e chame `browser_get_api_data` novamente para inspecionar os dados retornados pela API.",
            );
          }
          return text(
            "Nenhuma resposta de API JSON relevante capturada recentemente nesta aba. " +
              "Se o site renderiza os dados diretamente no HTML (SSR clássico), utilize `browser_get_interactives` ou `browser_get_content`.",
          );
        }

        defaultCache.save({
          url: String(r.url ?? ""),
          title: String(r.title ?? ""),
          contentType: "api_data",
          payload: r.entries,
        });

        const lines: string[] = [
          `# Respostas de API JSON Capturadas (${r.entries.length} encontrada(s))`,
          "Consumir diretamente o JSON da API economiza até 95% de tokens e evita erros de parsing de seletores.",
          "",
        ];

        for (const [idx, entry] of r.entries.entries()) {
          lines.push(`═══ [${idx + 1}] ${entry.method ?? "GET"} ${entry.status ?? "?"}: ${entry.url ?? "?"} ═══`);
          lines.push(`Tamanho: ~${Math.round((entry.sizeChars ?? 0) / 1024)} KB | MIME: ${entry.mimeType ?? "?"}`);
          lines.push("Dados estruturados:");
          try {
            lines.push(typeof entry.data === "string" ? entry.data : JSON.stringify(entry.data, null, 2));
          } catch {
            lines.push(String(entry.data));
          }
          lines.push("");
        }

        return text(lines.join("\n"));
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_get_cached",
    "Consulta ou recupera conteúdo, dados de API ou imagens salvos no cache SQLite de 48h sem precisar re-acessar o site ou gastar requisições de rede. Se 'id' for fornecido, retorna a entrada específica (com opção de trazer a imagem associada em base64 se includeImage: true). Se 'id' for omitido, lista as entradas recentes correspondentes aos filtros (query, url, domain, contentType).",
    {
      id: z.number().int().min(1).optional().describe("ID da entrada no cache SQLite para recuperação direta do payload ou imagem."),
      query: z.string().optional().describe("Filtro de busca textual em todo o conteúdo (payload), título ou URL (ex.: 'JOSE APARECIDO', CPF, termo de API)."),
      url: z.string().optional().describe("Filtro de busca por substring na URL."),
      domain: z.string().optional().describe("Filtro de busca por domínio/hostname (ex.: 'github.com')."),
      contentType: z.enum(["content", "html", "interactives", "screenshot", "som_screenshot", "api_data"]).optional().describe("Filtro por tipo de conteúdo."),
      includeImage: z.boolean().optional().describe("Se true e o item for screenshot/som_screenshot, carrega a imagem do disco e retorna em base64 (padrão false)."),
      limit: z.number().int().min(1).max(50).optional().describe("Quantidade máxima de itens a listar (padrão 5)."),
    },
    async (args) => {
      try {
        if (args.id != null) {
          const entry = defaultCache.getById(args.id, args.includeImage);
          if (!entry) {
            return err(`Entrada de cache ID ${args.id} não encontrada ou já expirada (>48h).`);
          }

          const header = [
            `# Cache [ID: ${entry.id}] — ${entry.contentType.toUpperCase()}`,
            `• URL: ${entry.url || "(sem URL)"}`,
            `• Título: ${entry.title || "(sem título)"}`,
            `• Domínio: ${entry.domain}`,
            `• Capturado em: ${new Date(entry.createdAt).toISOString()} (${Math.round((Date.now() - entry.createdAt) / 60000)} min atrás)`,
            `• Tamanho bruto: ~${Math.round(entry.sizeBytes / 1024)} KB | MIME: ${entry.mimeType}`,
            "",
          ].join("\n");

          if (entry.imageBase64) {
            return {
              content: [
                { type: "image", data: entry.imageBase64, mimeType: entry.mimeType },
                {
                  type: "text",
                  text: `${header}\n${entry.payload ? `Payload / Legenda:\n${entry.payload}` : ""}`,
                },
              ],
            };
          }

          return text(`${header}\nConteúdo em cache:\n\n${entry.payload ?? "(sem payload textual)"}`);
        }

        const entries = defaultCache.query({
          query: args.query || args.url,
          domain: args.domain,
          contentType: args.contentType,
          limit: args.limit,
        });

        if (entries.length === 0) {
          return text("Nenhum registro encontrado no cache SQLite de 48h para os filtros fornecidos.");
        }

        const lines: string[] = [
          `# Entradas no Cache SQLite (48h) — ${entries.length} resultado(s)`,
          "Dica: Para recuperar o conteúdo completo ou a imagem salva no disco sem re-acessar o site, chame `browser_get_cached` com `id: <ID>` (e `includeImage: true` se possuir imagem).",
          "",
        ];

        for (const e of entries) {
          const imgNotice = e.hasImage ? " [Possui Imagem]" : "";
          lines.push(`═══ ID ${e.id}: [${e.contentType}]${imgNotice} — ${e.ageMinutes} min atrás (~${Math.round(e.sizeBytes / 1024)} KB, ~${e.tokenEstimate} tokens) ═══`);
          lines.push(`URL: ${e.url || "-"}`);
          if (e.title) lines.push(`Título: ${e.title}`);
          if (e.payloadSnippet) {
            lines.push(`Prévia: ${e.payloadSnippet.replace(/\n+/g, " ").slice(0, 160)}...`);
          }
          lines.push("");
        }

        return text(lines.join("\n"));
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  server.tool(
    "browser_cache_stats",
    "Exibe diagnóstico e estatísticas do cache persistente de 48h (tamanho total em disco, quantidade de registros por tipo e idade da entrada mais antiga).",
    {},
    async () => {
      try {
        const stats = defaultCache.stats();
        const lines = [
          "# Diagnóstico do Cache de 48 Horas",
          `• Total de entradas ativas: ${stats.totalEntries}`,
          `• Espaço total ocupado: ${(stats.totalSizeBytes / (1024 * 1024)).toFixed(2)} MB (${Math.round(stats.totalSizeBytes / 1024)} KB)`,
          `• Entrada mais antiga: ${stats.oldestEntryHoursAgo} horas atrás`,
          `• Retenção automática (TTL): 48 horas (limpeza periódica e descarte de arquivos órfãos)`,
          "",
          "## Distribuição por Tipo de Conteúdo:",
        ];

        if (Object.keys(stats.entriesByType).length === 0) {
          lines.push("  (nenhum registro em cache no momento)");
        } else {
          for (const [type, count] of Object.entries(stats.entriesByType)) {
            lines.push(`• ${type}: ${count} registro(s)`);
          }
        }

        lines.push("");
        lines.push("Para consultar os registros, utilize a ferramenta `browser_get_cached`.");
        return text(lines.join("\n"));
      } catch (e) {
        return err(msg(e));
      }
    },
  );

  return server;
}

function msg(e: unknown): string {
  if (e instanceof BridgeError && e.code === "NO_BROWSER") {
    return e.message;
  }
  return e instanceof Error ? e.message : String(e);
}

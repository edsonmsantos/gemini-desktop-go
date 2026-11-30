// Extensão falsa: conecta ao daemon no papel de "extension" e responde
// comandos com dados canned. Permite testar o ciclo completo sem navegador.
// Uso: node scripts/fake-extension.mjs  (env: BROWSER_BRIDGE_PORT, BROWSER_BRIDGE_TOKEN)

import WebSocket from "ws";

const port = Number(process.env.BROWSER_BRIDGE_PORT ?? 9223);
const token = process.env.BROWSER_BRIDGE_TOKEN ?? "";

const TINY_PNG =
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==";

const FAKE_TAB = {
  tabId: 1,
  title: "Example Domain — FAKE",
  url: "https://example.com/",
  windowId: 1,
  active: true,
};

function reply(ws, id, ok, dataOrError) {
  const msg = ok
    ? { type: "result", id, ok, data: dataOrError }
    : { type: "result", id, ok: false, error: dataOrError };
  ws.send(JSON.stringify(msg));
}

function handle(a, cmd) {
  switch (cmd) {
    case "ping":
      return { pong: true };
    case "getActiveTab":
      return FAKE_TAB;
    case "listTabs":
      return {
        tabs: [FAKE_TAB, { ...FAKE_TAB, tabId: 2, title: "Outra aba — FAKE", url: "https://brave.com/" }],
        selectedTabId: null,
      };
    case "selectTab":
      return { selectedTabId: a.tabId, title: "Example Domain — FAKE", url: FAKE_TAB.url };
    case "getContent":
      return {
        tabId: 1,
        url: FAKE_TAB.url,
        title: FAKE_TAB.title,
        meta: { title: FAKE_TAB.title, description: "página falsa para teste", lang: "en" },
        text: "Example Domain — este é um texto falsificado pelo fake-extension para o smoke test.",
        headings: [{ level: 1, text: "Example Domain" }],
        links: [{ href: "https://www.iana.org/domains/example", text: "More information" }],
      };
    case "getInteractives":
      return {
        tabId: 1,
        url: FAKE_TAB.url,
        title: FAKE_TAB.title,
        count: 2,
        formattedText: "# Elementos Interativos (2 detectados na viewport)\n\n[1] <button> \"Enviar\"\n[2] <input type=\"text\"> placeholder=\"Buscar\"",
      };
    case "getHtml":
      return {
        tabId: 1,
        html: "<html><head><title>FAKE</title></head><body><h1>Example Domain</h1></body></html>",
        truncated: false,
        totalLength: 90,
      };
    case "screenshot":
      if (a.fullPage) {
        return {
          tabId: 1,
          mimeType: "image/png",
          data: TINY_PNG,
          fullPage: true,
          via: "cdp-fullpage",
        };
      }
      if (a.maxWidth) {
        return {
          tabId: 1,
          mimeType: "image/png",
          data: TINY_PNG,
          width: Math.min(a.maxWidth, 800),
          height: 600,
          via: "visibleTab",
        };
      }
      return { tabId: 1, mimeType: "image/png", data: TINY_PNG };
    case "somScreenshot":
      return {
        tabId: 1,
        mimeType: "image/jpeg",
        data: TINY_PNG,
        count: 2,
        legend: "[1] <button> \"Enviar\"\n[2] <input type=\"text\">",
      };
    case "evaluate":
      return { tabId: 1, ok: true, value: `eval:${a.expression}` };
    case "click":
      return { tabId: 1, clicked: true, tag: "button", text: "fake-button" };
    case "type":
      return { tabId: 1, typed: String(a.text ?? "").length, value: String(a.text ?? "") };
    case "pressKey":
      return { tabId: 1, key: a.key, focused: "input" };
    case "scroll":
      return { tabId: 1, scrollY: a.direction === "down" ? a.amount ?? 600 : 0, previous: 0 };
    case "navigate":
      return { tabId: 1, url: a.url, title: "FAKE", status: "complete" };
    case "waitFor":
      return { tabId: 1, found: a.selector ? "selector" : "text" };
    case "watch":
      return {
        tabId: 1,
        ok: true,
        matched: { "0": a.until?.[0] || { appear: "#modal" } },
        waitedMs: 350,
        budgetMs: a.budgetMs ?? 30000,
      };
    case "console":
      if (a.action === "start") return { tabId: 1, recording: true };
      if (a.action === "get")
        return {
          tabId: 1,
          recording: true,
          entries: [
            { i: 0, ts: Date.now(), level: "log", text: "fake log entry" },
            { i: 1, ts: Date.now(), level: "error", text: "fake error entry" },
          ],
        };
      if (a.action === "clear") return { tabId: 1, cleared: true };
      return { tabId: 1, recording: false, note: null };
    case "network":
      if (a.action === "start") return { tabId: 1, recording: true, captureBody: a.captureBody === true };
      if (a.action === "get")
        return {
          tabId: 1,
          recording: true,
          entries: [
            { i: 0, method: "GET", url: "https://example.com/fake-api", status: 200, mimeType: "application/json", hasBody: false },
          ],
        };
      if (a.action === "clear") return { tabId: 1, cleared: true };
      return { tabId: 1, recording: false, note: null };
    case "getApiData":
      return {
        tabId: 1,
        url: "https://example.com/items",
        title: "Example Items",
        autoStarted: false,
        recording: true,
        count: 1,
        entries: [
          {
            i: 0,
            method: "GET",
            url: "https://example.com/api/items",
            status: 200,
            mimeType: "application/json",
            hasBody: true,
            data: { total: 10, items: ["item A", "item B"] },
            sizeChars: 38,
          },
        ],
      };
    case "tab":
      if (a.op === "list") {
        return {
          tabs: [FAKE_TAB, { ...FAKE_TAB, tabId: 2, title: "Outra aba — FAKE", url: "https://brave.com/" }],
          selectedTabId: null,
        };
      }
      if (a.op === "new") {
        return { ...FAKE_TAB, tabId: 3, url: a.url || "about:blank" };
      }
      if (a.op === "close") {
        return { closed: a.tabId ?? 1 };
      }
      if (a.op === "activate") {
        return { ...FAKE_TAB, tabId: a.tabId ?? 1, active: true };
      }
      if (a.op === "back" || a.op === "forward" || a.op === "reload") {
        return { ...FAKE_TAB, tabId: a.tabId ?? 1, op: a.op, bypassedCache: Boolean(a.bypassCache) };
      }
      return FAKE_TAB;
    case "fetch": {
      const maxBytes = a.maxBytes ?? 20 * 1024 * 1024;
      const simulatedSize = 1024;
      if (simulatedSize > maxBytes) {
        return {
          ok: false,
          status: 200,
          sizeBytes: simulatedSize,
          error: `arquivo maior que ${Math.round(maxBytes / (1024 * 1024))}MB — baixe manualmente`,
        };
      }
      return {
        ok: true,
        status: 200,
        mimeType: "application/pdf",
        sizeBytes: simulatedSize,
        dataBase64: TINY_PNG,
        url: a.url || "https://example.com/arquivo.pdf",
        filenameSuggestion: "arquivo.pdf",
      };
    }
    case "viewport": {
      if (a.reset) {
        return { ok: true, width: 1280, height: 800, reset: true };
      }
      return {
        ok: true,
        width: a.width ?? 1280,
        height: a.height ?? 800,
        mobile: Boolean(a.mobile),
      };
    }
    case "snapshot":
      return {
        tabId: 1,
        url: FAKE_TAB.url,
        title: FAKE_TAB.title,
        hash: "a9993e364706816aba3e25717850c26c9cd0d89d",
        frames: [
          {
            frameId: 0,
            url: FAKE_TAB.url,
            refs: [
              { ref: "001ab", tag: "button", text: "Enviar" },
              { ref: "002ab", tag: "input", placeholder: "Buscar" },
            ],
            text: "Example Domain — este é um texto falso de snapshot.",
            textChars: 50,
          },
        ],
        totalChars: 50,
      };
    case "act": {
      const steps = a.steps || [];
      const staleIdx = steps.findIndex((s) => s.ref === "stale" || s.ref === "inexistente" || (s.ref && !["001ab", "002ab"].includes(s.ref)));
      if (staleIdx !== -1) {
        return {
          ok: false,
          stepIndex: staleIdx,
          error: "ref expirada — refaça o snapshot",
          staleRefs: [steps[staleIdx].ref],
          resultsParciais: [],
        };
      }
      const results = steps.map((s, idx) => {
        const item = {
          stepIndex: idx,
          op: s.op,
          ok: true,
          clicked: s.op === "click" || undefined,
          filled: s.op === "fill" || undefined,
          value: s.value,
        };
        if (s.op === "watch") {
          item.waitedMs = 320;
          item.matched = { "0": s.until?.[0] || { gone: ".loading" } };
          item.budgetMs = s.budgetMs ?? 30000;
        } else if (s.op === "drag") {
          item.dragged = true;
          item.from = s.from;
          item.to = s.to;
          item.via = "cdp-trusted";
        } else if (s.op === "upload") {
          item.files = s.files || [];
          item.via = "cdp-dom";
        }
        return item;
      });
      const out = { ok: true, results };
      if (a.return === "diff") {
        out.diff = {
          hash: "newhash456",
          changed: true,
          frames: [{ frameId: 0, added: ["nova linha"], removed: [] }],
          overlays: ['[003ab] <div (modal)> "Confirmação de matrícula"'],
        };
      } else if (a.return === "full") {
        out.snapshot = handle(a, "snapshot");
      }
      return out;
    }
    case "extract":
      return {
        items: {
          titulo: "Example Domain",
          links: ["https://example.com"],
        },
        rows: [{ nome: "Item 1", preco: "10" }],
        counts: { items: 2, rows: 1 },
      };
    case "save": {
      const kind = a.kind || "html";
      if (kind === "html") {
        return {
          kind: "html",
          data: "<html><head><title>FAKE</title></head><body><h1>Example Domain</h1></body></html>",
          mimeType: "text/html",
          filenameSuggestion: "Example_Domain.html",
        };
      }
      if (kind === "pdf") {
        return {
          kind: "pdf",
          data: "JVBERi0xLjQK...",
          mimeType: "application/pdf",
          filenameSuggestion: "Example_Domain.pdf",
        };
      }
      if (kind === "screenshot") {
        return {
          kind: "screenshot",
          data: TINY_PNG,
          mimeType: "image/png",
          filenameSuggestion: "Example_Domain.png",
        };
      }
      if (kind === "mhtml") {
        return {
          kind: "mhtml",
          data: "From: <Saved by Blink>...",
          mimeType: "multipart/related",
          filenameSuggestion: "Example_Domain.mhtml",
        };
      }
      throw new Error("tipo de save desconhecido: " + kind);
    }
    case "input":
      return {
        ok: true,
        via: "cdp-input",
        note: "eventos trusted; o navegador mostra a faixa de depuração durante o uso",
      };
    default:
      throw new Error("comando desconhecido (fake): " + cmd);
  }
}

const ws = new WebSocket(`ws://127.0.0.1:${port}/extension?token=${encodeURIComponent(token)}`);

ws.on("open", () => {
  console.error(`[fake-extension] conectado na porta ${port}`);
  ws.send(
    JSON.stringify({ type: "hello", name: "fake-extension", version: "0.1.0", userAgent: "fake" }),
  );
  setInterval(() => {
    if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: "ping" }));
  }, 10_000);
});

ws.on("message", (raw) => {
  let msg;
  try {
    msg = JSON.parse(String(raw));
  } catch {
    return;
  }
  if (msg?.type === "cmd") {
    try {
      reply(ws, msg.id, true, handle(msg.args ?? {}, msg.cmd));
    } catch (e) {
      reply(ws, msg.id, false, String(e?.message ?? e));
    }
  }
});

ws.on("error", (e) => {
  console.error("[fake-extension] erro:", e.message);
  process.exitCode = 1;
});

// Morre junto com o daemon do smoke test.
process.on("SIGTERM", () => process.exit(0));
process.on("SIGINT", () => process.exit(0));

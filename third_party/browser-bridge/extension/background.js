// Service worker da extensão: cliente WebSocket para o daemon local + dispatcher de comandos.
// Suporta alvos multi-frame (sites legados que carregam conteúdo em iframes).

import { extractContent, extractHtml, extractInteractives, injectSoM, removeSoM, evalInPage, waitForInPage } from "./extractors.js";
import { interact } from "./interact.js";
import * as recorder from "./recorder.js";
import { makeRefAllocator, buildCssPath, clipChars, diffLines, planAutoWait, compactRefLine, matchByName, resolveCandidates } from "./logic.js";
import { collectSnapshot, collectExtract } from "./snapshot.js";
import { applyStep } from "./act.js";
import * as cdp from "./cdp.js";

const DEFAULT_PORT = 9223;

let ws = null;
let reconnectDelay = 1000;
let pingTimer = null;
let selectedTabId = null;

// Registro global de referências estáveis por aba (limpo em navegação ou fechamento da aba)
const refsByTab = new Map(); // tabId -> Map(ref -> { frameId, cssPath, tag, text40, ariaLabel, id })

chrome.webNavigation.onCommitted.addListener((details) => {
  if (details && details.tabId != null) {
    refsByTab.delete(details.tabId);
  }
});

chrome.tabs.onRemoved.addListener((tabId) => {
  refsByTab.delete(tabId);
  if (selectedTabId === tabId) selectedTabId = null;
});

async function sha1Hex(str) {
  const buf = await crypto.subtle.digest("SHA-1", new TextEncoder().encode(str));
  return Array.from(new Uint8Array(buf))
    .map((b) => b.toString(16).padStart(2, "0"))
    .join("");
}

function computeDiff(before, after) {
  if (!before || !after) return null;
  const frames = [];
  const beforeFrames = new Map((before.frames || []).map((f) => [f.frameId, f.text || ""]));
  const anyChanged = before.hash !== after.hash;
  for (const af of after.frames || []) {
    const bfText = beforeFrames.get(af.frameId) ?? "";
    const d = diffLines(bfText, af.text || "");
    frames.push({ frameId: af.frameId, added: d.added, removed: d.removed });
  }

  const overlays = [];
  for (const af of after.frames || []) {
    for (const refItem of af.refs || []) {
      if (refItem.modal) {
        overlays.push(compactRefLine(refItem.ref, refItem));
      }
    }
  }

  const out = {
    hash: after.hash,
    changed: anyChanged,
    frames,
  };
  if (overlays.length > 0) {
    out.overlays = overlays;
  }
  return out;
}

// ---------- status / conexão ----------

function setStatus(s) {
  chrome.storage.local.set({ connStatus: s });
  chrome.action.setBadgeText({ text: s === "connected" ? "ON" : "OFF" });
  chrome.action.setBadgeBackgroundColor({ color: s === "connected" ? "#16a34a" : "#dc2626" });
}

function connect() {
  chrome.storage.local.get(["token", "port"], ({ token, port }) => {
    // Pareamento automático: o daemon aceita a conexão pelo Origin da extensão
    // (ID fixo na allowlist) mesmo sem token. Token armazenado segue valendo
    // para daemons antigos. Sem token, conecta com token vazio e deixa o
    // daemon decidir (origin-pin x token).
    if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) return;
    try {
      ws = new WebSocket(`ws://127.0.0.1:${port ?? DEFAULT_PORT}/extension?token=${encodeURIComponent(token ?? "")}`);
    } catch {
      scheduleReconnect();
      return;
    }
    ws.onopen = () => {
      setStatus("connected");
      reconnectDelay = 1000;
      ws.send(
        JSON.stringify({
          type: "hello",
          name: "browser-extension",
          version: chrome.runtime.getManifest().version,
          userAgent: navigator.userAgent,
        }),
      );
      if (pingTimer) clearInterval(pingTimer);
      // Ping de aplicação a cada 20s: mantém o service worker vivo (atividade no WebSocket).
      pingTimer = setInterval(() => {
        if (ws && ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: "ping" }));
      }, 20_000);
    };
    ws.onmessage = (ev) => {
      let msg;
      try {
        msg = JSON.parse(ev.data);
      } catch {
        return;
      }
      if (msg && msg.type === "cmd") {
        handleCmd(msg).then(
          (data) => reply(msg.id, true, data),
          (e) => reply(msg.id, false, String((e && e.message) || e)),
        );
      }
    };
    ws.onclose = () => {
      setStatus("disconnected");
      if (pingTimer) {
        clearInterval(pingTimer);
        pingTimer = null;
      }
      scheduleReconnect();
    };
    ws.onerror = () => {
      try {
        ws.close();
      } catch {
        /* ignore */
      }
    };
  });
}

function scheduleReconnect() {
  setTimeout(connect, reconnectDelay);
  reconnectDelay = Math.min(reconnectDelay * 2, 15_000);
}

function reply(id, ok, dataOrError) {
  if (!ws || ws.readyState !== WebSocket.OPEN) return;
  const msg = ok
    ? { type: "result", id, ok, data: dataOrError }
    : { type: "result", id, ok: false, error: dataOrError };
  ws.send(JSON.stringify(msg));
}

chrome.runtime.onInstalled.addListener(() => {
  chrome.runtime.openOptionsPage();
});

// Fallback: se o service worker morrer e acordar sem WS, o alarme reconecta.
chrome.alarms.create("reconnect", { periodInMinutes: 1 });
chrome.alarms.onAlarm.addListener((alarm) => {
  if (alarm.name === "reconnect" && (!ws || ws.readyState !== WebSocket.OPEN)) connect();
});

chrome.storage.onChanged.addListener((changes, area) => {
  if (area === "local" && (changes.token || changes.port)) {
    reconnectDelay = 1000;
    try {
      if (ws) ws.close();
    } catch {
      /* ignore */
    }
  }
});

connect();

// ---------- resolução da aba alvo ----------

function tabInfo(t) {
  return { tabId: t.id, title: t.title, url: t.url, windowId: t.windowId, active: t.active };
}

async function resolveTab(tabId) {
  if (tabId != null) {
    return chrome.tabs.get(tabId);
  }
  if (selectedTabId != null) {
    try {
      const t = await chrome.tabs.get(selectedTabId);
      if (t) return t;
    } catch {
      selectedTabId = null; // aba fechada
    }
  }
  const focused = await chrome.tabs.query({ active: true, lastFocusedWindow: true });
  if (focused.length) return focused[0];
  // Nenhuma janela do navegador focada nunca — pega a aba ativa acessada mais recentemente.
  const all = await chrome.tabs.query({ active: true });
  if (all.length) {
    all.sort((a, b) => (b.lastAccessed ?? 0) - (a.lastAccessed ?? 0));
    return all[0];
  }
  throw new Error("Nenhuma aba disponível no navegador.");
}

// ---------- frames ----------

async function getFrames(tabId) {
  const frames = await chrome.webNavigation.getAllFrames({ tabId });
  return frames.filter((fr) => !/^(chrome-error|devtools|view-source)/i.test(fr.url));
}

/** args.frame: undefined|"main" → [0]; "all" → todos; string → substring da URL;
 *  number → frameId direto. Retorna lista de frameIds. */
async function resolveFrameIds(a, tabId) {
  const f = a.frame;
  if (f === undefined || f === null || f === "main") return [0];
  const frames = await getFrames(tabId);
  if (f === "all") return frames.map((fr) => fr.frameId);
  if (typeof f === "number") {
    if (!frames.some((fr) => fr.frameId === f)) {
      throw new Error(`frameId ${f} não existe na aba. Frames: ${frames.map((x) => `${x.frameId}=${x.url}`).join(" | ")}`);
    }
    return [f];
  }
  if (typeof f === "string") {
    const needle = f.toLowerCase();
    const matches = frames.filter((fr) => fr.url.toLowerCase().includes(needle));
    if (matches.length === 0) {
      throw new Error(`Nenhum frame com URL contendo "${f}". Frames: ${frames.map((x) => `${x.frameId}=${x.url}`).join(" | ")}`);
    }
    if (matches.length > 1) {
      throw new Error(`Filtro de frame ambíguo ("${f}") bate em ${matches.length} frames: ${matches.map((x) => x.url).join(" | ")}`);
    }
    return [matches[0].frameId];
  }
  throw new Error("parâmetro frame inválido: " + JSON.stringify(f));
}

/** Injeta func em UM frame e devolve {result}. Erro de injeção vira exceção com contexto. */
async function injectSingle(tab, frameId, func, funcArgs) {
  try {
    const [res] = await chrome.scripting.executeScript({
      target: { tabId: tab.id, frameIds: [frameId] },
      func,
      args: funcArgs,
    });
    return { result: res ? res.result : undefined };
  } catch (e) {
    throw new Error(
      `Falha ao injetar na aba ${tab.id} frame ${frameId} (${tab.url ?? "?"}): ${e?.message ?? e}. ` +
        "Páginas internas (chrome://, Add-ons/Chrome Web Store) bloqueiam injeção.",
    );
  }
}

/** Injeta func em vários frames, frame a frame; erros ficam por frame (não abortam os demais). */
async function injectInFrames(tab, frameIds, func, funcArgs) {
  const results = [];
  const errors = [];
  for (const frameId of frameIds) {
    try {
      const { result } = await injectSingle(tab, frameId, func, funcArgs);
      results.push({ frameId, result });
    } catch (e) {
      errors.push({ frameId, error: String(e?.message ?? e) });
    }
  }
  const frames = await getFrames(tab.id);
  for (const r of results) {
    const fr = frames.find((f) => f.frameId === r.frameId);
    r.url = fr ? fr.url : "";
  }
  return { results, errors };
}

/** Frame único: injeta e devolve {tab, result, url}. */
async function runInTab(a, tab, func, funcArgs) {
  const frameIds = await resolveFrameIds(a, tab.id);
  const { result } = await injectSingle(tab, frameIds[0], func, funcArgs);
  return { tab, result };
}

function frameIdsFor(a) {
  const f = a.frame;
  return !f || f === "main" ? "single" : f === "all" || typeof f === "string" || typeof f === "number" ? "multi" : "single";
}

async function waitComplete(tabId, timeoutMs) {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      cleanup();
      reject(new Error("timeout esperando o carregamento da página"));
    }, timeoutMs);
    const onUpdated = (id, info) => {
      if (id === tabId && info.status === "complete") {
        cleanup();
        resolve();
      }
    };
    const onRemoved = (id) => {
      if (id === tabId) {
        cleanup();
        reject(new Error("aba fechada durante a navegação"));
      }
    };
    function cleanup() {
      clearTimeout(timer);
      chrome.tabs.onUpdated.removeListener(onUpdated);
      chrome.tabs.onRemoved.removeListener(onRemoved);
    }
    chrome.tabs.onUpdated.addListener(onUpdated);
    chrome.tabs.onRemoved.addListener(onRemoved);
  });
}

// ---------- interação multi-frame (agregação) ----------

/** Executa interact (click/type) em vários frames e agrega:
 *  1 frame achou → sucesso; 0 → erro "não encontrado"; >1 → erro de ambiguidade. */
async function interactMulti(a, tab, op, extra) {
  const frameIds = await resolveFrameIds(a, tab.id);
  const { results, errors } = await injectInFrames(tab, frameIds, interact, [{ op, ...extra }]);
  const found = results.filter((r) => r.result && !r.result.notFound);
  if (found.length === 1) {
    return { tabId: tab.id, frameId: found[0].frameId, frame: found[0].url, ...found[0].result };
  }
  if (found.length === 0) {
    const detail = errors.length ? ` (erros de injeção: ${errors.map((e) => e.frameId + ": " + e.error).join("; ")})` : "";
    const alvo = extra.targetId != null
      ? `targetId ${extra.targetId}`
      : extra.selector ? `seletor ${extra.selector}` : `texto "${extra.text ?? extra.textValue ?? extra.key}"`;
    throw new Error(`"${op}": ${alvo} não encontrado em nenhum dos ${frameIds.length} frame(s). Use frame:"all" para varrer iframes.${detail}`);
  }
  throw new Error(
    `"${op}": elemento encontrado em ${found.length} frames — refine com frame=<trecho da URL>: ${found.map((r) => r.url).join(" | ")}`,
  );
}

// ---------- watch (sentido/atenção com budget longo na extensão) ----------

async function executeWatch(tab, opts = {}) {
  const budgetMs = Math.min(Math.max(Number(opts.budgetMs ?? 30000), 500), 120000);
  const pollMs = Math.max(Number(opts.pollMs ?? 400), 100);
  const untilList = Array.isArray(opts.until) ? opts.until : [];
  if (untilList.length === 0) {
    return { ok: true, matched: {}, waitedMs: 0, budgetMs };
  }

  const startTime = Date.now();
  let frameIds = [0];
  try {
    frameIds = await resolveFrameIds(opts, tab.id);
  } catch {
    frameIds = [0];
  }

  const checkerInFrame = (conditions) => {
    const norm = (s) => String(s ?? "").replace(/\s+/g, " ").trim().toLowerCase();
    const bodyText = (document.body && document.body.innerText) ? norm(document.body.innerText) : "";

    const checkOne = (cond) => {
      if (!cond) return false;
      // Aceita o prefixo "text=" / "text:" para forçar casamento por texto.
      const stripText = (v) => String(v ?? "").replace(/^text\s*[=:]\s*/i, "");
      if (cond.appear) {
        const needle = stripText(cond.appear);
        try {
          if (document.querySelector(needle)) return true;
        } catch {}
        if (bodyText && bodyText.includes(norm(needle))) return true;
        return false;
      }
      if (cond.gone) {
        const needle = stripText(cond.gone);
        let found = false;
        try {
          if (document.querySelector(needle)) found = true;
        } catch {}
        if (!found && bodyText && bodyText.includes(norm(needle))) found = true;
        return !found;
      }
      if (cond.settle) {
        if (document.readyState !== "complete") return false;
        try {
          const entries = performance.getEntriesByType("resource");
          if (entries.length > 0) {
            const last = entries[entries.length - 1];
            const end = last.responseEnd || last.startTime;
            if ((performance.now() - end) < 700) return false;
          }
        } catch {}
        return true;
      }
      return false;
    };

    const matched = {};
    let allMatched = true;
    for (let i = 0; i < conditions.length; i++) {
      const c = conditions[i];
      if (checkOne(c)) {
        matched[i] = c;
      } else {
        allMatched = false;
      }
    }

    return { allMatched, matched };
  };

  while (Date.now() - startTime < budgetMs) {
    for (const frameId of frameIds) {
      try {
        const { result } = await injectSingle(tab, frameId, checkerInFrame, [untilList]);
        if (result && result.allMatched) {
          const waitedMs = Date.now() - startTime;
          return {
            ok: true,
            matched: result.matched,
            waitedMs,
            budgetMs,
          };
        }
      } catch {}
    }

    await new Promise((r) => setTimeout(r, pollMs));
  }

  const waitedMs = Date.now() - startTime;
  return {
    ok: false,
    waitedMs,
    budgetMs,
  };
}

// ---------- fetch in-page (sessão da página / zona 1) ----------

async function fetchInPage(opts) {
  opts = opts || {};
  const url = opts.url;
  const method = opts.method || "GET";
  const headers = opts.headers || {};
  const body = opts.body;
  const maxBytes = opts.maxBytes ?? 20 * 1024 * 1024;

  try {
    const fetchOpts = {
      method,
      credentials: "include",
      headers,
    };
    if (body != null && method !== "GET" && method !== "HEAD") {
      fetchOpts.body = body;
    }

    const res = await fetch(url, fetchOpts);
    const status = res.status;
    const statusText = res.statusText;
    const finalUrl = res.url;
    const contentType = res.headers.get("content-type") || "application/octet-stream";
    const mimeType = contentType.split(";")[0].trim().toLowerCase();

    let filenameSuggestion = "";
    const cd = res.headers.get("content-disposition");
    if (cd) {
      const match = cd.match(/filename\*?=(?:UTF-8'')?["']?([^"';]+)["']?/i);
      if (match && match[1]) {
        try {
          filenameSuggestion = decodeURIComponent(match[1].trim());
        } catch {
          filenameSuggestion = match[1].trim();
        }
      }
    }
    if (!filenameSuggestion) {
      try {
        const u = new URL(finalUrl);
        const segs = u.pathname.split("/").filter(Boolean);
        if (segs.length > 0) {
          filenameSuggestion = decodeURIComponent(segs[segs.length - 1]);
        }
      } catch {}
    }
    if (!filenameSuggestion) {
      filenameSuggestion = "download";
    }

    if (!res.ok) {
      return {
        ok: false,
        status,
        statusText,
        url: finalUrl,
        error: `HTTP ${status}: ${statusText || "requisição falhou"}`,
      };
    }

    const buf = await res.arrayBuffer();
    const sizeBytes = buf.byteLength;
    if (sizeBytes > maxBytes) {
      const mb = Math.round(maxBytes / (1024 * 1024));
      return {
        ok: false,
        status,
        sizeBytes,
        error: `arquivo maior que ${mb || 20}MB — baixe manualmente`,
      };
    }

    const bytes = new Uint8Array(buf);
    let binary = "";
    const chunkSize = 32768;
    for (let i = 0; i < bytes.length; i += chunkSize) {
      binary += String.fromCharCode.apply(null, bytes.subarray(i, i + chunkSize));
    }
    const dataBase64 = btoa(binary);

    return {
      ok: true,
      status,
      mimeType,
      sizeBytes,
      dataBase64,
      url: finalUrl,
      filenameSuggestion,
    };
  } catch (e) {
    const msg = String(e?.message ?? e);
    let error = msg;
    if (/failed to fetch|networkerror|cors/i.test(msg)) {
      error = `${msg} (possível restrição de CORS. Navegue a aba até o domínio da URL para realizar fetch same-origin)`;
    }
    return {
      ok: false,
      error,
    };
  }
}

// ---------- dispatcher ----------

async function handleCmd(msg) {
  const a = msg.args ?? {};

  switch (msg.cmd) {
    case "ping":
      return { pong: true };

    case "watch": {
      const tab = await resolveTab(a.tabId);
      const res = await executeWatch(tab, a);
      return { tabId: tab.id, ...res };
    }

    case "getActiveTab": {
      const tab = await resolveTab(null);
      return tabInfo(tab);
    }

    case "listTabs": {
      const tabs = await chrome.tabs.query({});
      return { tabs: tabs.map(tabInfo), selectedTabId };
    }

    case "selectTab": {
      const tab = await chrome.tabs.get(a.tabId);
      selectedTabId = tab.id;
      return { selectedTabId: tab.id, title: tab.title, url: tab.url };
    }

    case "getContent": {
      const tab = await resolveTab(a.tabId);
      if (frameIdsFor(a) === "single") {
        const { result } = await runInTab(a, tab, extractContent, [
          { maxLength: a.maxLength ?? 20_000, includeLinks: a.includeLinks !== false },
        ]);
        return { tabId: tab.id, url: tab.url, title: tab.title, ...result };
      }
      const frameIds = await resolveFrameIds(a, tab.id);
      const per = Math.max(1500, Math.floor((a.maxLength ?? 20_000) / frameIds.length));
      const { results, errors } = await injectInFrames(tab, frameIds, extractContent, [
        { maxLength: per, includeLinks: false },
      ]);
      const ordered = [...results].sort((x, y) => (x.frameId === 0 ? -1 : y.frameId === 0 ? 1 : x.frameId - y.frameId));
      return {
        tabId: tab.id,
        url: tab.url,
        title: tab.title,
        multi: true,
        injectionErrors: errors.length ? errors : undefined,
        frames: ordered.map((r) => ({ frameId: r.frameId, url: r.url, ...(r.result ?? {}) })),
      };
    }

    case "getInteractives": {
      const tab = await resolveTab(a.tabId);
      if (frameIdsFor(a) === "single") {
        const { result } = await runInTab(a, tab, extractInteractives, [
          { viewportOnly: a.viewportOnly !== false, maxLength: a.maxLength ?? 80 },
        ]);
        return { tabId: tab.id, url: tab.url, title: tab.title, ...result };
      }
      const frameIds = await resolveFrameIds(a, tab.id);
      const { results, errors } = await injectInFrames(tab, frameIds, extractInteractives, [
        { viewportOnly: a.viewportOnly !== false, maxLength: a.maxLength ?? 80 },
      ]);
      const ordered = [...results].sort((x, y) => (x.frameId === 0 ? -1 : y.frameId === 0 ? 1 : x.frameId - y.frameId));
      return {
        tabId: tab.id,
        url: tab.url,
        title: tab.title,
        multi: true,
        injectionErrors: errors.length ? errors : undefined,
        frames: ordered.map((r) => ({ frameId: r.frameId, url: r.url, ...(r.result ?? {}) })),
      };
    }

    case "getHtml": {
      const tab = await resolveTab(a.tabId);
      if (frameIdsFor(a) === "single") {
        const { result } = await runInTab(a, tab, extractHtml, [{ maxLength: a.maxLength ?? 100_000 }]);
        return { tabId: tab.id, url: tab.url, title: tab.title, ...result };
      }
      const frameIds = await resolveFrameIds(a, tab.id);
      const per = Math.max(5000, Math.floor((a.maxLength ?? 100_000) / frameIds.length));
      const { results } = await injectInFrames(tab, frameIds, extractHtml, [{ maxLength: per }]);
      const ordered = [...results].sort((x, y) => (x.frameId === 0 ? -1 : y.frameId === 0 ? 1 : x.frameId - y.frameId));
      return {
        tabId: tab.id,
        url: tab.url,
        title: tab.title,
        multi: true,
        frames: ordered.map((r) => ({ frameId: r.frameId, url: r.url, ...(r.result ?? {}) })),
      };
    }

    case "evaluate": {
      const tab = await resolveTab(a.tabId);
      const frameIds = await resolveFrameIds(a, tab.id);
      const runEval = async (frameId) => {
        try {
          const [res] = await chrome.scripting.executeScript({
            target: { tabId: tab.id, frameIds: [frameId] },
            world: "MAIN",
            func: evalInPage,
            args: [a.expression],
          });
          const r = res ? res.result : { ok: false, error: "sem resultado" };
          if (r && r.ok === false && r.syntaxError) {
            return await recorder.evalViaDebugger(tab.id, a.expression);
          }
          return r;
        } catch (e) {
          const m = String(e?.message ?? e);
          if (/refused to evaluate|content security policy|csp|blocked/i.test(m)) {
            return await recorder.evalViaDebugger(tab.id, a.expression);
          }
          throw new Error(`Erro avaliando expressão na aba ${tab.id} frame ${frameId}: ${m}`);
        }
      };

      if (frameIds.length === 1) {
        return { tabId: tab.id, ...(await runEval(frameIds[0])) };
      }
      const frames = await getFrames(tab.id);
      const out = [];
      for (const frameId of frameIds) {
        const fr = frames.find((f) => f.frameId === frameId);
        try {
          out.push({ frameId, url: fr ? fr.url : "", ...(await runEval(frameId)) });
        } catch (e) {
          out.push({ frameId, url: fr ? fr.url : "", ok: false, error: String(e?.message ?? e) });
        }
      }
      return { tabId: tab.id, multi: true, frames: out };
    }

    case "screenshot": {
      const tab = await resolveTab(a.tabId);
      const format = a.format === "jpeg" ? "jpeg" : "png";
      const quality = a.quality ?? 90;
      let somItems = [];

      if (a.som) {
        try {
          const { result: interResult } = await runInTab(a, tab, extractInteractives, [
            { viewportOnly: a.viewportOnly !== false, maxLength: 80 },
          ]);
          somItems = interResult?.items ?? [];
          if (somItems.length > 0) {
            await runInTab(a, tab, injectSoM, [{ items: somItems }]);
          }
        } catch {}
      }

      let dataBase64 = "";
      let via = "visibleTab";

      try {
        if (a.fullPage && !a.som) {
          dataBase64 = await cdp.captureTab(tab.id, { format, quality, fullPage: true });
          via = "cdp-fullpage";
        } else {
          try {
            const dataUrl = await chrome.tabs.captureVisibleTab(tab.windowId, {
              format,
              quality,
            });
            dataBase64 = String(dataUrl).split(",")[1] ?? "";
          } catch (e) {
            // Fallback para aba inativa/minimizada via CDP
            dataBase64 = await cdp.captureTab(tab.id, { format, quality, fullPage: Boolean(a.fullPage) });
            via = "cdp";
          }
        }
      } finally {
        if (a.som && somItems.length > 0) {
          try {
            await runInTab(a, tab, removeSoM, []);
          } catch {}
        }
      }

      let width;
      let height;

      if (a.maxWidth && dataBase64) {
        try {
          const mimeType = format === "jpeg" ? "image/jpeg" : "image/png";
          const blob = await (await fetch(`data:${mimeType};base64,${dataBase64}`)).blob();
          const bmp = await createImageBitmap(blob);
          width = bmp.width;
          height = bmp.height;
          if (width > a.maxWidth) {
            const scale = a.maxWidth / width;
            const newW = a.maxWidth;
            const newH = Math.round(height * scale);
            const canvas = new OffscreenCanvas(newW, newH);
            const ctx = canvas.getContext("2d");
            ctx.drawImage(bmp, 0, 0, newW, newH);
            const outBlob = await canvas.convertToBlob({ type: mimeType, quality: quality / 100 });
            const buf = await outBlob.arrayBuffer();
            let binary = "";
            const bytes = new Uint8Array(buf);
            for (let i = 0; i < bytes.byteLength; i++) {
              binary += String.fromCharCode(bytes[i]);
            }
            dataBase64 = btoa(binary);
            width = newW;
            height = newH;
          }
        } catch {}
      }

      const res = {
        tabId: tab.id,
        url: tab.url,
        title: tab.title,
        mimeType: format === "jpeg" ? "image/jpeg" : "image/png",
        data: dataBase64,
        via,
      };
      if (width !== undefined) res.width = width;
      if (height !== undefined) res.height = height;
      if (a.som) {
        res.count = somItems.length;
        if (a.fullPage) {
          res.note = "som ignora fullPage";
        }
      } else if (a.fullPage) {
        res.fullPage = true;
      }
      return res;
    }

    case "somScreenshot": {
      const tab = await resolveTab(a.tabId);
      const format = a.format === "png" ? "png" : "jpeg";
      const quality = a.quality ?? 80;

      // 1. Extrai elementos interativos e guarda no Map de memória
      const { result: interResult } = await runInTab(a, tab, extractInteractives, [
        { viewportOnly: a.viewportOnly !== false, maxLength: 80 },
      ]);
      const items = interResult?.items ?? [];

      // 2. Injeta badges de Set-of-Mark
      if (items.length > 0) {
        await runInTab(a, tab, injectSoM, [{ items }]);
      }

      let dataUrl = "";
      try {
        // 3. Captura imagem com badges
        dataUrl = await chrome.tabs.captureVisibleTab(tab.windowId, {
          format,
          quality,
        });
      } finally {
        // 4. Remove imediatamente badges do DOM (furtividade máxima)
        if (items.length > 0) {
          try {
            await runInTab(a, tab, removeSoM, []);
          } catch {
            /* ignore */
          }
        }
      }

      return {
        tabId: tab.id,
        url: tab.url,
        title: tab.title,
        mimeType: format === "png" ? "image/png" : "image/jpeg",
        data: String(dataUrl).split(",")[1] ?? "",
        count: items.length,
        viewport: interResult?.viewport,
        legend: interResult?.formattedText ?? "",
        items,
      };
    }

    case "click": {
      const tab = await resolveTab(a.tabId);
      if (frameIdsFor(a) === "single") {
        const { result } = await runInTab(a, tab, interact, [
          { op: "click", selector: a.selector, text: a.text, nth: a.nth, targetId: a.targetId },
        ]);
        if (result && result.notFound) {
          const detail = a.targetId != null
            ? `elemento com targetId ${a.targetId} não encontrado. Faça fallback para o mecanismo antigo com selector ou text.`
            : a.selector ? `elemento não encontrado: ${a.selector}` : `elemento com texto não encontrado: "${a.text}"`;
          throw new Error(detail);
        }
        return { tabId: tab.id, ...result };
      }
      return interactMulti(a, tab, "click", { selector: a.selector, text: a.text, nth: a.nth, targetId: a.targetId });
    }

    case "type": {
      const tab = await resolveTab(a.tabId);
      if (frameIdsFor(a) === "single") {
        const { result } = await runInTab(a, tab, interact, [
          { op: "type", selector: a.selector, text: a.textValue, clear: a.clear, submit: a.submit, mode: a.mode, nth: a.nth, targetId: a.targetId },
        ]);
        if (result && result.notFound) {
          const detail = a.targetId != null
            ? `campo com targetId ${a.targetId} não encontrado. Faça fallback para o mecanismo antigo com selector.`
            : `campo não encontrado: ${a.selector}`;
          throw new Error(detail);
        }
        return { tabId: tab.id, ...result };
      }
      return interactMulti(a, tab, "type", {
        selector: a.selector,
        text: a.textValue,
        clear: a.clear,
        submit: a.submit,
        mode: a.mode,
        nth: a.nth,
        targetId: a.targetId,
      });
    }

    case "pressKey": {
      const tab = await resolveTab(a.tabId);
      const frameIds = await resolveFrameIds(a, tab.id);
      if (frameIds.length === 1) {
        let { result } = await injectSingle(tab, frameIds[0], interact, [{ op: "press", key: a.key, force: false }]);
        if (result && result.skipped) {
          ({ result } = await injectSingle(tab, frameIds[0], interact, [{ op: "press", key: a.key, force: true }]));
        }
        return { tabId: tab.id, ...result };
      }
      const { results } = await injectInFrames(tab, frameIds, interact, [{ op: "press", key: a.key, force: false }]);
      const handled = results.find((r) => r.result && !r.result.skipped);
      if (handled) return { tabId: tab.id, frameId: handled.frameId, frame: handled.url, ...handled.result };
      // Nenhum frame com foco — força no frame principal.
      const { results: forced } = await injectInFrames(tab, [0], interact, [{ op: "press", key: a.key, force: true }]);
      return { tabId: tab.id, frame: "main (fallback)", ...(forced[0].result ?? {}) };
    }

    case "scroll": {
      const tab = await resolveTab(a.tabId);
      if (frameIdsFor(a) === "single") {
        const { result } = await runInTab(a, tab, interact, [
          { op: "scroll", direction: a.direction, amount: a.amount },
        ]);
        return { tabId: tab.id, ...result };
      }
      const frameIds = await resolveFrameIds(a, tab.id);
      const { results } = await injectInFrames(tab, frameIds, interact, [
        { op: "scroll", direction: a.direction, amount: a.amount },
      ]);
      return { tabId: tab.id, multi: true, frames: results.map((r) => ({ frameId: r.frameId, url: r.url, ...r.result })) };
    }

    case "navigate": {
      const tab = await resolveTab(a.tabId);
      let url;
      try {
        url = new URL(a.url).href;
      } catch {
        throw new Error("URL inválida: " + a.url);
      }
      await chrome.tabs.update(tab.id, { url });
      await waitComplete(tab.id, 45_000);
      const t2 = await chrome.tabs.get(tab.id);
      return { tabId: tab.id, url: t2.url, title: t2.title, status: t2.status };
    }

    case "waitFor": {
      const tab = await resolveTab(a.tabId);
      const opts = { selector: a.selector, text: a.text, timeoutMs: Math.min(a.timeoutMs ?? 10_000, 60_000) };
      if (frameIdsFor(a) === "single") {
        const { result } = await runInTab(a, tab, waitForInPage, [opts]);
        if (!result || !result.found) {
          throw new Error(
            result && result.invalidSelector
              ? "seletor inválido: " + result.invalidSelector
              : `timeout (${opts.timeoutMs}ms) aguardando ${opts.selector ? `seletor ${opts.selector}` : `texto "${opts.text}"`}`,
          );
        }
        return { tabId: tab.id, ...result };
      }
      const frameIds = await resolveFrameIds(a, tab.id);
      const { results } = await injectInFrames(tab, frameIds, waitForInPage, [opts]);
      const hit = results.find((r) => r.result && r.result.found);
      if (hit) return { tabId: tab.id, frameId: hit.frameId, frame: hit.url, ...hit.result };
      const bad = results.find((r) => r.result && r.result.invalidSelector);
      if (bad) throw new Error("seletor inválido: " + bad.result.invalidSelector);
      throw new Error(`timeout (${opts.timeoutMs}ms) aguardando em ${frameIds.length} frame(s).`);
    }

    case "console": {
      const tab = await resolveTab(a.tabId);
      switch (a.action) {
        case "start":
          return { tabId: tab.id, ...(await recorder.startConsole(tab.id)) };
        case "get":
          return { tabId: tab.id, ...recorder.getConsole(tab.id, a.sinceIndex, a.maxEntries) };
        case "clear":
          return { tabId: tab.id, ...recorder.clearConsole(tab.id) };
        case "stop":
          return { tabId: tab.id, ...(await recorder.stopConsole(tab.id)) };
        default:
          throw new Error("ação de console inválida: " + a.action);
      }
    }

    case "network": {
      const tab = await resolveTab(a.tabId);
      switch (a.action) {
        case "start":
          return { tabId: tab.id, ...(await recorder.startNetwork(tab.id, a.captureBody)) };
        case "get":
          return {
            tabId: tab.id,
            ...recorder.getNetwork(tab.id, { includeBody: a.includeBody, maxEntries: a.maxEntries }),
          };
        case "clear":
          return { tabId: tab.id, ...recorder.clearNetwork(tab.id) };
        case "stop":
          return { tabId: tab.id, ...(await recorder.stopNetwork(tab.id)) };
        default:
          throw new Error("ação de network inválida: " + a.action);
      }
    }

    case "getApiData": {
      const tab = await resolveTab(a.tabId);
      const st = recorder.getState(tab.id);
      let autoStarted = false;
      if (!st || !st.network.recording || !st.network.captureBody) {
        if (a.autoStart !== false) {
          await recorder.startNetwork(tab.id, true);
          autoStarted = true;
        }
      }

      if (a.waitForMs && a.waitForMs > 0) {
        await new Promise((r) => setTimeout(r, Math.min(a.waitForMs, 10_000)));
      }

      const result = recorder.getApiData(tab.id, { filter: a.filter, maxEntries: a.maxEntries });
      return {
        tabId: tab.id,
        url: tab.url,
        title: tab.title,
        autoStarted,
        ...result,
      };
    }

    case "tab": {
      const op = a.op || "current";
      switch (op) {
        case "list": {
          const all = await chrome.tabs.query({});
          return { tabs: all.map(tabInfo), selectedTabId };
        }
        case "new": {
          const created = await chrome.tabs.create({
            url: a.url || "about:blank",
            active: !a.background,
          });
          return tabInfo(created);
        }
        case "close": {
          const targetId = a.tabId ?? (await resolveTab(null)).id;
          await chrome.tabs.remove(targetId);
          if (selectedTabId === targetId) selectedTabId = null;
          refsByTab.delete(targetId);
          return { closed: targetId };
        }
        case "activate": {
          const targetId = a.tabId ?? (await resolveTab(null)).id;
          const updated = await chrome.tabs.update(targetId, { active: true });
          selectedTabId = targetId;
          return tabInfo(updated);
        }
        case "current": {
          const t = await resolveTab(null);
          return tabInfo(t);
        }
        case "back": {
          const targetId = a.tabId ?? (await resolveTab(null)).id;
          await chrome.tabs.goBack(targetId);
          await waitComplete(targetId, 30_000);
          const updated = await chrome.tabs.get(targetId);
          return tabInfo(updated);
        }
        case "forward": {
          const targetId = a.tabId ?? (await resolveTab(null)).id;
          await chrome.tabs.goForward(targetId);
          await waitComplete(targetId, 30_000);
          const updated = await chrome.tabs.get(targetId);
          return tabInfo(updated);
        }
        case "reload": {
          const targetId = a.tabId ?? (await resolveTab(null)).id;
          await chrome.tabs.reload(targetId, { bypassCache: Boolean(a.bypassCache) });
          await waitComplete(targetId, 30_000);
          const updated = await chrome.tabs.get(targetId);
          return tabInfo(updated);
        }
        default:
          throw new Error("operação de tab inválida: " + op);
      }
    }

    case "fetch": {
      const tab = await resolveTab(a.tabId);
      const { result } = await injectSingle(tab, 0, fetchInPage, [a]);
      return result || { ok: false, error: "sem retorno da injeção de fetch" };
    }

    case "viewport": {
      const tab = await resolveTab(a.tabId);
      await cdp.setViewport(tab.id, a);
      const { result } = await injectSingle(tab, 0, () => ({
        width: window.innerWidth,
        height: window.innerHeight,
      }), []);
      return {
        ok: true,
        tabId: tab.id,
        width: result?.width ?? (a.reset ? 0 : a.width),
        height: result?.height ?? (a.reset ? 0 : a.height),
      };
    }

    case "snapshot": {
      const tab = await resolveTab(a.tabId);
      const frames = await getFrames(tab.id);
      const textMaxChars = a.textMaxChars ?? 4200;
      const viewportOnly = a.viewportOnly !== false;

      let tabRefMap = refsByTab.get(tab.id);
      if (!tabRefMap) {
        tabRefMap = new Map();
        refsByTab.set(tab.id, tabRefMap);
      } else {
        tabRefMap.clear();
      }
      const refAlloc = makeRefAllocator(tab.id);

      const frameResults = [];
      const fullTexts = [];
      let totalChars = 0;

      const rawSnapshots = [];
      for (const fr of frames) {
        try {
          const { result } = await injectSingle(tab, fr.frameId, collectSnapshot, [{ viewportOnly, maxLength: 60 }]);
          rawSnapshots.push({ frame: fr, snap: result || { interactives: [], text: "", textChars: 0 } });
        } catch {
          // Frame inacessível ou em transição
        }
      }

      const activeCount = rawSnapshots.length || 1;
      const perFrameBudget = Math.max(200, Math.floor(textMaxChars / activeCount));

      for (const item of rawSnapshots) {
        const fr = item.frame;
        const snap = item.snap;
        const frameRefs = [];

        for (const it of snap.interactives || []) {
          const ref = refAlloc();
          const cssPath = buildCssPath(it);
          tabRefMap.set(ref, {
            frameId: fr.frameId,
            cssPath,
            tag: it.tag,
            text40: clipChars(it.text ?? "", 40),
            ariaLabel: it.ariaLabel,
            id: it.id,
            dataTestId: it.dataTestId,
          });

          frameRefs.push({
            ref,
            tag: it.tag,
            type: it.type,
            text: it.text,
            ariaLabel: it.ariaLabel,
            dataTestId: it.dataTestId,
            placeholder: it.placeholder,
            href: it.hrefPath || it.href,
            disabled: it.disabled,
            modal: it.modal,
          });
        }

        const frameText = clipChars(snap.text, perFrameBudget);
        totalChars += snap.textChars || 0;
        fullTexts.push(snap.text || "");

        frameResults.push({
          frameId: fr.frameId,
          url: fr.url,
          refs: frameRefs,
          text: frameText,
          textChars: snap.textChars || 0,
        });
      }

      const hash = await sha1Hex(fullTexts.join("\n"));

      return {
        tabId: tab.id,
        url: tab.url,
        title: tab.title,
        hash,
        frames: frameResults,
        totalChars,
      };
    }

    case "act": {
      const tab = await resolveTab(a.tabId);
      const returnMode = a.return ?? "diff";
      const steps = a.steps || [];
      const tabRefMap = refsByTab.get(tab.id);

      let beforeSnap = null;
      if (returnMode === "diff") {
        beforeSnap = await handleCmd({ cmd: "snapshot", args: { tabId: tab.id, textMaxChars: a.textMaxChars } });
      }

      const results = [];

      for (let i = 0; i < steps.length; i++) {
        const step = steps[i];
        const stepIndex = i;
        const humanize = step.humanize !== false && a.humanize !== false;

        let targetFrameId = 0;
        let locator = null;
        if (step.ref) {
          if (!tabRefMap || !tabRefMap.has(step.ref)) {
            const failRes = {
              ok: false,
              stepIndex,
              error: "ref expirada — refaça o snapshot",
              staleRefs: [step.ref],
              resultsParciais: results,
            };
            if (returnMode === "full") {
              failRes.snapshot = await handleCmd({ cmd: "snapshot", args: { tabId: tab.id, textMaxChars: a.textMaxChars } });
            } else if (returnMode === "diff" && beforeSnap) {
              const afterSnap = await handleCmd({ cmd: "snapshot", args: { tabId: tab.id, textMaxChars: a.textMaxChars } });
              failRes.diff = computeDiff(beforeSnap, afterSnap);
            }
            return failRes;
          }
          locator = tabRefMap.get(step.ref);
          targetFrameId = locator.frameId;
        } else if (step.text || step.want) {
          if (tabRefMap && tabRefMap.size > 0) {
            const allCandidates = Array.from(tabRefMap.entries()).map(([r, loc]) => ({ ref: r, ...loc }));
            const matchRes = resolveCandidates({ ...step, exact: step.exact }, allCandidates);
            if (matchRes.ok && matchRes.candidate) {
              locator = matchRes.candidate;
              targetFrameId = locator.frameId;
            }
          }
        } else if (step.frameId != null) {
          targetFrameId = step.frameId;
        }

        let stepResult;

        if (step.op === "navigate") {
          await chrome.tabs.update(tab.id, { url: step.url });
          await waitComplete(tab.id, 15_000);
          stepResult = { ok: true, op: "navigate", url: step.url };
        } else if (step.op === "wait") {
          await new Promise((r) => setTimeout(r, step.ms ?? 500));
          stepResult = { ok: true, op: "wait", waitedMs: step.ms ?? 500 };
        } else if (step.op === "watch") {
          const watchRes = await executeWatch(tab, {
            ...step,
            frame: targetFrameId,
          });
          // Timeout de watch NÃO é erro fatal do lote: segue os próximos steps
          stepResult = {
            ok: watchRes.ok,
            op: "watch",
            matched: watchRes.matched,
            waitedMs: watchRes.waitedMs,
            budgetMs: watchRes.budgetMs,
          };
          results.push({
            stepIndex,
            ...stepResult,
          });
          continue;
        } else if (step.op === "waitFor") {
          const { result: waitRes } = await runInTab(
            { frame: targetFrameId },
            tab,
            waitForInPage,
            [{ selector: step.selector, text: step.text, timeoutMs: step.ms ?? 5000 }],
          );
          if (!waitRes || !waitRes.found) {
            stepResult = { notFound: true, error: "timeout esperando elemento ou texto", tried: step.selector || step.text };
          } else {
            stepResult = { ok: true, op: "waitFor", found: waitRes.found };
          }
        } else if (step.op === "upload") {
          const sel = step.selector || (locator ? locator.cssPath : 'input[type="file"]');
          try {
            const upRes = await cdp.trustedUpload(tab.id, {
              frameId: targetFrameId,
              selector: sel,
              files: step.files,
            });
            stepResult = { ok: true, op: "upload", files: step.files, ...upRes };
          } catch (e) {
            stepResult = { notFound: true, error: String(e?.message ?? e), tried: sel };
          }
        } else if (step.op === "drag") {
          let fromPt = step.from && typeof step.from.x === "number" ? step.from : null;
          let toPt = step.to && typeof step.to.x === "number" ? step.to : null;

          if (!fromPt && step.from) {
            let fromTarget = { frameId: targetFrameId };
            if (typeof step.from === "string") {
              if (tabRefMap && tabRefMap.has(step.from)) {
                const loc = tabRefMap.get(step.from);
                fromTarget = { frameId: loc.frameId, ...loc };
              } else {
                fromTarget.selector = step.from;
              }
            } else if (step.from.ref && tabRefMap && tabRefMap.has(step.from.ref)) {
              const loc = tabRefMap.get(step.from.ref);
              fromTarget = { frameId: loc.frameId, ...loc };
            } else {
              fromTarget = { ...fromTarget, ...step.from };
            }
            try {
              fromPt = await cdp.resolvePoint(tab.id, fromTarget);
            } catch {}
          }

          if (!toPt && step.to) {
            let toTarget = { frameId: targetFrameId };
            if (typeof step.to === "string") {
              if (tabRefMap && tabRefMap.has(step.to)) {
                const loc = tabRefMap.get(step.to);
                toTarget = { frameId: loc.frameId, ...loc };
              } else {
                toTarget.selector = step.to;
              }
            } else if (step.to.ref && tabRefMap && tabRefMap.has(step.to.ref)) {
              const loc = tabRefMap.get(step.to.ref);
              toTarget = { frameId: loc.frameId, ...loc };
            } else {
              toTarget = { ...toTarget, ...step.to };
            }
            try {
              toPt = await cdp.resolvePoint(tab.id, toTarget);
            } catch {}
          }

          if (fromPt && toPt) {
            try {
              await cdp.trustedDrag(tab.id, { from: fromPt, to: toPt, humanize });
              stepResult = { ok: true, op: "drag", from: fromPt, to: toPt, via: "cdp-trusted" };
            } catch (cdpErr) {
              const { result: execRes } = await injectSingle(tab, targetFrameId, applyStep, [
                { op: "drag", ...step, tried: step.ref || step.selector },
              ]);
              stepResult = execRes || { ok: false, error: String(cdpErr?.message ?? cdpErr) };
            }
          } else {
            const { result: execRes } = await injectSingle(tab, targetFrameId, applyStep, [
              { op: "drag", ...step, tried: step.ref || step.selector },
            ]);
            stepResult = execRes || { notFound: true, error: "pontos de drag não encontrados", tried: step.ref || step.selector };
          }
        } else if (step.op === "click") {
          let pt = null;
          try {
            pt = await cdp.resolvePoint(tab.id, {
              frameId: targetFrameId,
              locator,
              cssPath: locator ? locator.cssPath : step.selector,
              selector: step.selector,
              id: locator ? locator.id : step.id,
              exact: step.exact,
            });
          } catch {}

          if (pt) {
            try {
              await cdp.trustedClick(tab.id, { x: pt.x, y: pt.y, humanize, clicks: step.clicks });
              if (step.once) {
                try {
                  await injectSingle(tab, targetFrameId, (css) => {
                    const el = document.querySelector(css);
                    if (el) {
                      el.disabled = true;
                      el.setAttribute("disabled", "true");
                    }
                  }, [locator ? locator.cssPath : step.selector]);
                } catch {}
              }
              stepResult = { ok: true, op: "click", clicked: true, x: pt.x, y: pt.y, via: "cdp-trusted" };
            } catch (cdpErr) {
              const stepPayload = {
                ...step,
                locator,
                cssPath: locator ? locator.cssPath : step.selector,
              };
              const { result: execRes } = await injectSingle(tab, targetFrameId, applyStep, [stepPayload]);
              stepResult = execRes || { notFound: true, error: "sem resposta da injeção", tried: step.ref || step.selector };
            }
          } else {
            const stepPayload = {
              ...step,
              locator,
              cssPath: locator ? locator.cssPath : step.selector,
            };
            const { result: execRes } = await injectSingle(tab, targetFrameId, applyStep, [stepPayload]);
            stepResult = execRes || { notFound: true, error: "sem resposta da injeção", tried: step.ref || step.selector };
          }
        } else if (step.op === "type") {
          let pt = null;
          if (locator || step.selector) {
            try {
              pt = await cdp.resolvePoint(tab.id, {
                frameId: targetFrameId,
                locator,
                cssPath: locator ? locator.cssPath : step.selector,
                selector: step.selector,
              });
            } catch {}
          }
          if (pt) {
            try {
              await cdp.trustedClick(tab.id, { x: pt.x, y: pt.y, humanize: false, clicks: 1 });
            } catch {}
          }
          try {
            await cdp.trustedType(tab.id, { text: step.text ?? step.textValue ?? "", humanize, wpm: step.wpm });
            stepResult = { ok: true, op: "type", textLength: String(step.text ?? step.textValue ?? "").length, via: "cdp-trusted" };
          } catch (cdpErr) {
            const stepPayload = {
              ...step,
              locator,
              cssPath: locator ? locator.cssPath : step.selector,
            };
            const { result: execRes } = await injectSingle(tab, targetFrameId, applyStep, [stepPayload]);
            stepResult = execRes || { notFound: true, error: "sem resposta da injeção", tried: step.ref || step.selector };
          }
        } else if (step.op === "press") {
          try {
            await cdp.trustedKey(tab.id, { key: step.key });
            stepResult = { ok: true, op: "press", key: step.key, via: "cdp-trusted" };
          } catch (cdpErr) {
            const stepPayload = {
              ...step,
              locator,
              cssPath: locator ? locator.cssPath : step.selector,
            };
            const { result: execRes } = await injectSingle(tab, targetFrameId, applyStep, [stepPayload]);
            stepResult = execRes || { notFound: true, error: "sem resposta da injeção", tried: step.key };
          }
        } else if (step.op === "scroll") {
          try {
            await cdp.trustedScroll(tab.id, { ...step, humanize });
            stepResult = { ok: true, op: "scroll", via: "cdp-trusted" };
          } catch (cdpErr) {
            const stepPayload = {
              ...step,
              locator,
              cssPath: locator ? locator.cssPath : step.selector,
            };
            const { result: execRes } = await injectSingle(tab, targetFrameId, applyStep, [stepPayload]);
            stepResult = execRes || { notFound: true, error: "sem resposta da injeção", tried: step.amount };
          }
        } else if (step.op === "fill") {
          const stepPayload = {
            ...step,
            locator,
            cssPath: locator ? locator.cssPath : step.selector,
          };
          const { result: execRes } = await injectSingle(tab, targetFrameId, applyStep, [stepPayload]);
          stepResult = execRes || { notFound: true, error: "sem resposta da injeção", tried: step.ref || step.selector };
          if (stepResult && stepResult.ok && humanize && step.value && typeof step.value === "string" && step.value.length > 0) {
            try {
              const lastChar = step.value[step.value.length - 1];
              await cdp.trustedType(tab.id, { text: lastChar, humanize: false });
            } catch {}
          }
        } else {
          const stepPayload = {
            ...step,
            locator,
            cssPath: locator ? locator.cssPath : step.selector,
          };
          const { result: execRes } = await injectSingle(tab, targetFrameId, applyStep, [stepPayload]);
          stepResult = execRes || { notFound: true, error: "sem resposta da injeção", tried: step.ref || step.selector };
        }

        if (stepResult.notFound || stepResult.ok === false) {
          const failRes = {
            ok: false,
            stepIndex,
            error: stepResult.notFound
              ? `Elemento não encontrado: ${stepResult.tried || step.ref || step.selector}`
              : (stepResult.error || "falha ao executar passo"),
            resultsParciais: results,
          };
          if (returnMode === "full") {
            failRes.snapshot = await handleCmd({ cmd: "snapshot", args: { tabId: tab.id, textMaxChars: a.textMaxChars } });
          } else if (returnMode === "diff" && beforeSnap) {
            const afterSnap = await handleCmd({ cmd: "snapshot", args: { tabId: tab.id, textMaxChars: a.textMaxChars } });
            failRes.diff = computeDiff(beforeSnap, afterSnap);
          }
          return failRes;
        }

        const waitPlan = planAutoWait(step);
        if (waitPlan.waitLoad) {
          try {
            await injectSingle(tab, targetFrameId, (settleMs) => {
              return new Promise((resolve) => {
                requestAnimationFrame(() => {
                  requestAnimationFrame(() => {
                    setTimeout(resolve, settleMs);
                  });
                });
              });
            }, [waitPlan.settleMs]);
          } catch {}

          if (humanize) {
            await new Promise((r) => setTimeout(r, 150 + Math.random() * 250));
          }
        }

        results.push({
          stepIndex,
          op: step.op,
          ok: true,
          ...stepResult,
        });
      }

      const out = { ok: true, results };
      if (returnMode === "full") {
        out.snapshot = await handleCmd({ cmd: "snapshot", args: { tabId: tab.id, textMaxChars: a.textMaxChars } });
      } else if (returnMode === "diff") {
        const afterSnap = await handleCmd({ cmd: "snapshot", args: { tabId: tab.id, textMaxChars: a.textMaxChars } });
        out.diff = computeDiff(beforeSnap, afterSnap);
      }
      return out;
    }

    case "extract": {
      const tab = await resolveTab(a.tabId);
      const frameIds = await resolveFrameIds(a, tab.id);
      const { result } = await injectSingle(tab, frameIds[0], collectExtract, [a]);
      return result || { items: {}, rows: [], counts: { items: 0, rows: 0 } };
    }

    case "save": {
      const tab = await resolveTab(a.tabId);
      const cleanTitle = (tab.title || "pagina")
        .trim()
        .replace(/[^a-zA-Z0-9_\u00C0-\u017F-]+/g, "_")
        .slice(0, 60);

      switch (a.kind) {
        case "html": {
          const { result } = await injectSingle(tab, 0, () => {
            const full = document.documentElement.outerHTML;
            const max = 5 * 1024 * 1024;
            return full.length > max ? full.slice(0, max) : full;
          }, []);
          return {
            kind: "html",
            data: result || "",
            mimeType: "text/html",
            filenameSuggestion: `${cleanTitle}.html`,
          };
        }
        case "pdf": {
          const base64 = await cdp.printToPDF(tab.id, a);
          return {
            kind: "pdf",
            data: base64,
            mimeType: "application/pdf",
            filenameSuggestion: `${cleanTitle}.pdf`,
          };
        }
        case "screenshot": {
          const shot = await handleCmd({ cmd: "screenshot", args: { ...a, tabId: tab.id } });
          return {
            kind: "screenshot",
            data: shot.data,
            mimeType: shot.mimeType || "image/png",
            filenameSuggestion: `${cleanTitle}.${shot.mimeType?.includes("jpeg") ? "jpg" : "png"}`,
          };
        }
        case "mhtml": {
          const mhtml = await cdp.captureMHTML(tab.id);
          return {
            kind: "mhtml",
            data: mhtml,
            mimeType: "multipart/related",
            filenameSuggestion: `${cleanTitle}.mhtml`,
          };
        }
        default:
          throw new Error("tipo de save desconhecido: " + a.kind);
      }
    }

    case "input": {
      const tab = await resolveTab(a.tabId);
      return cdp.dispatchInput(tab.id, a);
    }

    default:
      throw new Error("comando desconhecido: " + msg.cmd);
  }
}

// Gravação de console e rede + avaliação via chrome.debugger (CDP por aba).
// O Brave mostra o aviso amarelo de "depuração" enquanto anexado — intencional (transparência).

const state = new Map(); // tabId -> { attached, note, console: {...}, network: {...} }

function freshState() {
  return {
    attached: false,
    note: null,
    console: { recording: false, entries: [], next: 0 },
    network: { recording: false, captureBody: false, entries: [], next: 0, byRequest: new Map() },
  };
}

export function getState(tabId) {
  let st = state.get(tabId);
  if (!st) {
    st = freshState();
    state.set(tabId, st);
  }
  return st;
}

function trim(list, max) {
  while (list.length > max) list.shift();
}

export async function ensureAttached(tabId) {
  const st = getState(tabId);
  if (st.attached) return st;
  await chrome.debugger.attach({ tabId }, "1.3");
  st.attached = true;
  st.note = null;
  await chrome.debugger.sendCommand({ tabId }, "Runtime.enable");
  await chrome.debugger.sendCommand({ tabId }, "Log.enable");
  await chrome.debugger.sendCommand({ tabId }, "Network.enable", { maxPostDataSize: 131072 });
  return st;
}

export async function maybeDetach(tabId) {
  const st = state.get(tabId);
  if (!st || !st.attached) return;
  if (st.console.recording || st.network.recording) return;
  try {
    await chrome.debugger.detach({ tabId });
  } catch {
    /* já desanexado */
  }
  st.attached = false;
}

chrome.debugger.onDetach.addListener((source) => {
  const tabId = source?.tabId;
  if (tabId === undefined) return;
  const st = state.get(tabId);
  if (!st) return;
  st.attached = false;
  st.note = "depurador desanexado (alguém cancelou pelo aviso do navegador)";
  st.console.recording = false;
  st.network.recording = false;
});

chrome.debugger.onEvent.addListener((source, method, params) => {
  const tabId = source?.tabId;
  if (tabId === undefined) return;
  const st = state.get(tabId);
  if (!st) return;

  if (method === "Runtime.consoleAPICalled" && st.console.recording) {
    st.console.entries.push({
      i: st.console.next++,
      ts: params.timestamp ?? Date.now(),
      level: params.type || "log",
      text: argsText(params.args),
    });
    trim(st.console.entries, 500);
  } else if (method === "Log.entryAdded" && st.console.recording) {
    st.console.entries.push({
      i: st.console.next++,
      ts: Date.now(),
      level: params.entry?.level || "log",
      text: String(params.entry?.text ?? "").slice(0, 500),
      url: params.entry?.url,
    });
    trim(st.console.entries, 500);
  } else if (method === "Network.requestWillBeSent" && st.network.recording) {
    const entry = {
      i: st.network.next++,
      ts: params.timestamp,
      method: params.request?.method,
      url: params.request?.url,
      status: null,
      mimeType: null,
      body: null,
    };
    if (st.network.captureBody && params.request?.postData) {
      entry.postData = String(params.request.postData).slice(0, 50_000);
    }
    st.network.byRequest.set(params.requestId, entry);
    st.network.entries.push(entry);
    trim(st.network.entries, 300);
  } else if (method === "Network.responseReceived") {
    const entry = st.network.byRequest.get(params.requestId);
    if (entry) {
      entry.status = params.response?.status ?? null;
      entry.mimeType = params.response?.mimeType ?? null;
    }
  } else if (method === "Network.loadingFinished") {
    const entry = st.network.byRequest.get(params.requestId);
    if (entry && st.network.recording && st.network.captureBody) {
      chrome.debugger
        .sendCommand({ tabId }, "Network.getResponseBody", { requestId: params.requestId })
        .then((r) => {
          if (r?.body) {
            const body = r.base64Encoded ? atob(r.body) : r.body;
            entry.body = body.slice(0, 100_000);
          }
        })
        .catch(() => {
          /* corpo indisponível (cache/streaming) */
        });
    }
  } else if (method === "Network.loadingFailed") {
    const entry = st.network.byRequest.get(params.requestId);
    if (entry) {
      entry.status = -1;
      entry.error = params.errorText;
    }
  }
});

function argsText(args) {
  return (args ?? [])
    .map((a) => {
      if (a.value !== undefined) {
        return typeof a.value === "string" ? a.value : JSON.stringify(a.value);
      }
      return a.description ?? a.type ?? "";
    })
    .join(" ")
    .slice(0, 500);
}

function since(list, sinceIndex, max) {
  const filtered = sinceIndex != null ? list.filter((e) => e.i >= sinceIndex) : list;
  return filtered.slice(-max);
}

// ---------- API pública ----------

export async function startConsole(tabId) {
  const st = await ensureAttached(tabId);
  st.console.recording = true;
  return { recording: true };
}

export async function stopConsole(tabId) {
  const st = getState(tabId);
  st.console.recording = false;
  await maybeDetach(tabId);
  return { recording: false, note: st.note };
}

export function getConsole(tabId, sinceIndex, maxEntries) {
  const st = state.get(tabId);
  if (!st) return { entries: [], recording: false };
  return {
    entries: since(st.console.entries, sinceIndex, maxEntries ?? 100),
    recording: st.console.recording,
    note: st.note,
  };
}

export function clearConsole(tabId) {
  const st = getState(tabId);
  st.console.entries = [];
  st.console.next = 0;
  return { cleared: true };
}

export async function startNetwork(tabId, captureBody) {
  const st = await ensureAttached(tabId);
  st.network.recording = true;
  st.network.captureBody = captureBody === true;
  return { recording: true, captureBody: st.network.captureBody };
}

export async function stopNetwork(tabId) {
  const st = getState(tabId);
  st.network.recording = false;
  await maybeDetach(tabId);
  return { recording: false, note: st.note };
}

export function getNetwork(tabId, { includeBody, maxEntries }) {
  const st = state.get(tabId);
  if (!st) return { entries: [], recording: false };
  const entries = since(st.network.entries, null, maxEntries ?? 50).map((e) => {
    if (!includeBody) {
      const { body, postData, ...rest } = e;
      return { ...rest, hasBody: body != null || postData != null };
    }
    return e;
  });
  return { entries, recording: st.network.recording, note: st.note };
}

export function clearNetwork(tabId) {
  const st = getState(tabId);
  st.network.entries = [];
  st.network.next = 0;
  st.network.byRequest = new Map();
  return { cleared: true };
}

/** Avalia JS via CDP — funciona mesmo quando o CSP da página bloqueia eval no main world. */
export async function evalViaDebugger(tabId, expression) {
  await ensureAttached(tabId);
  try {
    const r = await chrome.debugger.sendCommand({ tabId }, "Runtime.evaluate", {
      expression,
      returnByValue: true,
      awaitPromise: true,
    });
    if (r?.exceptionDetails) {
      return {
        ok: false,
        error: r.exceptionDetails.exception?.description ?? r.exceptionDetails.text ?? "erro na expressão",
      };
    }
    return { ok: true, value: r?.result?.value ?? null };
  } finally {
    await maybeDetach(tabId);
  }
}

const IGNORED_DOMAINS = [
  "google-analytics.com",
  "googletagmanager.com",
  "doubleclick.net",
  "facebook.com",
  "facebook.net",
  "connect.facebook.net",
  "sentry.io",
  "datadoghq.com",
  "browser-intake-datadoghq.com",
  "hotjar.com",
  "clarity.ms",
  "segment.io",
  "mixpanel.com",
  "intercom.io",
  "amplitude.com",
  "cloudflareinsights.com",
  "statsig.com",
  "nr-data.net",
  "newrelic.com",
  "fullstory.com",
  "bat.bing.com",
  "telemetry",
  "analytics",
  "tracking",
];

function isIgnoredUrl(url) {
  if (!url) return true;
  const lower = url.toLowerCase();
  return IGNORED_DOMAINS.some((d) => lower.includes(d));
}

/** Retorna respostas de API JSON recentes e relevantes, ignorando telemetria e ruído. */
export function getApiData(tabId, { filter, maxEntries }) {
  const st = state.get(tabId);
  const max = maxEntries ?? 5;
  if (!st) {
    return {
      recording: false,
      count: 0,
      entries: [],
      note: "Captura de rede não inicializada nesta aba.",
    };
  }

  const apiEntries = [];
  for (let i = st.network.entries.length - 1; i >= 0; i--) {
    const e = st.network.entries[i];
    if (apiEntries.length >= max) break;
    if (isIgnoredUrl(e.url)) continue;
    if (filter && !String(e.url || "").toLowerCase().includes(filter.toLowerCase())) continue;

    const mime = String(e.mimeType || "").toLowerCase();
    const isJsonMime = mime.includes("json") || mime.includes("javascript");
    const isJsonUrl =
      /\/(api|v\d+|graphql|rest|query|search|feed|data)(\/|\?|$)/i.test(e.url || "") ||
      /\.json(\?|$)/i.test(e.url || "");
    const bodyStr = typeof e.body === "string" ? e.body.trim() : "";
    const isJsonBody = bodyStr.startsWith("{") || bodyStr.startsWith("[");

    if (isJsonMime || isJsonUrl || isJsonBody) {
      let parsed = null;
      let isParseable = false;
      if (bodyStr) {
        try {
          parsed = JSON.parse(bodyStr);
          isParseable = true;
        } catch {
          parsed = bodyStr;
        }
      }

      apiEntries.push({
        i: e.i,
        ts: e.ts,
        method: e.method,
        url: e.url,
        status: e.status,
        mimeType: e.mimeType,
        hasBody: e.body != null,
        data: parsed,
        isParseable,
        sizeChars: bodyStr.length,
      });
    }
  }

  return {
    recording: st.network.recording,
    captureBody: st.network.captureBody,
    count: apiEntries.length,
    entries: apiEntries,
    note: st.note,
  };
}

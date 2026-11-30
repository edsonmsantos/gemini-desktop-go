// extension/cdp.js
// Wrappers do chrome.debugger (CDP) para captura de tela em background, PDF, mhtml e motor trusted.

import { ensureAttached, maybeDetach } from "./recorder.js";
import { typingPlan, mousePath } from "./logic.js";

const legacyKeyCode = (key) => {
  const map = {
    Enter: 13, Escape: 27, Tab: 9, Backspace: 8, Delete: 46,
    ArrowLeft: 37, ArrowUp: 38, ArrowRight: 39, ArrowDown: 40,
    Home: 36, End: 35, PageUp: 33, PageDown: 34, Space: 32,
  };
  if (map[key]) return map[key];
  if (/^[a-zA-Z]$/.test(key)) return key.toUpperCase().charCodeAt(0);
  if (/^[0-9]$/.test(key)) return 48 + Number(key);
  return 0;
};

const keyCodeStr = (key) => {
  if (key.length === 1 && /^[a-zA-Z]$/.test(key)) return "Key" + key.toUpperCase();
  if (key.length === 1 && /^[0-9]$/.test(key)) return "Digit" + key;
  return key;
};

/**
 * Page.captureScreenshot: captura viewport ou fullPage (captureBeyondViewport) via CDP.
 */
export async function captureTab(tabId, opts = {}) {
  await ensureAttached(tabId);
  await chrome.debugger.sendCommand({ tabId }, "Page.enable");
  const format = opts.format === "jpeg" || opts.format === "jpg" ? "jpeg" : "png";
  const params = { format };
  if (format === "jpeg" && opts.quality != null) {
    params.quality = opts.quality;
  }
  if (opts.fullPage) {
    params.captureBeyondViewport = true;
  }
  const res = await chrome.debugger.sendCommand({ tabId }, "Page.captureScreenshot", params);
  await maybeDetach(tabId);
  return res.data;
}

/**
 * Emulation.setDeviceMetricsOverride: altera viewport ou faz reset com width/height 0.
 */
export async function setViewport(tabId, opts = {}) {
  await ensureAttached(tabId);
  const reset = Boolean(opts.reset || (!opts.width && !opts.height));
  const width = reset ? 0 : Math.max(0, Math.round(Number(opts.width || 0)));
  const height = reset ? 0 : Math.max(0, Math.round(Number(opts.height || 0)));
  const mobile = reset ? false : Boolean(opts.mobile);
  const deviceScaleFactor = reset ? 0 : Number(opts.deviceScaleFactor ?? 1);

  await chrome.debugger.sendCommand({ tabId }, "Emulation.setDeviceMetricsOverride", {
    width,
    height,
    deviceScaleFactor,
    mobile,
  });
  await maybeDetach(tabId);
}

/**
 * Page.printToPDF: gera representação base64 em PDF da página.
 */
export async function printToPDF(tabId, opts = {}) {
  await ensureAttached(tabId);
  await chrome.debugger.sendCommand({ tabId }, "Page.enable");
  const params = {
    printBackground: true,
    preferCSSPageSize: true,
    ...(opts || {}),
  };
  const res = await chrome.debugger.sendCommand({ tabId }, "Page.printToPDF", params);
  await maybeDetach(tabId);
  return res.data;
}

/**
 * Page.captureSnapshot: captura snapshot MHTML da página.
 */
export async function captureMHTML(tabId) {
  await ensureAttached(tabId);
  await chrome.debugger.sendCommand({ tabId }, "Page.enable");
  const res = await chrome.debugger.sendCommand({ tabId }, "Page.captureSnapshot", { format: "mhtml" });
  await maybeDetach(tabId);
  return res.data;
}

/**
 * Resolve as coordenadas centrais de um elemento para eventos CDP na viewport principal.
 * Se frameId ≠ 0, soma os offsets dos ancestrais até o frame 0 (cap 5).
 */
export async function resolvePoint(tabId, target = {}) {
  const frameId = target.frameId ?? 0;
  const [res] = await chrome.scripting.executeScript({
    target: { tabId, frameIds: [frameId] },
    func: (opts) => {
      const norm = (s) => String(s ?? "").replace(/\s+/g, " ").trim().toLowerCase();
      let el = null;
      if (opts.id) {
        el = document.getElementById(opts.id);
      }
      if (!el && opts.cssPath) {
        try { el = document.querySelector(opts.cssPath); } catch {}
      }
      if (!el && opts.selector) {
        try { el = document.querySelector(opts.selector); } catch {}
      }
      if (!el && (opts.text || opts.want || opts.locator?.text40)) {
        const want = norm(opts.text || opts.want || opts.locator?.text40);
        const exact = Boolean(opts.exact);
        const all = Array.from(document.querySelectorAll(opts.locator?.tag || "*"));
        for (const candidate of all) {
          const t = norm(candidate.getAttribute("aria-label") || candidate.innerText || candidate.value || "");
          if (exact ? t === want : (t.includes(want) || want.includes(t))) {
            el = candidate;
            break;
          }
        }
      }
      if (!el) return null;
      try {
        el.scrollIntoView({ block: "center", inline: "center" });
      } catch {}
      const r = el.getBoundingClientRect();
      return {
        x: Math.round(r.left + r.width / 2),
        y: Math.round(r.top + r.height / 2),
        width: Math.round(r.width),
        height: Math.round(r.height),
      };
    },
    args: [target],
  });

  const pt = res?.result;
  if (!pt) return null;

  if (frameId !== 0) {
    try {
      const allFrames = await chrome.webNavigation.getAllFrames({ tabId });
      let curFrameId = frameId;
      let depth = 0;
      while (curFrameId !== 0 && depth < 5) {
        const fr = allFrames.find((f) => f.frameId === curFrameId);
        if (!fr || fr.parentFrameId == null) break;
        const parentId = fr.parentFrameId;

        const [iframeRes] = await chrome.scripting.executeScript({
          target: { tabId, frameIds: [parentId] },
          func: (childUrl) => {
            const iframes = Array.from(document.querySelectorAll("iframe, frame"));
            for (const ifr of iframes) {
              try {
                if (ifr.src && childUrl && ifr.src.includes(childUrl)) {
                  const r = ifr.getBoundingClientRect();
                  return { left: Math.round(r.left), top: Math.round(r.top) };
                }
              } catch {}
            }
            if (iframes.length === 1) {
              const r = iframes[0].getBoundingClientRect();
              return { left: Math.round(r.left), top: Math.round(r.top) };
            }
            return { left: 0, top: 0 };
          },
          args: [fr.url],
        });

        const offset = iframeRes?.result;
        if (offset) {
          pt.x += offset.left;
          pt.y += offset.top;
        }

        curFrameId = parentId;
        depth++;
      }
    } catch {}
  }

  return pt;
}

/**
 * Click trusted via CDP Input.
 */
export async function trustedClick(tabId, params = {}) {
  await ensureAttached(tabId);
  const x = params.x ?? 0;
  const y = params.y ?? 0;
  const clicks = params.clicks ?? 1;
  const humanize = params.humanize !== false;
  const button = params.button || "left";

  if (humanize) {
    const from = {
      x: Math.max(0, x - Math.round(40 + Math.random() * 40)),
      y: Math.max(0, y - Math.round(30 + Math.random() * 30)),
    };
    const path = mousePath(from, { x, y }, { steps: 4 });
    for (const pt of path) {
      await chrome.debugger.sendCommand({ tabId }, "Input.dispatchMouseEvent", {
        type: "mouseMoved",
        x: pt.x,
        y: pt.y,
      });
      await new Promise((r) => setTimeout(r, 12));
    }
    await new Promise((r) => setTimeout(r, 80 + Math.random() * 100));
  }

  for (let c = 1; c <= clicks; c++) {
    await chrome.debugger.sendCommand({ tabId }, "Input.dispatchMouseEvent", {
      type: "mousePressed",
      x,
      y,
      button,
      clickCount: c,
      pointerType: "mouse",
    });
    const downTime = humanize ? 45 + Math.random() * 45 : 10;
    await new Promise((r) => setTimeout(r, downTime));

    await chrome.debugger.sendCommand({ tabId }, "Input.dispatchMouseEvent", {
      type: "mouseReleased",
      x,
      y,
      button,
      clickCount: c,
      pointerType: "mouse",
    });

    if (c < clicks) {
      const doubleClickWait = humanize ? 40 + Math.random() * 40 : 10;
      await new Promise((r) => setTimeout(r, doubleClickWait));
    }
  }

  await maybeDetach(tabId);
  return { ok: true, x, y, clicks, via: "cdp-trusted" };
}

/**
 * Digitação trusted via CDP Input com cadência humana.
 */
export async function trustedType(tabId, params = {}) {
  await ensureAttached(tabId);
  const text = String(params.text ?? "");
  const humanize = params.humanize !== false;
  const wpm = params.wpm || 45;
  const plan = params.plan || typingPlan(text, { humanize, wpm });

  for (const item of plan) {
    if (item.type === "char") {
      const char = item.char;
      if (char.charCodeAt(0) > 127) {
        await chrome.debugger.sendCommand({ tabId }, "Input.insertText", { text: char });
      } else {
        const vk = legacyKeyCode(char);
        const code = keyCodeStr(char);
        await chrome.debugger.sendCommand({ tabId }, "Input.dispatchKeyEvent", {
          type: "rawKeyDown",
          key: char,
          code,
          windowsVirtualKeyCode: vk,
          text: char,
          unmodifiedText: char,
        });
        await chrome.debugger.sendCommand({ tabId }, "Input.dispatchKeyEvent", {
          type: "keyUp",
          key: char,
          code,
          windowsVirtualKeyCode: vk,
        });
      }
      if (item.delayMs > 0) {
        await new Promise((r) => setTimeout(r, item.delayMs));
      }
    } else if (item.type === "chunk") {
      await chrome.debugger.sendCommand({ tabId }, "Input.insertText", { text: item.text });
      if (item.delayMs > 0) {
        await new Promise((r) => setTimeout(r, item.delayMs));
      }
    }
  }

  await maybeDetach(tabId);
  return { ok: true, textLength: text.length, via: "cdp-trusted" };
}

/**
 * Tecla trusted via CDP Input.
 */
export async function trustedKey(tabId, params = {}) {
  await ensureAttached(tabId);
  const key = params.key;
  const vk = legacyKeyCode(key);
  const code = keyCodeStr(key);
  await chrome.debugger.sendCommand({ tabId }, "Input.dispatchKeyEvent", {
    type: "rawKeyDown",
    key,
    code,
    windowsVirtualKeyCode: vk,
  });
  await chrome.debugger.sendCommand({ tabId }, "Input.dispatchKeyEvent", {
    type: "keyUp",
    key,
    code,
    windowsVirtualKeyCode: vk,
  });
  await maybeDetach(tabId);
  return { ok: true, key, via: "cdp-trusted" };
}

/**
 * Rolagem trusted via CDP Input (mouseWheel).
 */
export async function trustedScroll(tabId, params = {}) {
  await ensureAttached(tabId);
  const x = params.x ?? 100;
  const y = params.y ?? 100;
  let dx = params.dx ?? 0;
  let dy = params.dy ?? (params.amount ?? 300);
  if (params.direction === "up") dy = -Math.abs(dy);
  else if (params.direction === "down") dy = Math.abs(dy);

  const humanize = params.humanize !== false;
  if (humanize && Math.abs(dy) > 100) {
    const steps = 4;
    const stepDy = Math.round(dy / steps);
    const stepDx = Math.round(dx / steps);
    for (let i = 0; i < steps; i++) {
      await chrome.debugger.sendCommand({ tabId }, "Input.dispatchMouseEvent", {
        type: "mouseWheel",
        x,
        y,
        deltaX: stepDx,
        deltaY: stepDy,
      });
      await new Promise((r) => setTimeout(r, 25 + Math.random() * 25));
    }
  } else {
    await chrome.debugger.sendCommand({ tabId }, "Input.dispatchMouseEvent", {
      type: "mouseWheel",
      x,
      y,
      deltaX: dx,
      deltaY: dy,
    });
  }

  await maybeDetach(tabId);
  return { ok: true, dx, dy, via: "cdp-trusted" };
}

/**
 * Drag and drop trusted via CDP Input.
 * NOTA: HTML5 draggable nativo escuta eventos sintéticos DragEvent;
 * para elementos com drag nativo HTML5, é fornecido fallback sintético.
 */
export async function trustedDrag(tabId, params = {}) {
  await ensureAttached(tabId);
  const from = params.from || { x: 0, y: 0 };
  const to = params.to || { x: 0, y: 0 };
  const humanize = params.humanize !== false;

  await chrome.debugger.sendCommand({ tabId }, "Input.dispatchMouseEvent", {
    type: "mouseMoved",
    x: from.x,
    y: from.y,
  });
  await new Promise((r) => setTimeout(r, humanize ? 50 : 10));

  await chrome.debugger.sendCommand({ tabId }, "Input.dispatchMouseEvent", {
    type: "mousePressed",
    x: from.x,
    y: from.y,
    button: "left",
    clickCount: 1,
    pointerType: "mouse",
  });
  await new Promise((r) => setTimeout(r, humanize ? 80 : 10));

  const path = mousePath(from, to, { steps: humanize ? 10 : 4 });
  for (const pt of path) {
    await chrome.debugger.sendCommand({ tabId }, "Input.dispatchMouseEvent", {
      type: "mouseMoved",
      x: pt.x,
      y: pt.y,
      button: "left",
      buttons: 1,
    });
    if (humanize) {
      await new Promise((r) => setTimeout(r, 18 + Math.random() * 15));
    }
  }

  await chrome.debugger.sendCommand({ tabId }, "Input.dispatchMouseEvent", {
    type: "mouseReleased",
    x: to.x,
    y: to.y,
    button: "left",
    clickCount: 1,
    pointerType: "mouse",
  });

  await maybeDetach(tabId);
  return { ok: true, from, to, via: "cdp-trusted" };
}

/**
 * Upload de arquivos via CDP DOM.setFileInputFiles.
 * Zona invisível ao site (sem eventos sintéticos).
 */
export async function trustedUpload(tabId, params = {}) {
  await ensureAttached(tabId);
  await chrome.debugger.sendCommand({ tabId }, "DOM.enable");

  const selector = params.selector || 'input[type="file"]';
  const files = Array.isArray(params.files) ? params.files : [params.files];

  let nodeId = null;
  const doc = await chrome.debugger.sendCommand({ tabId }, "DOM.getDocument", { depth: -1 });
  if (selector && doc?.root?.nodeId) {
    try {
      const queryRes = await chrome.debugger.sendCommand({ tabId }, "DOM.querySelector", {
        nodeId: doc.root.nodeId,
        selector,
      });
      nodeId = queryRes?.nodeId;
    } catch {}
  }

  if (!nodeId && selector) {
    try {
      const evalRes = await chrome.debugger.sendCommand({ tabId }, "Runtime.evaluate", {
        expression: `document.querySelector(${JSON.stringify(selector)})`,
      });
      if (evalRes?.result?.objectId) {
        const reqNode = await chrome.debugger.sendCommand({ tabId }, "DOM.requestNode", {
          objectId: evalRes.result.objectId,
        });
        nodeId = reqNode?.nodeId;
      }
    } catch {}
  }

  if (!nodeId) {
    await maybeDetach(tabId);
    throw new Error(`Elemento de upload não encontrado para seletor: ${selector}`);
  }

  await chrome.debugger.sendCommand({ tabId }, "DOM.setFileInputFiles", {
    files,
    nodeId,
  });

  await maybeDetach(tabId);
  return { ok: true, files, via: "cdp-dom" };
}

/**
 * DispatchInput legado: retrocompatibilidade completa com contratos anteriores.
 */
export async function dispatchInput(tabId, params = {}) {
  const op = params.op;
  switch (op) {
    case "click":
      return trustedClick(tabId, params);
    case "type":
      return trustedType(tabId, params);
    case "key":
      return trustedKey(tabId, params);
    case "scroll":
      return trustedScroll(tabId, params);
    default:
      throw new Error("operação de cdp input desconhecida: " + op);
  }
}

// Funções injetadas na página via chrome.scripting.executeScript.
// IMPORTANTE: cada função é serializada e roda no contexto da página —
// ela precisa ser totalmente autocontida (sem referências a escopo externo).

/** Extrai conteúdo legível da página (texto, links, estrutura). */
export function extractContent(opts) {
  const out = { meta: {}, text: "", headings: [], links: [] };
  let text = (document.body && document.body.innerText ? document.body.innerText : "")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
  if (text.length > opts.maxLength) {
    text =
      text.slice(0, opts.maxLength) +
      `\n…[texto truncado em ${opts.maxLength} de ${document.body.innerText.length} caracteres]`;
  }
  out.text = text;
  out.meta = {
    title: document.title || "",
    description:
      (document.querySelector('meta[name="description"]') || {}).content ||
      (document.querySelector('meta[property="og:description"]') || {}).content ||
      "",
    lang: document.documentElement.lang || "",
  };
  for (const h of document.querySelectorAll("h1, h2, h3")) {
    const t = (h.innerText || "").replace(/\s+/g, " ").trim();
    if (t) out.headings.push({ level: Number(h.tagName[1]), text: t.slice(0, 150) });
    if (out.headings.length >= 50) break;
  }
  if (opts.includeLinks) {
    const seen = new Set();
    for (const a of document.querySelectorAll("a[href]")) {
      let href;
      try {
        href = new URL(a.href, location.href).href;
      } catch {
        continue;
      }
      if (!/^https?:/i.test(href)) continue;
      const t = (a.innerText || "").replace(/\s+/g, " ").trim().slice(0, 120);
      const key = href + "|" + t;
      if (seen.has(key)) continue;
      seen.add(key);
      out.links.push({ href, text: t });
      if (out.links.length >= 100) break;
    }
  }
  return out;
}

/** HTML bruto da página, truncado. */
export function extractHtml(opts) {
  const full = document.documentElement.outerHTML;
  let html = full;
  let truncated = false;
  if (full.length > opts.maxLength) {
    html = full.slice(0, opts.maxLength);
    truncated = true;
  }
  return { html, truncated, totalLength: full.length };
}

/** Avalia expressão JS no main world; cai para o depurador se o CSP da página bloquear. */
export function evalInPage(expression) {
  return new Promise((resolve) => {
    try {
      const fn = new Function('"use strict"; return (async () => (' + expression + "))()");
      Promise.resolve(fn()).then(
        (value) => resolve({ ok: true, value: value === undefined ? null : value }),
        (e) => resolve({ ok: false, error: String((e && e.message) || e) }),
      );
    } catch (e) {
      // Erro de sintaxe/construct — sinaliza para o caller decidir (CSP x expressão inválida).
      resolve({ ok: false, syntaxError: String((e && e.message) || e) });
    }
  });
}

/** Espera até um seletor/texto aparecer (polling dentro do frame). Sempre resolve:
 * {found, url} — o caller decide se timeout é erro (permite varrer vários frames). */
export function waitForInPage(opts) {
  return new Promise((resolve) => {
    const deadline = Date.now() + opts.timeoutMs;
    const tick = () => {
      try {
        if (opts.selector && document.querySelector(opts.selector)) {
          resolve({ found: "selector", url: location.href });
          return;
        }
        if (opts.text && document.body && document.body.innerText.includes(opts.text)) {
          resolve({ found: "text", url: location.href });
          return;
        }
      } catch (e) {
        resolve({ found: false, invalidSelector: e.message, url: location.href });
        return;
      }
      if (Date.now() > deadline) {
        resolve({ found: false, url: location.href });
        return;
      }
      setTimeout(tick, 250);
    };
    tick();
  });
}

/** Extrai elementos interativos da viewport visível de forma enxuta e cria mapeamento efêmero. */
export function extractInteractives(opts) {
  opts = opts || {};
  const viewportOnly = opts.viewportOnly !== false;
  const maxLength = opts.maxLength || 80;

  const norm = (s) => String(s ?? "").replace(/\s+/g, " ").trim();

  const isVisible = (el) => {
    if (!el || !el.getBoundingClientRect) return false;
    const r = el.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0) return false;
    const s = window.getComputedStyle(el);
    if (s.visibility === "hidden" || s.display === "none" || s.opacity === "0") return false;
    if (viewportOnly) {
      if (r.bottom < 0 || r.top > window.innerHeight || r.right < 0 || r.left > window.innerWidth) {
        return false;
      }
    }
    return true;
  };

  const isModalOrDialog = (el) => {
    let cur = el;
    let depth = 0;
    while (cur && depth < 8) {
      if (cur.getAttribute) {
        const role = cur.getAttribute("role");
        if (role === "dialog" || role === "alertdialog") return true;
        const cls = String(cur.className || "").toLowerCase();
        if (cls.includes("modal") || cls.includes("popup") || cls.includes("dialog") || cls.includes("overlay")) return true;
      }
      try {
        const z = parseInt(window.getComputedStyle(cur).zIndex, 10);
        if (!isNaN(z) && z >= 1000) return true;
      } catch {}
      cur = cur.parentElement;
      depth++;
    }
    return false;
  };

  const query = "a[href], button, input, select, textarea, [role='button'], [role='link'], [role='checkbox'], [role='radio'], [role='tab'], [role='menuitem'], [role='switch'], [role='combobox'], [onclick], [contenteditable='true']";
  const elements = Array.from(document.querySelectorAll(query));

  // Coleta também nós com cursor: pointer no estilo computado
  const extras = document.querySelectorAll("div, span, li, p, td, tr, header, nav, svg");
  for (const el of extras) {
    if (elements.length >= 300) break;
    try {
      if (window.getComputedStyle(el).cursor === "pointer" && !elements.includes(el)) {
        elements.push(el);
      }
    } catch {}
  }

  window.__BRIDGE_INTERACTIVES = window.__BRIDGE_INTERACTIVES || new Map();
  window.__BRIDGE_INTERACTIVES.clear();

  const seen = new Set();
  const items = [];
  let nextId = 1;

  for (const el of elements) {
    if (!isVisible(el)) continue;

    // Se o elemento pai já for um botão/link coletado, usa o pai
    const parentContainer = el.parentElement ? el.parentElement.closest("button, a[href], select, [role='button']") : null;
    if (parentContainer && parentContainer !== el && elements.includes(parentContainer) && isVisible(parentContainer)) {
      continue;
    }

    if (seen.has(el)) continue;
    seen.add(el);

    const r = el.getBoundingClientRect();
    const tag = el.tagName.toLowerCase();
    const isModal = isModalOrDialog(el);

    let text = "";
    if (el.getAttribute("aria-label")) {
      text = norm(el.getAttribute("aria-label"));
    } else if (el.innerText) {
      text = norm(el.innerText);
    } else if (el.value !== undefined && tag === "input") {
      text = norm(el.value);
    } else if (el.getAttribute("placeholder")) {
      text = norm(el.getAttribute("placeholder"));
    } else if (el.getAttribute("title")) {
      text = norm(el.getAttribute("title"));
    } else if (el.getAttribute("alt")) {
      text = norm(el.getAttribute("alt"));
    }

    if (text.length > maxLength) {
      text = text.slice(0, maxLength) + "…";
    }

    const item = {
      targetId: nextId,
      tag,
      text: text || undefined,
      type: tag === "input" ? el.type || "text" : undefined,
      placeholder: tag === "input" || tag === "textarea" ? el.placeholder || undefined : undefined,
      value: (tag === "input" || tag === "textarea") && el.value ? norm(el.value).slice(0, 50) : undefined,
      href: tag === "a" && el.href ? el.getAttribute("href") || undefined : undefined,
      disabled: el.disabled || el.getAttribute("aria-disabled") === "true" || undefined,
      modal: isModal || undefined,
      rect: {
        x: Math.round(r.left),
        y: Math.round(r.top),
        w: Math.round(r.width),
        h: Math.round(r.height),
      },
    };

    window.__BRIDGE_INTERACTIVES.set(nextId, el);
    items.push(item);
    nextId++;
    if (items.length >= 150) break;
  }

  const lines = [
    `# Elementos Interativos (${items.length} detectados ${viewportOnly ? "na viewport" : "na página"})`,
    `Dimensões da tela: ${window.innerWidth}x${window.innerHeight}`,
    "",
  ];

  for (const it of items) {
    const parts = [`[${it.targetId}] <${it.tag}${it.type ? ` type="${it.type}"` : ""}>`];
    if (it.text) parts.push(`"${it.text}"`);
    if (it.placeholder) parts.push(`placeholder="${it.placeholder}"`);
    if (it.value) parts.push(`valor="${it.value}"`);
    if (it.href) parts.push(`href="${it.href}"`);
    if (it.modal) parts.push("(sobreposto/modal)");
    if (it.disabled) parts.push("[DESABILITADO]");
    lines.push(parts.join(" "));
  }

  return {
    count: items.length,
    viewport: { width: window.innerWidth, height: window.innerHeight },
    items,
    formattedText: lines.join("\n"),
  };
}

/** Injeta badges visuais flutuantes para Set-of-Mark (SoM). */
export function injectSoM(opts) {
  opts = opts || {};
  const items = opts.items || [];
  let container = document.getElementById("__bridge_som_container");
  if (container) container.remove();

  container = document.createElement("div");
  container.id = "__bridge_som_container";
  container.style.position = "fixed";
  container.style.top = "0";
  container.style.left = "0";
  container.style.width = "100vw";
  container.style.height = "100vh";
  container.style.pointerEvents = "none";
  container.style.zIndex = "2147483647";

  for (const item of items) {
    if (!item.rect || item.rect.w <= 0 || item.rect.h <= 0) continue;
    const badge = document.createElement("div");
    badge.textContent = String(item.targetId);
    badge.dataset.bridgeSomBadge = "true";
    badge.style.position = "fixed";
    badge.style.left = `${Math.max(0, item.rect.x)}px`;
    badge.style.top = `${Math.max(0, item.rect.y)}px`;
    badge.style.backgroundColor = "#ffd600";
    badge.style.color = "#000000";
    badge.style.fontFamily = "ui-monospace, SFMono-Regular, Menlo, monospace";
    badge.style.fontSize = "11px";
    badge.style.fontWeight = "800";
    badge.style.lineHeight = "1";
    badge.style.padding = "2px 4px";
    badge.style.borderRadius = "3px";
    badge.style.border = "1.5px solid #000000";
    badge.style.boxShadow = "0 1px 3px rgba(0,0,0,0.5)";
    badge.style.pointerEvents = "none";
    badge.style.userSelect = "none";
    container.appendChild(badge);
  }

  (document.body || document.documentElement).appendChild(container);
  return { ok: true, count: items.length };
}

/** Remove imediatamente as badges de Set-of-Mark do DOM. */
export function removeSoM() {
  const container = document.getElementById("__bridge_som_container");
  if (container) container.remove();
  const badges = document.querySelectorAll("[data-bridge-som-badge]");
  for (const b of badges) b.remove();
  return { ok: true };
}

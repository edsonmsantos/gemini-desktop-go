// extension/snapshot.js
// Funções injetadas no contexto da página para coleta de snapshot e extração estruturada.
// AUTOCONTIDAS: sem referências a escopo externo.

/**
 * Coleta snapshot compacto de um frame com elementos interativos e texto legível.
 */
export function collectSnapshot(opts) {
  opts = opts || {};
  const viewportOnly = opts.viewportOnly !== false;
  const maxLength = opts.maxLength || 60;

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

  const buildChain = (el) => {
    const chain = [];
    let cur = el;
    while (cur && cur.nodeType === 1 && cur !== document.documentElement) {
      const cTag = cur.tagName.toLowerCase();
      let nth = 1;
      let sib = cur.previousElementSibling;
      while (sib) {
        if (sib.tagName && sib.tagName.toLowerCase() === cTag) {
          nth++;
        }
        sib = sib.previousElementSibling;
      }
      chain.unshift({
        tag: cTag,
        nth,
        id: cur.id || undefined,
        dataTestId: cur.getAttribute("data-testid") || undefined,
      });
      if (cur === document.body) break;
      cur = cur.parentElement;
    }
    return chain;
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

  const seen = new Set();
  const interactives = [];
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
    const rawAria = el.getAttribute("aria-label");
    const ariaLabel = rawAria ? norm(rawAria) : undefined;
    const dataTestId = el.getAttribute("data-testid") || undefined;

    let text = "";
    if (ariaLabel) {
      text = ariaLabel;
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

    let hrefPath = undefined;
    if (tag === "a" && el.href) {
      try {
        const u = new URL(el.href, location.href);
        hrefPath = u.pathname + u.search + u.hash;
      } catch {
        hrefPath = el.getAttribute("href") || undefined;
      }
    }

    const item = {
      refKeyLocal: nextId++,
      tag,
      type: tag === "input" ? el.type || "text" : undefined,
      text: text || undefined,
      ariaLabel,
      dataTestId,
      placeholder: tag === "input" || tag === "textarea" ? el.placeholder || undefined : undefined,
      value: (tag === "input" || tag === "textarea") && el.value ? norm(el.value).slice(0, 30) : undefined,
      hrefPath,
      disabled: el.disabled || el.getAttribute("aria-disabled") === "true" || undefined,
      modal: isModal || undefined,
      rect: {
        x: Math.round(r.left),
        y: Math.round(r.top),
        w: Math.round(r.width),
        h: Math.round(r.height),
      },
      cssChain: buildChain(el),
      id: el.id || undefined,
    };

    interactives.push(item);
    if (interactives.length >= 150) break;
  }

  // Texto limpo do body
  let text = "";
  if (document.body && document.body.innerText) {
    text = document.body.innerText
      .replace(/\r\n/g, "\n")
      .replace(/\n{3,}/g, "\n\n")
      .trim();
  }

  return {
    interactives,
    text,
    textChars: text.length,
    viewport: { w: window.innerWidth, h: window.innerHeight },
  };
}

/**
 * Extração estruturada (spec e table) em um frame.
 */
export function collectExtract(opts) {
  opts = opts || {};
  // Normaliza spec: aceita array [{name, selector}] OU objeto {"nome": "seletor"}
  // (formato natural que agentes escrevem, ex.: {"resumo": "#resumo"}).
  let spec = opts.spec || [];
  if (!Array.isArray(spec) && spec && typeof spec === "object") {
    spec = Object.entries(spec).map(([name, selector]) =>
      typeof selector === "string" ? { name, selector } : { name, ...selector },
    );
  }
  const table = opts.table;

  const clip = (s, max) => {
    const str = String(s ?? "").trim();
    if (str.length <= max) return str;
    return str.slice(0, max) + "…";
  };

  const getAttrVal = (el, attr) => {
    if (!el) return null;
    let v = "";
    if (!attr || attr === "text") {
      v = el.innerText !== undefined ? el.innerText : el.textContent || "";
    } else if (attr === "html" || attr === "outerHTML") {
      v = el.outerHTML || "";
    } else if (attr === "innerHTML") {
      v = el.innerHTML || "";
    } else if (attr === "value" && "value" in el) {
      v = el.value || "";
    } else {
      v = el.getAttribute ? (el.getAttribute(attr) || "") : "";
    }
    return clip(v, 300);
  };

  // Suporta o pseudo-seletor ":has-text('texto')" (sintaxe comum escrita por LLMs,
  // estilo Playwright): base + filtro por texto do innerText. Retorna lista ou null
  // quando o seletor não usa o pseudo.
  const queryHasText = (selector) => {
    const m = String(selector).match(/^(.*?):has-text\((['"])([\s\S]+?)\2\)$/i);
    if (!m) return null;
    const base = m[1] || "body";
    const needle = String(m[3]).replace(/\s+/g, " ").trim().toLowerCase();
    return Array.from(document.querySelectorAll(base)).filter((el) => {
      const t = el.innerText !== undefined ? el.innerText : el.textContent || "";
      return t.replace(/\s+/g, " ").trim().toLowerCase().includes(needle);
    });
  };

  const items = {};
  for (const s of spec) {
    if (!s || !s.name || !s.selector) continue;
    const isAll = s.all === true;
    const hasTextList = queryHasText(s.selector);
    if (hasTextList) {
      const max = isAll ? s.max || 100 : 1;
      const list = hasTextList.slice(0, max);
      items[s.name] = isAll ? list.map((el) => getAttrVal(el, s.attr)) : (list[0] ? getAttrVal(list[0], s.attr) : null);
      continue;
    }
    if (isAll) {
      const max = s.max || 100;
      const list = Array.from(document.querySelectorAll(s.selector)).slice(0, max);
      items[s.name] = list.map((el) => getAttrVal(el, s.attr));
    } else {
      const el = document.querySelector(s.selector);
      items[s.name] = el ? getAttrVal(el, s.attr) : null;
    }
  }

  const rows = [];
  if (table && table.selector) {
    const rowEls = Array.from(document.querySelectorAll(table.selector)).slice(0, 500);
    const cols = table.columns || [];
    for (const rowEl of rowEls) {
      const rowObj = {};
      for (const col of cols) {
        if (!col || !col.name) continue;
        const cell = col.selector ? rowEl.querySelector(col.selector) : rowEl;
        rowObj[col.name] = cell ? getAttrVal(cell, col.attr) : null;
      }
      rows.push(rowObj);
    }
  }

  return {
    items,
    rows,
    counts: {
      items: Object.keys(items).length,
      rows: rows.length,
    },
  };
}

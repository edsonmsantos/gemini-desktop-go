// extension/logic.js
// Funções puras sem dependências de DOM (document/window).
// Importável pelo service worker e testável diretamente em Node.js.

/**
 * Gera refs estáveis de 5 chars base36 [a-z0-9] (sem colisão dentro da sessão).
 * Determinístico por contador + sufixo fixo por aba/sessão.
 */
export function makeRefAllocator(seedOrTabId) {
  let counter = 0;
  let suffix = "";

  if (typeof seedOrTabId === "number") {
    suffix = Math.abs(Math.floor(seedOrTabId) % 1296)
      .toString(36)
      .padStart(2, "0");
  } else if (typeof seedOrTabId === "string" && seedOrTabId.length > 0) {
    const clean = seedOrTabId.replace(/[^a-z0-9]/gi, "").toLowerCase();
    suffix = (clean + "00").slice(0, 2);
  } else {
    suffix = Math.floor(Math.random() * 1296)
      .toString(36)
      .padStart(2, "0");
  }

  const alloc = () => {
    // 3 chars base36 (0 a 46655) + 2 chars de sufixo = 5 chars
    const c = (counter++ % 46656).toString(36).padStart(3, "0");
    return `${c}${suffix}`;
  };

  alloc.next = alloc;
  alloc.reset = () => {
    counter = 0;
  };

  return alloc;
}

/**
 * Corta string sem quebrar surrogate pair (UTF-16) e anexa "…".
 */
export function clipChars(s, max) {
  if (s == null) return "";
  const str = String(s);
  if (max <= 0) return "";
  const codePoints = Array.from(str);
  if (codePoints.length <= max) return str;
  return codePoints.slice(0, max).join("") + "…";
}

/**
 * Retorna true se o id for gerado por frameworks (Radix, React 18 :r, Ember, UUID, Vue/Nuxt, Next.js).
 */
export function isUnstableId(id) {
  if (!id || typeof id !== "string") return false;
  return (
    /^radix-/i.test(id) ||
    /^:r/i.test(id) ||
    /^ember-?\d/i.test(id) ||
    /^[0-9a-f]{8}-[0-9a-f]{4}/i.test(id) ||
    /^__BVID|__next|:.*:/.test(id)
  );
}

/**
 * Retorna seletor CSS enxuto a partir da cadeia ancestral [{tag, nth, id?, dataTestId?}].
 * Cap de profundidade 8, ignora IDs instáveis e prefere data-testid quando disponível.
 */
export function buildCssPath(elInfo) {
  if (!elInfo) return "";
  if (typeof elInfo === "string") return elInfo;

  const getTestId = (obj) => (obj && (obj.dataTestId || obj["data-testid"])) || undefined;

  if (elInfo.id && !isUnstableId(elInfo.id)) {
    return `#${elInfo.id}`;
  }
  const directTestId = getTestId(elInfo);
  if (directTestId) {
    return `[data-testid="${directTestId}"]`;
  }

  let chain = [];
  if (Array.isArray(elInfo)) {
    chain = elInfo;
  } else if (Array.isArray(elInfo.cssChain)) {
    chain = elInfo.cssChain;
  } else if (Array.isArray(elInfo.chain)) {
    chain = elInfo.chain;
  }

  if (chain.length === 0) {
    if (elInfo.tag) {
      const tag = elInfo.tag.toLowerCase();
      return elInfo.nth != null && elInfo.nth > 0 ? `${tag}:nth-of-type(${elInfo.nth})` : tag;
    }
    return "";
  }

  // Se o próprio elemento alvo (último da cadeia) tem id estável ou data-testid, use-o
  const last = chain[chain.length - 1];
  if (last) {
    if (last.id && !isUnstableId(last.id)) {
      return `#${last.id}`;
    }
    const lastTestId = getTestId(last);
    if (lastTestId) {
      return `[data-testid="${lastTestId}"]`;
    }
  }

  // Procura o ancestral mais próximo estável com id ou data-testid (de trás para a frente)
  let startIdx = 0;
  for (let i = chain.length - 2; i >= 0; i--) {
    const item = chain[i];
    if ((item.id && !isUnstableId(item.id)) || getTestId(item)) {
      startIdx = i;
      break;
    }
  }

  // Sub-cadeia a partir do ancestral âncora (se houver) ou do início
  let sub = chain.slice(startIdx);

  // Aplica cap de profundidade 8
  if (sub.length > 8) {
    sub = sub.slice(-8);
  }

  const parts = [];
  for (let i = 0; i < sub.length; i++) {
    const item = sub[i];
    if (i === 0 && item.id && !isUnstableId(item.id)) {
      parts.push(`#${item.id}`);
    } else if (i === 0 && getTestId(item)) {
      parts.push(`[data-testid="${getTestId(item)}"]`);
    } else {
      const tag = item.tag ? item.tag.toLowerCase() : "*";
      if (item.nth != null && item.nth > 0) {
        parts.push(`${tag}:nth-of-type(${item.nth})`);
      } else {
        parts.push(tag);
      }
    }
  }

  return parts.join(" > ");
}

/**
 * Retorna {added:[], removed:[], same:boolean} por comparação simples de linhas.
 * Sem LCS pesada; cap de 2000 linhas.
 */
export function diffLines(before, after) {
  if (before === after) {
    return { added: [], removed: [], same: true };
  }

  const bLines = String(before ?? "")
    .split(/\r?\n/)
    .slice(0, 2000);
  const aLines = String(after ?? "")
    .split(/\r?\n/)
    .slice(0, 2000);

  const bSet = new Set(bLines);
  const aSet = new Set(aLines);

  const added = [];
  for (const l of aLines) {
    if (!bSet.has(l) && !added.includes(l)) {
      added.push(l);
    }
  }

  const removed = [];
  for (const l of bLines) {
    if (!aSet.has(l) && !removed.includes(l)) {
      removed.push(l);
    }
  }

  const same = added.length === 0 && removed.length === 0;
  return { added, removed, same };
}

/**
 * Dado um step de act, devolve {waitLoad:boolean, settleMs:number}.
 * Mutantes: click/fill/select/press/hover/navigate → waitLoad true, settle 300.
 * Não-mutantes: wait/waitFor/eval/scroll → false/0.
 */
export function planAutoWait(step) {
  const op = (typeof step === "string" ? step : step?.op || "").toLowerCase();
  const MUTANTS = new Set(["click", "fill", "select", "press", "hover", "navigate"]);
  if (MUTANTS.has(op)) {
    return { waitLoad: true, settleMs: 300 };
  }
  return { waitLoad: false, settleMs: 0 };
}

/**
 * Linha textual única no formato:
 * [ref] <tag type=…> "texto≤60" placeholder=… href-host=… (modal)? [DESABILITADO]?
 */
export function compactRefLine(ref, item) {
  if (!item) return `[${ref}] <unknown>`;
  const tag = item.tag ? item.tag.toLowerCase() : "element";
  const typePart = item.type ? ` type="${item.type}"` : "";
  const parts = [`[${ref}] <${tag}${typePart}>`];

  if (item.text) {
    parts.push(`"${clipChars(item.text, 60)}"`);
  }
  if (item.placeholder) {
    parts.push(`placeholder="${clipChars(item.placeholder, 40)}"`);
  }
  if (item.value) {
    parts.push(`value="${clipChars(item.value, 30)}"`);
  }
  if (item.hrefHost) {
    parts.push(`href-host="${item.hrefHost}"`);
  } else if (item.hrefPath) {
    parts.push(`href="${item.hrefPath}"`);
  } else if (item.href) {
    parts.push(`href="${item.href}"`);
  }
  if (item.modal) {
    parts.push("(modal)");
  }
  if (item.disabled) {
    parts.push("[DESABILITADO]");
  }

  return parts.join(" ");
}

/**
 * Verifica se um elemento/item satisfaz a busca por nome acessível (aria-label ou text).
 */
export function matchByName(item, want, opts = {}) {
  if (!item || want == null) return false;
  const exact = Boolean(opts.exact);
  const norm = (s) => String(s ?? "").replace(/\s+/g, " ").trim().toLowerCase();
  const w = norm(want);
  if (!w) return false;

  const names = [item.ariaLabel, item.text40, item.text, item.value]
    .filter((n) => n != null && n !== "")
    .map(norm);

  if (exact) {
    return names.some((n) => n === w);
  }

  if (w.length < 3) {
    return names.some((n) => n === w);
  }
  return names.some((n) => n.includes(w) || w.includes(n));
}

/**
 * Resolve candidato único de uma lista de referências dadas informações de elemento.
 * Ordem: (a) nome acessível único; (b) cssPath; (c) fuzzy includes.
 * Se múltiplos candidatos persistirem, retorna erro amigável de ambiguidade.
 */
export function resolveCandidates(elInfo, items) {
  elInfo = elInfo || {};
  items = Array.isArray(items) ? items : [];
  if (items.length === 0) {
    return { ok: false, notFound: true, error: "não encontrado", count: 0 };
  }

  const wantName = elInfo.ariaLabel || elInfo.text40 || elInfo.text || elInfo.textValue || elInfo.want;
  const exact = Boolean(elInfo.exact);

  if (wantName) {
    const nameMatches = items.filter((it) => matchByName(it, wantName, { exact }));
    if (nameMatches.length === 1) {
      return { ok: true, candidate: nameMatches[0], by: "name" };
    }
    if (nameMatches.length > 1) {
      if (elInfo.cssPath) {
        const cssMatches = nameMatches.filter((it) => it.cssPath === elInfo.cssPath);
        if (cssMatches.length === 1) {
          return { ok: true, candidate: cssMatches[0], by: "cssPath" };
        }
      }
      if (elInfo.id && !isUnstableId(elInfo.id)) {
        const idMatches = nameMatches.filter((it) => it.id === elInfo.id);
        if (idMatches.length === 1) {
          return { ok: true, candidate: idMatches[0], by: "id" };
        }
      }
      return {
        ok: false,
        ambiguous: true,
        error: "ambíguo — use ref do snapshot atual",
        count: nameMatches.length,
        candidates: nameMatches,
      };
    }
  }

  if (elInfo.cssPath) {
    const cssMatches = items.filter((it) => it.cssPath === elInfo.cssPath);
    if (cssMatches.length === 1) {
      return { ok: true, candidate: cssMatches[0], by: "cssPath" };
    }
    if (cssMatches.length > 1) {
      return {
        ok: false,
        ambiguous: true,
        error: "ambíguo — use ref do snapshot atual",
        count: cssMatches.length,
      };
    }
  }

  if (wantName) {
    const norm = (s) => String(s ?? "").replace(/\s+/g, " ").trim().toLowerCase();
    const w = norm(wantName);
    if (w.length >= 2) {
      const fuzzyMatches = items.filter((it) => {
        const t = norm(it.text40 || it.text || it.ariaLabel || "");
        return t.includes(w);
      });
      if (fuzzyMatches.length === 1) {
        return { ok: true, candidate: fuzzyMatches[0], by: "fuzzy" };
      }
      if (fuzzyMatches.length > 1) {
        return {
          ok: false,
          ambiguous: true,
          error: "ambíguo — use ref do snapshot atual",
          count: fuzzyMatches.length,
        };
      }
    }
  }

  return { ok: false, notFound: true, error: "não encontrado", count: 0 };
}

function sampleLognormal(mu, sigma) {
  let u1 = Math.random();
  let u2 = Math.random();
  while (u1 === 0) u1 = Math.random();
  const z0 = Math.sqrt(-2.0 * Math.log(u1)) * Math.cos(2.0 * Math.PI * u2);
  return Math.exp(mu + z0 * sigma);
}

/**
 * Cria plano de digitação humana ou paste-like.
 */
export function typingPlan(text, opts = {}) {
  const humanize = opts.humanize !== false;
  const wpm = opts.wpm || 45;
  const str = String(text ?? "");

  if (!humanize) {
    return [{ type: "chunk", text: str, delayMs: 0 }];
  }

  if (str.length <= 12) {
    // mu=ln(272ms), sigma=0.45; pausa ×2–3.5 após . , ! ? ; :
    const mu = Math.log(272 * (45 / wpm));
    const sigma = 0.45;
    const plan = [];
    for (const char of str) {
      let delay = sampleLognormal(mu, sigma);
      if (/[.,!?;:]/.test(char)) {
        delay *= 2.0 + Math.random() * 1.5;
      }
      plan.push({
        type: "char",
        char,
        delayMs: Math.max(30, Math.round(delay)),
      });
    }
    return plan;
  }

  // Texto longo: plan de CHUNKS paste-like (1–3 pedaços ~30–60% do texto, pausa 350–900ms entre)
  const plan = [];
  let rem = str;
  const totalLen = str.length;

  const numChunks = totalLen > 30 ? (Math.random() < 0.5 ? 2 : 3) : 2;
  let idx = 0;
  while (idx < numChunks - 1 && rem.length > 4) {
    const takeFraction = 0.3 + Math.random() * 0.3; // 30% a 60%
    const takeLen = Math.max(1, Math.min(rem.length - 1, Math.round(rem.length * takeFraction)));
    const chunkStr = rem.slice(0, takeLen);
    rem = rem.slice(takeLen);
    plan.push({
      type: "chunk",
      text: chunkStr,
      delayMs: Math.round(350 + Math.random() * 550),
    });
    idx++;
  }
  if (rem.length > 0) {
    plan.push({
      type: "chunk",
      text: rem,
      delayMs: Math.round(350 + Math.random() * 550),
    });
  }
  return plan;
}

const smoothstep = (t) => t * t * (3 - 2 * t);

function cubicBezier(p0, p1, p2, p3, t) {
  const u = 1 - t;
  const tt = t * t;
  const uu = u * u;
  const uuu = uu * u;
  const ttt = tt * t;
  return {
    x: uuu * p0.x + 3 * uu * t * p1.x + 3 * u * tt * p2.x + ttt * p3.x,
    y: uuu * p0.y + 3 * uu * t * p1.y + 3 * u * tt * p2.y + ttt * p3.y,
  };
}

/**
 * Gera trajetória de mouse interpolada com curva Bézier, jitter ±0.8px e overshoot de 6–14px com correção.
 */
export function mousePath(from, to, opts = {}) {
  const steps = opts.steps || 4;
  const dx = to.x - from.x;
  const dy = to.y - from.y;
  const dist = Math.hypot(dx, dy);
  if (dist < 1.5) {
    return [{ x: to.x, y: to.y }];
  }

  const ux = dx / dist;
  const uy = dy / dist;
  const nx = -uy;
  const ny = ux;

  const dev1 = (Math.random() * 0.32 - 0.16) * dist;
  const dev2 = (Math.random() * 0.28 - 0.14) * dist;
  const fwd1 = (0.15 + Math.random() * 0.25) * dist;
  const fwd2 = (0.55 + Math.random() * 0.30) * dist;

  const p1 = { x: from.x + ux * fwd1 + nx * dev1, y: from.y + uy * fwd1 + ny * dev1 };
  const p2 = { x: from.x + ux * fwd2 + nx * dev2, y: from.y + uy * fwd2 + ny * dev2 };

  let overshoot = 0;
  if (dist > 50 && Math.random() < 0.15) {
    overshoot = 6 + Math.random() * 8; // 6–14px
  }

  const target = overshoot ? { x: to.x + ux * overshoot, y: to.y + uy * overshoot } : { x: to.x, y: to.y };
  const path = [];

  const numSteps = Math.max(steps, 4);
  for (let i = 1; i <= numSteps; i++) {
    const t = Math.min(Math.max(smoothstep(i / numSteps) + (Math.random() * 0.03 - 0.015), 0), 1);
    const pt = cubicBezier(from, p1, p2, target, t);
    pt.x += Math.random() * 1.6 - 0.8;
    pt.y += Math.random() * 1.6 - 0.8;
    path.push({ x: Math.round(pt.x * 10) / 10, y: Math.round(pt.y * 10) / 10 });
  }

  if (overshoot > 0) {
    const backSteps = Math.max(3, Math.floor(numSteps / 3));
    for (let i = 1; i <= backSteps; i++) {
      const t = smoothstep(i / backSteps);
      const curX = target.x - ux * overshoot * t;
      const curY = target.y - uy * overshoot * t;
      path.push({
        x: Math.round((curX + (Math.random() * 1.6 - 0.8)) * 10) / 10,
        y: Math.round((curY + (Math.random() * 1.6 - 0.8)) * 10) / 10,
      });
    }
  }

  path[path.length - 1] = { x: to.x, y: to.y };
  return path;
}

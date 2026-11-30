// extension/act.js
// Função injetada no contexto da página para execução de passos individuais de ação (act).
// AUTOCONTIDA: sem referências a escopo externo.

export function applyStep(o) {
  o = o || {};
  const op = o.op;

  const norm = (s) => String(s ?? "").replace(/\s+/g, " ").trim().toLowerCase();

  const visible = (el) => {
    if (!el || !el.getBoundingClientRect) return false;
    const r = el.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0) return false;
    const s = window.getComputedStyle(el);
    return s.visibility !== "hidden" && s.display !== "none";
  };

  const describe = (el, extra) => ({
    tag: el.tagName ? el.tagName.toLowerCase() : "?",
    id: el.id || undefined,
    classes: typeof el.className === "string" ? el.className || undefined : undefined,
    text: (el.innerText || el.value || "").replace(/\s+/g, " ").trim().slice(0, 120) || undefined,
    ...(extra || {}),
  });

  const center = (el) => {
    const r = el.getBoundingClientRect();
    return { x: Math.round(r.left + r.width / 2), y: Math.round(r.top + r.height / 2) };
  };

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

  const tried = o.cssPath || o.locator?.cssPath || o.selector || o.id || o.locator?.id || "";

  const findEl = () => {
    const idToTry = o.id || o.locator?.id;
    if (idToTry) {
      const el = document.getElementById(idToTry);
      if (el) return el;
    }

    const cssToTry = o.cssPath || o.locator?.cssPath;
    if (cssToTry) {
      try {
        const el = document.querySelector(cssToTry);
        if (el) {
          // Validação rápida de tag/texto
          if (o.locator?.tag && el.tagName.toLowerCase() !== o.locator.tag.toLowerCase()) {
            // Tag divergiu; tenta fallback abaixo
          } else {
            return el;
          }
        }
      } catch {}
    }

    if (o.selector) {
      try {
        const el = document.querySelector(o.selector);
        if (el) return el;
      } catch {}
    }

    // Fallback: se tivermos tag e text40/ariaLabel do snapshot
    const wantRaw = o.text || o.locator?.text40 || o.locator?.ariaLabel || o.locator?.text;
    if (wantRaw) {
      const want = norm(wantRaw);
      const tag = o.locator?.tag || "*";
      const exact = Boolean(o.exact);
      try {
        const list = Array.from(document.querySelectorAll(tag))
          .filter(visible)
          .filter((e) => {
            const t = norm(e.getAttribute("aria-label") || e.innerText || e.value || "");
            return exact ? t === want : (t.includes(want) || want.includes(t));
          });
        if (list.length > 0) return list[0];
      } catch {}
    }

    return null;
  };

  switch (op) {
    case "click": {
      const el = findEl();
      if (!el) return { notFound: true, tried };
      el.scrollIntoView({ block: "center", inline: "center" });
      const { x, y } = center(el);
      const base = {
        bubbles: true, cancelable: true, composed: true, view: window,
        clientX: x, clientY: y, button: 0, buttons: 1, detail: 1,
      };
      const clicksCount = o.clicks || 1;
      for (let i = 0; i < clicksCount; i++) {
        try {
          el.dispatchEvent(new PointerEvent("pointerover", { ...base, pointerId: 1, pointerType: "mouse", isPrimary: true, buttons: 0 }));
          el.dispatchEvent(new PointerEvent("pointerdown", { ...base, pointerId: 1, pointerType: "mouse", isPrimary: true }));
        } catch {}
        el.dispatchEvent(new MouseEvent("mousedown", base));
        try { el.focus({ preventScroll: true }); } catch {}
        try {
          el.dispatchEvent(new PointerEvent("pointerup", { ...base, pointerId: 1, pointerType: "mouse", isPrimary: true, buttons: 0 }));
        } catch {}
        el.dispatchEvent(new MouseEvent("mouseup", { ...base, buttons: 0 }));
        el.dispatchEvent(new MouseEvent("click", { ...base, buttons: 0 }));
      }
      if (o.once) {
        try {
          el.disabled = true;
          el.setAttribute("disabled", "true");
        } catch {}
      }
      return { ok: true, ...describe(el, { clicked: true, x, y }) };
    }

    case "hover": {
      const el = findEl();
      if (!el) return { notFound: true, tried };
      el.scrollIntoView({ block: "center", inline: "center" });
      const { x, y } = center(el);
      const base = {
        bubbles: true, cancelable: true, composed: true, view: window,
        clientX: x, clientY: y, button: 0, buttons: 0,
      };
      try {
        el.dispatchEvent(new PointerEvent("pointerover", { ...base, pointerId: 1, pointerType: "mouse", isPrimary: true }));
        el.dispatchEvent(new PointerEvent("pointermove", { ...base, pointerId: 1, pointerType: "mouse", isPrimary: true }));
      } catch {}
      el.dispatchEvent(new MouseEvent("mouseover", base));
      el.dispatchEvent(new MouseEvent("mousemove", base));
      return { ok: true, ...describe(el, { hovered: true, x, y }) };
    }

    case "fill": {
      const el = findEl();
      if (!el) return { notFound: true, tried };
      el.scrollIntoView({ block: "center" });
      try { el.focus(); } catch {}
      const isCE = el.isContentEditable === true;
      const getVal = () => (isCE ? el.textContent : el.value);
      const setVal = (v) => {
        if (isCE) {
          el.textContent = v;
          return;
        }
        const proto =
          el instanceof HTMLTextAreaElement
            ? HTMLTextAreaElement.prototype
            : el instanceof HTMLInputElement
              ? HTMLInputElement.prototype
              : null;
        if (proto) {
          const desc = Object.getOwnPropertyDescriptor(proto, "value");
          if (desc && desc.set) desc.set.call(el, v);
          else el.value = v;
        } else {
          el.value = v;
        }
      };
      const fire = (type, init) =>
        el.dispatchEvent(new Event(type, { bubbles: true, cancelable: true, ...(init || {}) }));

      // fill: clear + set + input + change
      setVal("");
      fire("input");
      const targetVal = String(o.value ?? o.text ?? "");
      setVal(targetVal);
      fire("input");
      fire("change");

      if (o.submit) {
        el.dispatchEvent(
          new KeyboardEvent("keydown", {
            key: "Enter", code: "Enter", keyCode: 13, which: 13, bubbles: true, cancelable: true,
          }),
        );
        const form = el.form || (el.closest && el.closest("form"));
        if (form && typeof form.requestSubmit === "function") {
          try { form.requestSubmit(); } catch {}
        }
      }

      return { ok: true, ...describe(el, { filled: true, value: String(getVal() ?? "").slice(0, 200) }) };
    }

    case "select": {
      const el = findEl();
      if (!el) return { notFound: true, tried };
      el.scrollIntoView({ block: "center" });
      try { el.focus(); } catch {}

      const valToSelect = String(o.value ?? o.text ?? "");

      // Suporte a Select2 se existir .select2-container vizinho
      const parent = el.parentElement;
      const select2Container =
        (parent && parent.querySelector(".select2-container")) ||
        (el.nextElementSibling && el.nextElementSibling.classList && el.nextElementSibling.classList.contains("select2-container")
          ? el.nextElementSibling
          : null);

      if (select2Container) {
        try {
          const trigger = select2Container.querySelector(".select2-selection") || select2Container;
          trigger.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, cancelable: true }));
          trigger.dispatchEvent(new MouseEvent("mouseup", { bubbles: true, cancelable: true }));
          trigger.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));

          // Procura opção aberta no dropdown
          const optLower = norm(valToSelect);
          const results = Array.from(document.querySelectorAll(".select2-results__option"));
          const matchedResult = results.find((r) => norm(r.innerText).includes(optLower));
          if (matchedResult) {
            matchedResult.dispatchEvent(new MouseEvent("mouseup", { bubbles: true, cancelable: true }));
            matchedResult.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
          }
        } catch {}
      }

      // Se for elemento <select> nativo
      if (el.tagName && el.tagName.toLowerCase() === "select") {
        let matched = false;
        const want = norm(valToSelect);
        for (const opt of el.options) {
          if (opt.value === valToSelect || norm(opt.text) === want || norm(opt.value) === want) {
            opt.selected = true;
            el.value = opt.value;
            matched = true;
            break;
          }
        }
        if (!matched && el.options.length > 0) {
          el.value = valToSelect;
        }
        el.dispatchEvent(new Event("change", { bubbles: true, cancelable: true }));
        el.dispatchEvent(new Event("input", { bubbles: true, cancelable: true }));
      }

      return { ok: true, ...describe(el, { selected: true, value: el.value }) };
    }

    case "press": {
      const key = o.key;
      const el = findEl();
      if (el) {
        try { el.focus(); } catch {}
      }
      const target = el || document.activeElement || document.body;
      const init = {
        key,
        code: key.length === 1 && /^[a-zA-Z]$/.test(key) ? "Key" + key.toUpperCase() : key.length === 1 && /^[0-9]$/.test(key) ? "Digit" + key : key,
        keyCode: legacyKeyCode(key),
        which: legacyKeyCode(key),
        bubbles: true,
        cancelable: true,
      };
      target.dispatchEvent(new KeyboardEvent("keydown", init));
      target.dispatchEvent(new KeyboardEvent("keyup", init));
      if (key === "Enter") {
        const form = target.form || (target.closest && target.closest("form"));
        if (form && target.tagName === "INPUT" && typeof form.requestSubmit === "function") {
          try { form.requestSubmit(); } catch {}
        }
      }
      return { ok: true, key, focused: target.tagName ? target.tagName.toLowerCase() : "?" };
    }

    case "scroll": {
      const el = (o.cssPath || o.selector || o.id) ? findEl() : null;
      const delta = (o.direction === "up" ? -1 : 1) * (o.amount ?? 300);
      if (el) {
        const prev = el.scrollTop;
        el.scrollTop += delta;
        return { ok: true, scrollY: el.scrollTop, previous: prev };
      } else {
        const prev = window.scrollY;
        window.scrollBy(0, delta);
        return { ok: true, scrollY: window.scrollY, previous: prev };
      }
    }

    case "drag": {
      // Fallback sintético para drag and drop
      const src = findEl();
      let targetEl = null;
      if (o.toSelector) {
        try { targetEl = document.querySelector(o.toSelector); } catch {}
      }
      if (!src) return { notFound: true, tried };
      try {
        const dataTransfer = new DataTransfer();
        src.dispatchEvent(new DragEvent("dragstart", { bubbles: true, cancelable: true, dataTransfer }));
        if (targetEl) {
          targetEl.dispatchEvent(new DragEvent("dragenter", { bubbles: true, cancelable: true, dataTransfer }));
          targetEl.dispatchEvent(new DragEvent("dragover", { bubbles: true, cancelable: true, dataTransfer }));
          targetEl.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer }));
        }
        src.dispatchEvent(new DragEvent("dragend", { bubbles: true, cancelable: true, dataTransfer }));
      } catch {}
      return { ok: true, op: "drag", from: describe(src), to: targetEl ? describe(targetEl) : undefined };
    }

    default:
      return { ok: false, error: "operação de act desconhecida: " + op };
  }
}

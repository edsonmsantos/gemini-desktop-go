// Interação com a página (click/type/tecla/scroll) via chrome.scripting.executeScript.
// Função única e autocontida: recebe {op: "click"|"type"|"press"|"scroll", ...}.

export function interact(o) {
  const norm = (s) => String(s ?? "").replace(/\s+/g, " ").trim().toLowerCase();

  const visible = (el) => {
    if (!el || !el.getBoundingClientRect) return false;
    const r = el.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0) return false;
    const s = getComputedStyle(el);
    return s.visibility !== "hidden" && s.display !== "none";
  };

  const findEl = (sel, txt, nth, targetId) => {
    if (targetId !== undefined && targetId !== null) {
      const idNum = Number(targetId);
      if (window.__BRIDGE_INTERACTIVES && window.__BRIDGE_INTERACTIVES.has(idNum)) {
        const el = window.__BRIDGE_INTERACTIVES.get(idNum);
        if (el && document.contains(el)) return el;
      }
      const byAttr = document.querySelector(`[data-bridge-target="${targetId}"]`);
      if (byAttr) return byAttr;
      return null;
    }
    if (sel) {
      const list = Array.from(document.querySelectorAll(sel));
      const i = nth ?? 0;
      if (i >= list.length) return null;
      return list[i] || null;
    }
    if (txt !== undefined && txt !== null) {
      const want = norm(txt);
      const candidates = Array.from(
        document.querySelectorAll(
          "a, button, [role='button'], input[type='submit'], input[type='button'], li, span, div, label, p, h1, h2, h3, h4, td, th",
        ),
      )
        .filter(visible)
        .filter((e) => norm(e.innerText ?? e.value ?? "").includes(want))
        .sort(
          (a, b) => norm(a.innerText ?? "").length - norm(b.innerText ?? "").length,
        );
      return candidates[nth ?? 0] || null;
    }
    return null;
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

  switch (o.op) {
    case "click": {
      const el = findEl(o.selector, o.text, o.nth, o.targetId);
      if (!el) {
        // Em injeção multi-frame, "não achei neste frame" é resultado normal — o caller agrega.
        return { notFound: true, url: location.href, targetId: o.targetId };
      }
      el.scrollIntoView({ block: "center", inline: "center" });
      const { x, y } = center(el);
      const base = {
        bubbles: true, cancelable: true, composed: true, view: window,
        clientX: x, clientY: y, button: 0, buttons: 1, detail: 1,
      };
      try {
        el.dispatchEvent(new PointerEvent("pointerover", { ...base, pointerId: 1, pointerType: "mouse", isPrimary: true, buttons: 0 }));
        el.dispatchEvent(new PointerEvent("pointerdown", { ...base, pointerId: 1, pointerType: "mouse", isPrimary: true }));
      } catch { /* PointerEvent indisponível */ }
      el.dispatchEvent(new MouseEvent("mousedown", base));
      try { el.focus({ preventScroll: true }); } catch { /* ignore */ }
      try {
        el.dispatchEvent(new PointerEvent("pointerup", { ...base, pointerId: 1, pointerType: "mouse", isPrimary: true, buttons: 0 }));
      } catch { /* ignore */ }
      el.dispatchEvent(new MouseEvent("mouseup", { ...base, buttons: 0 }));
      el.dispatchEvent(new MouseEvent("click", { ...base, buttons: 0 }));
      return describe(el, { clicked: true, x, y });
    }

    case "type": {
      const el = findEl(o.selector, undefined, o.nth, o.targetId);
      if (!el) return { notFound: true, url: location.href, targetId: o.targetId };
      el.scrollIntoView({ block: "center" });
      try { el.focus(); } catch { /* ignore */ }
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

      if (o.clear !== false) {
        setVal("");
        fire("input");
      }
      if (o.mode === "keystrokes") {
        for (const ch of String(o.text ?? "")) {
          el.dispatchEvent(new KeyboardEvent("keydown", { key: ch, bubbles: true, cancelable: true }));
          setVal(getVal() + ch);
          fire("input");
          el.dispatchEvent(new KeyboardEvent("keyup", { key: ch, bubbles: true, cancelable: true }));
        }
      } else {
        setVal(String(o.text ?? ""));
        fire("input");
      }
      fire("change");
      if (o.submit) {
        el.dispatchEvent(
          new KeyboardEvent("keydown", {
            key: "Enter", code: "Enter", keyCode: 13, which: 13, bubbles: true, cancelable: true,
          }),
        );
        const form = el.form || (el.closest && el.closest("form"));
        if (form && typeof form.requestSubmit === "function") {
          try { form.requestSubmit(); } catch { /* ignore */ }
        }
      }
      return describe(el, { typed: String(o.text ?? "").length, value: String(getVal() ?? "").slice(0, 200) });
    }

    case "press": {
      const key = o.key;
      // Em multi-frame, só o frame com foco dispara teclas (evita ruído nos demais).
      if (!o.force && !document.hasFocus()) return { skipped: true };
      const target = document.activeElement || document.body;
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
          try { form.requestSubmit(); } catch { /* ignore */ }
        }
      }
      return { key, focused: target.tagName ? target.tagName.toLowerCase() : "?" };
    }

    case "scroll": {
      const prev = window.scrollY;
      const delta = (o.direction === "down" ? 1 : -1) * (o.amount ?? 600);
      window.scrollBy(0, delta);
      return { scrollY: window.scrollY, previous: prev };
    }

    default:
      throw new Error("operação inválida: " + o.op);
  }
}

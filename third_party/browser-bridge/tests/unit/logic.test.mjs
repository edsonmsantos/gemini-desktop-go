import { test, describe } from "node:test";
import assert from "node:assert/strict";
import {
  makeRefAllocator,
  buildCssPath,
  clipChars,
  diffLines,
  planAutoWait,
  compactRefLine,
  isUnstableId,
  matchByName,
  resolveCandidates,
  typingPlan,
  mousePath,
} from "../../extension/logic.js";

describe("makeRefAllocator", () => {
  test("gera refs estáveis no formato [a-z0-9]{5}", () => {
    const alloc = makeRefAllocator();
    for (let i = 0; i < 50; i++) {
      const ref = alloc();
      assert.match(ref, /^[a-z0-9]{5}$/);
    }
  });

  test("garante unicidade para grande volume (sem colisão)", () => {
    const alloc = makeRefAllocator(1);
    const seen = new Set();
    const count = 1000;
    for (let i = 0; i < count; i++) {
      const ref = alloc();
      assert.equal(seen.has(ref), false, `Colisão detectada na ref: ${ref}`);
      seen.add(ref);
    }
    assert.equal(seen.size, count);
  });

  test("determinístico por contador e sufixo fixo", () => {
    const alloc1 = makeRefAllocator("ab");
    const alloc2 = makeRefAllocator("ab");
    const refs1 = [alloc1(), alloc1(), alloc1()];
    const refs2 = [alloc2(), alloc2(), alloc2()];
    assert.deepEqual(refs1, refs2);
  });
});

describe("clipChars", () => {
  test("mantém strings menores ou iguais ao limite sem alterar", () => {
    assert.equal(clipChars("hello", 10), "hello");
    assert.equal(clipChars("hello", 5), "hello");
    assert.equal(clipChars("", 5), "");
  });

  test("corta no limite exato e anexa reticências …", () => {
    assert.equal(clipChars("hello world", 5), "hello…");
  });

  test("não quebra surrogate pairs (UTF-16 emojis)", () => {
    // 😀 é \uD83D\uDE00 (2 code units, 1 code point)
    const str = "A😀B🚀C";
    // Cortando em 2 caracteres (A + 😀)
    const clipped = clipChars(str, 2);
    assert.equal(clipped, "A😀…");
    // Cortando em 4 caracteres (A + 😀 + B + 🚀)
    const clipped4 = clipChars(str, 4);
    assert.equal(clipped4, "A😀B🚀…");
    // Garante que não há surrogate solitário
    assert.doesNotMatch(clipped, /[\uD800-\uDBFF](?![\uDC00-\uDFFF])/);
  });
});

describe("diffLines", () => {
  test("retorna same: true quando before e after são iguais", () => {
    const text = "Linha 1\nLinha 2\nLinha 3";
    const res = diffLines(text, text);
    assert.deepEqual(res, { added: [], removed: [], same: true });
  });

  test("detecta linhas adicionadas e removidas", () => {
    const before = "Linha 1\nLinha 2\nLinha antiga";
    const after = "Linha 1\nLinha 2\nLinha nova";
    const res = diffLines(before, after);
    assert.equal(res.same, false);
    assert.deepEqual(res.added, ["Linha nova"]);
    assert.deepEqual(res.removed, ["Linha antiga"]);
  });

  test("respeita cap de 2000 linhas", () => {
    const beforeLines = Array.from({ length: 2500 }, (_, i) => `Linha ${i}`);
    const afterLines = Array.from({ length: 2500 }, (_, i) => `Linha ${i} mod`);
    const res = diffLines(beforeLines.join("\n"), afterLines.join("\n"));
    assert.equal(res.added.length, 2000);
    assert.equal(res.removed.length, 2000);
  });
});

describe("planAutoWait", () => {
  test("mutantes retornam waitLoad: true e settleMs: 300", () => {
    const mutants = ["click", "fill", "select", "press", "hover", "navigate"];
    for (const op of mutants) {
      assert.deepEqual(planAutoWait({ op }), { waitLoad: true, settleMs: 300 });
      assert.deepEqual(planAutoWait(op), { waitLoad: true, settleMs: 300 });
    }
  });

  test("não-mutantes retornam waitLoad: false e settleMs: 0", () => {
    const nonMutants = ["wait", "waitFor", "eval", "scroll", "custom"];
    for (const op of nonMutants) {
      assert.deepEqual(planAutoWait({ op }), { waitLoad: false, settleMs: 0 });
      assert.deepEqual(planAutoWait(op), { waitLoad: false, settleMs: 0 });
    }
  });
});

describe("buildCssPath", () => {
  test("prefere #id quando presente no elemento", () => {
    assert.equal(buildCssPath({ id: "login-btn" }), "#login-btn");
    assert.equal(buildCssPath([{ tag: "button", id: "login-btn", nth: 1 }]), "#login-btn");
  });

  test("prefere #id em ancestral e compõe caminho enxuto", () => {
    const chain = [
      { tag: "body", nth: 1 },
      { tag: "div", id: "sidebar", nth: 1 },
      { tag: "ul", nth: 1 },
      { tag: "li", nth: 3 },
      { tag: "a", nth: 1 },
    ];
    const path = buildCssPath(chain);
    assert.equal(path, "#sidebar > ul:nth-of-type(1) > li:nth-of-type(3) > a:nth-of-type(1)");
  });

  test("aplica cap de profundidade 8", () => {
    const chain = Array.from({ length: 12 }, (_, i) => ({ tag: `div`, nth: i + 1 }));
    const path = buildCssPath(chain);
    const parts = path.split(" > ");
    assert.equal(parts.length, 8);
  });
});

describe("compactRefLine", () => {
  test("formata linha única com campos opcionais", () => {
    const item = {
      tag: "button",
      text: "Enviar Formulário",
      disabled: true,
      modal: true,
    };
    const line = compactRefLine("a1b2c", item);
    assert.equal(line.includes("[a1b2c] <button>"), true);
    assert.equal(line.includes('"Enviar Formulário"'), true);
    assert.equal(line.includes("(modal)"), true);
    assert.equal(line.includes("[DESABILITADO]"), true);
  });

  test("inclui type, placeholder e href se presentes", () => {
    const item = {
      tag: "input",
      type: "text",
      placeholder: "Digite seu nome",
      hrefPath: "/login",
    };
    const line = compactRefLine("x9y8z", item);
    assert.equal(line.includes('[x9y8z] <input type="text">'), true);
    assert.equal(line.includes('placeholder="Digite seu nome"'), true);
    assert.equal(line.includes('href="/login"'), true);
  });
});

describe("isUnstableId", () => {
  test("identifica IDs gerados por frameworks e UUIDs como instáveis", () => {
    assert.equal(isUnstableId("radix-:r1:"), true);
    assert.equal(isUnstableId("radix-123"), true);
    assert.equal(isUnstableId(":r0:"), true);
    assert.equal(isUnstableId(":r123:"), true);
    assert.equal(isUnstableId("ember123"), true);
    assert.equal(isUnstableId("ember-456"), true);
    assert.equal(isUnstableId("e7b9b1a0-1234-4567-89ab-cdef01234567"), true);
    assert.equal(isUnstableId("__BVID__123"), true);
    assert.equal(isUnstableId("__next"), true);
    assert.equal(isUnstableId(":scoped:container:"), true);
  });

  test("retorna false para IDs semânticos e estáveis", () => {
    assert.equal(isUnstableId("submit-btn"), false);
    assert.equal(isUnstableId("main_header"), false);
    assert.equal(isUnstableId("search-box"), false);
    assert.equal(isUnstableId("user_profile_2026"), false);
    assert.equal(isUnstableId(""), false);
    assert.equal(isUnstableId(null), false);
    assert.equal(isUnstableId(undefined), false);
  });
});

describe("buildCssPath com IDs instáveis e data-testid", () => {
  test("ignora ID instável e prefere data-testid quando disponível", () => {
    const el = {
      id: "radix-:r1:",
      dataTestId: "submit-action",
      tag: "button",
      nth: 1,
    };
    assert.equal(buildCssPath(el), '[data-testid="submit-action"]');
  });

  test("ignora ID instável e recorre ao caminho tag:nth se não houver data-testid", () => {
    const el = {
      id: "radix-:r1:",
      tag: "button",
      nth: 2,
    };
    assert.equal(buildCssPath(el), "button:nth-of-type(2)");
  });

  test("não ancora em ancestral com ID instável na cadeia", () => {
    const chain = [
      { tag: "body", nth: 1 },
      { tag: "div", id: "ember1234", nth: 1 }, // instável
      { tag: "div", id: "panel", nth: 1 },     // estável
      { tag: "button", id: ":r0:", dataTestId: "confirm-btn", nth: 1 }, // instável com testid
    ];
    assert.equal(buildCssPath(chain), '[data-testid="confirm-btn"]');

    const chainSemTestId = [
      { tag: "body", nth: 1 },
      { tag: "div", id: "ember1234", nth: 1 }, // instável
      { tag: "div", id: "panel", nth: 1 },     // estável
      { tag: "button", id: ":r0:", nth: 3 },   // instável sem testid
    ];
    assert.equal(buildCssPath(chainSemTestId), "#panel > button:nth-of-type(3)");
  });
});

describe("matchByName e resolveCandidates", () => {
  const item1 = {
    ref: "001aa",
    tag: "button",
    text40: "Confirmar Pedido",
    ariaLabel: "Confirmar ação",
    cssPath: "#checkout > button:nth-of-type(1)",
  };
  const item2 = {
    ref: "002aa",
    tag: "button",
    text40: "Cancelar Pedido",
    ariaLabel: "Cancelar",
    cssPath: "#checkout > button:nth-of-type(2)",
  };
  const item3 = {
    ref: "003aa",
    tag: "a",
    text40: "Confirmar Pedido",
    ariaLabel: "Confirmar ação",
    cssPath: "#footer > a:nth-of-type(1)",
  };

  test("matchByName exact vs contains", () => {
    assert.equal(matchByName(item1, "Confirmar ação", { exact: true }), true);
    assert.equal(matchByName(item1, "Confirmar Pedido", { exact: true }), true);
    assert.equal(matchByName(item1, "Confirmar", { exact: true }), false);

    assert.equal(matchByName(item1, "Confirmar", { exact: false }), true);
    assert.equal(matchByName(item1, "Pedido", { exact: false }), true);
    assert.equal(matchByName(item1, "xy", { exact: false }), false); // < 3 chars não contido exatamente
  });

  test("resolveCandidates resolve único candidato por nome acessível", () => {
    const res = resolveCandidates({ text40: "Cancelar" }, [item1, item2]);
    assert.equal(res.ok, true);
    assert.equal(res.candidate.ref, "002aa");
    assert.equal(res.by, "name");
  });

  test("resolveCandidates desempata por cssPath quando nome é ambíguo", () => {
    const res = resolveCandidates(
      { text40: "Confirmar Pedido", cssPath: "#checkout > button:nth-of-type(1)" },
      [item1, item3],
    );
    assert.equal(res.ok, true);
    assert.equal(res.candidate.ref, "001aa");
    assert.equal(res.by, "cssPath");
  });

  test("resolveCandidates reporta erro quando candidatos continuam ambíguos", () => {
    const res = resolveCandidates({ text40: "Confirmar Pedido" }, [item1, item3]);
    assert.equal(res.ok, false);
    assert.equal(res.ambiguous, true);
    assert.match(res.error, /ambíguo — use ref do snapshot atual/i);
  });

  test("resolveCandidates retorna não encontrado se lista vazia ou sem match", () => {
    const res = resolveCandidates({ text40: "Inexistente" }, [item1, item2]);
    assert.equal(res.ok, false);
    assert.equal(res.notFound, true);
  });
});

describe("typingPlan", () => {
  test("humanize: false gera plano de 1 chunk sem delays", () => {
    const plan = typingPlan("hello world", { humanize: false });
    assert.equal(plan.length, 1);
    assert.equal(plan[0].type, "chunk");
    assert.equal(plan[0].text, "hello world");
    assert.equal(plan[0].delayMs, 0);
  });

  test("humanize: true com texto curto (<=12 chars) gera plano por caractere com pausas de pontuação", () => {
    const plan = typingPlan("oi, tudo?", { humanize: true });
    assert.equal(plan.length, 9);
    assert.equal(plan.every((p) => p.type === "char"), true);
    const chars = plan.map((p) => p.char).join("");
    assert.equal(chars, "oi, tudo?");

    // Verifica que delays são positivos (lognormal ~100-600ms)
    for (const p of plan) {
      assert.equal(p.delayMs > 0, true);
    }

    // A vírgula (índice 2) deve ter pausa maior que um caractere comum
    const commaDelay = plan[2].delayMs;
    assert.equal(commaDelay > 100, true);
  });

  test("humanize: true com texto longo (>12 chars) gera chunks paste-like", () => {
    const text = "Este é um texto longo que ultrapassa doze caracteres com certeza absoluta.";
    const plan = typingPlan(text, { humanize: true });
    assert.equal(plan.length >= 1 && plan.length <= 4, true);
    assert.equal(plan.every((p) => p.type === "chunk"), true);

    const reconstructed = plan.map((p) => p.text).join("");
    assert.equal(reconstructed, text);

    for (const p of plan) {
      assert.equal(p.delayMs >= 350 && p.delayMs <= 950, true);
    }
  });
});

describe("mousePath", () => {
  test("distância muito curta (<1.5px) retorna destino diretamente", () => {
    const path = mousePath({ x: 10, y: 10 }, { x: 10.5, y: 10.5 });
    assert.deepEqual(path, [{ x: 10.5, y: 10.5 }]);
  });

  test("gera trajetória interpolada terminando exatamente no destino", () => {
    const from = { x: 100, y: 100 };
    const to = { x: 400, y: 350 };
    const path = mousePath(from, to, { steps: 8 });
    assert.equal(path.length >= 8, true);

    const last = path[path.length - 1];
    assert.equal(last.x, to.x);
    assert.equal(last.y, to.y);

    // Verifica que cada ponto intermediário tem coordenadas válidas
    for (const pt of path) {
      assert.equal(typeof pt.x, "number");
      assert.equal(typeof pt.y, "number");
      assert.equal(Number.isNaN(pt.x), false);
      assert.equal(Number.isNaN(pt.y), false);
    }
  });
});

// scripts/smoke-v2.mjs
// Smoke test E2E da API v2 da extensão / daemon:
//   1. sobe o daemon primário em porta de teste isolada
//   2. conecta a fake-extension (com suporte aos novos comandos v2)
//   3. conecta um cliente WebSocket agente em /agent
//   4. exercita: tab (list/new/close), snapshot, act (ok + lote com falha), extract, save, screenshot v2, input

import { spawn } from "node:child_process";
import net from "node:net";
import path from "node:path";
import os from "node:os";
import fs from "node:fs";
import crypto from "node:crypto";
import { fileURLToPath } from "node:url";
import WebSocket from "ws";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, "..");
const DAEMON = path.join(ROOT, "dist", "index.js");

const PORT = Number(process.env.SMOKE_PORT ?? 9295);
const TOKEN = "smoke-v2-token";
const SMOKE_DIR = process.env.BROWSER_BRIDGE_DIR ?? fs.mkdtempSync(path.join(os.tmpdir(), "bb-smoke-v2-"));
const ENV = {
  ...process.env,
  BROWSER_BRIDGE_PORT: String(PORT),
  BROWSER_BRIDGE_TOKEN: TOKEN,
  BROWSER_BRIDGE_DIR: SMOKE_DIR,
};

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function waitForPort(port, timeoutMs) {
  const deadline = Date.now() + timeoutMs;
  return new Promise((resolve, reject) => {
    const attempt = () => {
      const sock = net.connect({ host: "127.0.0.1", port });
      sock.once("connect", () => {
        sock.destroy();
        resolve();
      });
      sock.once("error", () => {
        sock.destroy();
        if (Date.now() > deadline) reject(new Error(`porta ${port} não abriu a tempo`));
        else setTimeout(attempt, 300);
      });
    };
    attempt();
  });
}

async function main() {
  const children = [];
  let pass = 0;
  let fail = 0;

  const cleanUp = () => {
    for (const c of children) {
      try {
        c.kill();
      } catch {}
    }
  };
  process.on("exit", cleanUp);
  process.on("SIGINT", () => process.exit(1));

  try {
    // 1. Inicia daemon primário
    const primary = spawn(process.execPath, [DAEMON], { env: ENV, stdio: ["ignore", "ignore", "pipe"] });
    children.push(primary);
    primary.stderr.on("data", (d) => process.env.SMOKE_VERBOSE && process.stderr.write(`[primary] ${d}`));
    await waitForPort(PORT, 15_000);
    console.log("✔ daemon primário no ar (porta " + PORT + ")");

    // 2. Inicia fake-extension
    const fake = spawn(process.execPath, [path.join(ROOT, "scripts", "fake-extension.mjs")], {
      env: ENV,
      stdio: ["ignore", "ignore", "inherit"],
    });
    children.push(fake);
    await sleep(1500);

    // 3. Conecta cliente WebSocket /agent
    const ws = new WebSocket(`ws://127.0.0.1:${PORT}/agent?token=${encodeURIComponent(TOKEN)}`);
    await new Promise((resolve, reject) => {
      ws.once("open", resolve);
      ws.once("error", reject);
    });
    console.log("✔ cliente WS /agent conectado");

    const pending = new Map();
    ws.on("message", (raw) => {
      let msg;
      try {
        msg = JSON.parse(String(raw));
      } catch {
        return;
      }
      if (msg.type === "result" && msg.id && pending.has(msg.id)) {
        const { resolve } = pending.get(msg.id);
        pending.delete(msg.id);
        resolve(msg);
      }
    });

    const sendCmd = (cmd, args = {}, timeoutMs = 10_000) => {
      const id = crypto.randomUUID();
      return new Promise((resolve, reject) => {
        const timer = setTimeout(() => {
          pending.delete(id);
          reject(new Error(`timeout aguardando resposta do cmd ${cmd}`));
        }, timeoutMs);
        pending.set(id, {
          resolve: (msg) => {
            clearTimeout(timer);
            resolve(msg);
          },
        });
        ws.send(JSON.stringify({ type: "cmd", id, cmd, args }));
      });
    };

    const assertTest = (name, ok, detail = "") => {
      if (ok) {
        pass++;
        console.log(`✔ ${name}`);
      } else {
        fail++;
        console.log(`✘ ${name} — ${detail}`);
      }
    };

    // --- TESTE 1: tab list / new / close ---
    {
      const resList = await sendCmd("tab", { op: "list" });
      assertTest("tab list", resList.ok && Array.isArray(resList.data?.tabs), JSON.stringify(resList));

      const resNew = await sendCmd("tab", { op: "new", url: "https://example.com/nova" });
      assertTest("tab new", resNew.ok && resNew.data?.tabId != null, JSON.stringify(resNew));

      const resClose = await sendCmd("tab", { op: "close", tabId: resNew.data?.tabId });
      assertTest("tab close", resClose.ok && resClose.data?.closed != null, JSON.stringify(resClose));
    }

    // --- TESTE 2: snapshot (assert estrutura refs / hash / frames) ---
    {
      const res = await sendCmd("snapshot", { textMaxChars: 4200 });
      const valid =
        res.ok &&
        typeof res.data?.hash === "string" &&
        Array.isArray(res.data?.frames) &&
        res.data.frames.length > 0 &&
        Array.isArray(res.data.frames[0].refs) &&
        res.data.frames[0].refs.length > 0;
      assertTest("snapshot estrutura", valid, JSON.stringify(res));
    }

    // --- TESTE 3: act (lote com sucesso + lote com ref inexistente interrompendo) ---
    {
      // 3a. Lote ok com 2 passos
      const resOk = await sendCmd("act", {
        steps: [
          { op: "click", ref: "001ab" },
          { op: "fill", ref: "002ab", value: "termo de busca" },
        ],
        return: "diff",
      });
      const okPass =
        resOk.ok &&
        resOk.data?.ok === true &&
        Array.isArray(resOk.data?.results) &&
        resOk.data.results.length === 2 &&
        resOk.data.diff != null;
      assertTest("act lote ok com 2 passos", okPass, JSON.stringify(resOk));

      // 3b. Lote com ref inexistente (deve falhar no 1º passo e parar)
      const resFail = await sendCmd("act", {
        steps: [
          { op: "click", ref: "inexistente" },
          { op: "fill", ref: "002ab", value: "não deve rodar" },
        ],
      });
      const failPass =
        resFail.ok &&
        resFail.data?.ok === false &&
        resFail.data?.stepIndex === 0 &&
        typeof resFail.data?.error === "string";
      assertTest("act lote interrompe com ref expirada/inexistente", failPass, JSON.stringify(resFail));

      // 3c. Lote com watch (fake devolve waitedMs)
      const resWatch = await sendCmd("act", {
        steps: [
          { op: "watch", until: [{ gone: ".loading" }], budgetMs: 5000 },
        ],
      });
      const watchPass =
        resWatch.ok &&
        resWatch.data?.ok === true &&
        resWatch.data?.results?.[0]?.op === "watch" &&
        typeof resWatch.data?.results?.[0]?.waitedMs === "number";
      assertTest("act com {op: 'watch'} retornando waitedMs", watchPass, JSON.stringify(resWatch));

      // 3d. Lote com drag
      const resDrag = await sendCmd("act", {
        steps: [
          { op: "drag", from: "001ab", to: "002ab", humanize: true },
        ],
      });
      const dragPass =
        resDrag.ok &&
        resDrag.data?.ok === true &&
        resDrag.data?.results?.[0]?.op === "drag" &&
        resDrag.data?.results?.[0]?.dragged === true;
      assertTest("act com {op: 'drag'}", dragPass, JSON.stringify(resDrag));

      // 3e. Lote com upload
      const resUpload = await sendCmd("act", {
        steps: [
          { op: "upload", selector: "input[type=file]", files: ["/tmp/documento.pdf"] },
        ],
      });
      const uploadPass =
        resUpload.ok &&
        resUpload.data?.ok === true &&
        resUpload.data?.results?.[0]?.op === "upload" &&
        Array.isArray(resUpload.data?.results?.[0]?.files) &&
        resUpload.data?.results?.[0]?.files[0] === "/tmp/documento.pdf";
      assertTest("act com {op: 'upload'} listando files", uploadPass, JSON.stringify(resUpload));

      // 3f. Lote com humanize: false
      const resFast = await sendCmd("act", {
        humanize: false,
        steps: [
          { op: "click", ref: "001ab" },
        ],
      });
      const fastPass =
        resFast.ok &&
        resFast.data?.ok === true &&
        resFast.data?.results?.[0]?.ok === true;
      assertTest("act com humanize: false", fastPass, JSON.stringify(resFast));

      // 3g. Diff destacando overlays
      const resOverlays = await sendCmd("act", {
        return: "diff",
        steps: [
          { op: "click", ref: "001ab" },
        ],
      });
      const overlaysPass =
        resOverlays.ok &&
        resOverlays.data?.diff?.overlays != null &&
        Array.isArray(resOverlays.data?.diff?.overlays) &&
        resOverlays.data.diff.overlays.length > 0;
      assertTest("diff pós-ação com overlays destacados", overlaysPass, JSON.stringify(resOverlays));
    }

    // --- TESTE 4: extract (spec + table) ---
    {
      const res = await sendCmd("extract", {
        spec: [{ name: "titulo", selector: "h1" }],
        table: { selector: "tr", columns: [{ name: "col", selector: "td" }] },
      });
      const valid =
        res.ok &&
        res.data?.items?.titulo != null &&
        Array.isArray(res.data?.rows) &&
        res.data?.counts != null;
      assertTest("extract spec + table", valid, JSON.stringify(res));
    }

    // --- TESTE 5: save html ---
    {
      const res = await sendCmd("save", { kind: "html" });
      const valid =
        res.ok &&
        res.data?.kind === "html" &&
        typeof res.data?.data === "string" &&
        res.data.data.includes("<html");
      assertTest("save html", valid, JSON.stringify(res));
    }

    // --- TESTE 6: screenshot v2 com maxWidth ---
    {
      const res = await sendCmd("screenshot", { maxWidth: 400 });
      const valid =
        res.ok &&
        res.data?.data != null &&
        (res.data?.width == null || res.data.width <= 400);
      assertTest("screenshot v2 com maxWidth", valid, JSON.stringify(res));
    }

    // --- TESTE 7: input (via CDP) ---
    {
      const res = await sendCmd("input", { op: "click", x: 10, y: 10 });
      const valid = res.ok && (res.data?.via === "cdp-input" || res.data?.ok === true);
      assertTest("input via cdp", valid, JSON.stringify(res));
    }

    // --- TESTE 8: watch (sentido com budget na extensão) ---
    {
      const res = await sendCmd("watch", { until: [{ appear: "#modal" }], budgetMs: 5000 });
      const valid = res.ok && res.data?.ok === true && typeof res.data?.waitedMs === "number";
      assertTest("browser_watch tool / cmd watch", valid, JSON.stringify(res));
    }

    // --- TESTE 9: tab back e reload (BB5) ---
    {
      const resBack = await sendCmd("tab", { op: "back" });
      const backValid = resBack.ok && (resBack.data?.tabId != null || resBack.data?.op === "back");
      assertTest("tab back", backValid, JSON.stringify(resBack));

      const resReload = await sendCmd("tab", { op: "reload", bypassCache: true });
      const reloadValid = resReload.ok && (resReload.data?.tabId != null || resReload.data?.op === "reload");
      assertTest("tab reload com bypassCache", reloadValid, JSON.stringify(resReload));
    }

    // --- TESTE 10: fetch com sessão e cap maxBytes (BB5) ---
    {
      const resFetchOk = await sendCmd("fetch", { url: "https://example.com/arquivo.pdf" });
      const fetchOkValid =
        resFetchOk.ok &&
        resFetchOk.data?.ok === true &&
        typeof resFetchOk.data?.dataBase64 === "string" &&
        typeof resFetchOk.data?.mimeType === "string" &&
        typeof resFetchOk.data?.sizeBytes === "number";
      assertTest("fetch estrutura ok com base64 e mimeType", fetchOkValid, JSON.stringify(resFetchOk));

      const resFetchCap = await sendCmd("fetch", { url: "https://example.com/grande.iso", maxBytes: 100 });
      const fetchCapValid =
        resFetchCap.ok &&
        resFetchCap.data?.ok === false &&
        typeof resFetchCap.data?.error === "string" &&
        resFetchCap.data.error.includes("maior que");
      assertTest("fetch erro claro quando maior que maxBytes", fetchCapValid, JSON.stringify(resFetchCap));
    }

    // --- TESTE 11: viewport set e reset (BB5) ---
    {
      const resVpSet = await sendCmd("viewport", { width: 375, height: 667, mobile: true });
      const vpSetValid = resVpSet.ok && resVpSet.data?.ok === true && resVpSet.data?.width === 375 && resVpSet.data?.height === 667;
      assertTest("viewport set mobile 375x667", vpSetValid, JSON.stringify(resVpSet));

      const resVpReset = await sendCmd("viewport", { reset: true });
      const vpResetValid = resVpReset.ok && resVpReset.data?.ok === true;
      assertTest("viewport reset", vpResetValid, JSON.stringify(resVpReset));
    }

    // --- TESTE 12: screenshot fullPage (BB5) ---
    {
      const resFullPage = await sendCmd("screenshot", { fullPage: true });
      const fullPageValid = resFullPage.ok && resFullPage.data?.data != null && (resFullPage.data?.fullPage === true || resFullPage.data?.via === "cdp-fullpage");
      assertTest("screenshot fullPage", fullPageValid, JSON.stringify(resFullPage));
    }

    ws.close();
    console.log(`\n=== SMOKE-V2 RESULTADO: ${pass} passaram, ${fail} falharam ===`);
    process.exitCode = fail === 0 ? 0 : 1;
  } catch (e) {
    console.error("SMOKE-V2 FALHOU COM ERRO:", e.message);
    process.exitCode = 1;
  } finally {
    cleanUp();
  }
}

await main();

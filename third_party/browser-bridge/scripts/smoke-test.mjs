// Smoke test E2E do browser-bridge sem navegador:
//   1. sobe um daemon PRIMÁRIO (porta de teste)
//   2. conecta a fake-extension nele
//   3. o cliente MCP instancia OUTRO processo browser-bridge (que vira modo agente,
//      pois a porta está ocupada) — testando também o encaminhamento shadow→primário
//   4. chama todas as tools e confere os resultados
//
// Requer `npm run build` antes.

import { spawn } from "node:child_process";
import net from "node:net";
import path from "node:path";
import os from "node:os";
import fs from "node:fs";
import { fileURLToPath } from "node:url";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StdioClientTransport } from "@modelcontextprotocol/sdk/client/stdio.js";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, "..");
const DAEMON = path.join(ROOT, "dist", "index.js");

const PORT = Number(process.env.SMOKE_PORT ?? 9299);
const TOKEN = "smoke-test-token";
const SMOKE_DIR = process.env.BROWSER_BRIDGE_DIR ?? fs.mkdtempSync(path.join(os.tmpdir(), "bb-smoke-"));
const ENV = { ...process.env, BROWSER_BRIDGE_PORT: String(PORT), BROWSER_BRIDGE_TOKEN: TOKEN, BROWSER_BRIDGE_DIR: SMOKE_DIR };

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
      } catch {
        /* ignore */
      }
    }
  };
  process.on("exit", cleanUp);
  process.on("SIGINT", () => process.exit(1));

  try {
    // 1. daemon primário
    const primary = spawn(process.execPath, [DAEMON], { env: ENV, stdio: ["ignore", "ignore", "pipe"] });
    children.push(primary);
    primary.stderr.on("data", (d) => process.env.SMOKE_VERBOSE && process.stderr.write(`[primary] ${d}`));
    await waitForPort(PORT, 15_000);
    console.log("✔ daemon primário no ar");

    // 2. fake extension
    const fake = spawn(process.execPath, [path.join(ROOT, "scripts", "fake-extension.mjs")], {
      env: ENV,
      stdio: ["ignore", "ignore", "inherit"],
    });
    children.push(fake);
    await sleep(1500);

    // 3. cliente MCP → spawna outro daemon (vira modo agente)
    const client = new Client({ name: "smoke-test", version: "0.1.0" });
    const transport = new StdioClientTransport({
      command: process.execPath,
      args: [DAEMON],
      env: ENV,
    });
    await client.connect(transport);
    console.log("✔ cliente MCP conectado (segunda instância → modo agente)");

    const tools = await client.listTools();
    const names = tools.tools.map((t) => t.name);
    const expected = [
      "browser_status", "browser_active_tab", "browser_list_tabs", "browser_select_tab",
      "browser_get_content", "browser_get_interactives", "browser_get_html",
      "browser_screenshot", "browser_som_screenshot", "browser_evaluate",
      "browser_click", "browser_type", "browser_press_key", "browser_scroll",
      "browser_navigate", "browser_wait_for", "browser_console", "browser_network",
      "browser_get_api_data", "browser_get_cached", "browser_cache_stats",
    ];
    const missing = expected.filter((n) => !names.includes(n));
    if (missing.length) throw new Error("tools ausentes: " + missing.join(", "));
    console.log(`✔ ${names.length} tools registradas`);

    const call = async (name, args, check) => {
      const res = await client.callTool({ name, arguments: args ?? {} });
      const errText = res.isError
        ? (res.content ?? []).map((c) => c.text ?? "").join(" ")
        : null;
      if (errText) {
        fail++;
        console.log(`✘ ${name} — erro: ${errText.slice(0, 200)}`);
        return null;
      }
      if (check) {
        const probe = JSON.stringify(res.content);
        if (!check(probe)) {
          fail++;
          console.log(`✘ ${name} — resultado inesperado: ${probe.slice(0, 200)}`);
          return null;
        }
      }
      pass++;
      console.log(`✔ ${name}`);
      return res.content;
    };

    // 4. espera a extensão falsa ficar visível pela cadeia completa
    const deadline = Date.now() + 20_000;
    let ok = false;
    while (Date.now() < deadline) {
      const res = await client.callTool({ name: "browser_active_tab", arguments: {} });
      if (!res.isError && JSON.stringify(res.content).includes("example.com")) {
        ok = true;
        break;
      }
      await sleep(500);
    }
    if (!ok) throw new Error("fake-extension não respondeu pela cadeia agente→primário→extensão");
    pass++;
    console.log("✔ cadeia completa MCP → agente → primário → extensão funcionando");

    await call("browser_status", {}, (s) => s.includes("porta"));
    await call("browser_list_tabs", {}, (s) => s.includes("Outra aba"));
    await call("browser_select_tab", { tabId: 2 }, (s) => s.includes("selectedTabId") && s.includes(": 2"));
    await call("browser_get_content", {}, (s) => s.includes("Example Domain") && s.includes("iana.org"));
    await call("browser_get_interactives", {}, (s) => s.includes("Enviar") && s.includes("[1]"));
    await call("browser_get_html", {}, (s) => s.includes("<html"));
    const shot = await call("browser_screenshot", {}, (s) => s.includes("image"));
    if (shot) {
      const img = shot.find((c) => c.type === "image");
      if (img && img.data.startsWith("iVBOR")) {
        pass++;
        console.log("✔ screenshot é um PNG válido (base64)");
      } else {
        fail++;
        console.log("✘ screenshot sem PNG em base64");
      }
    }
    await call("browser_som_screenshot", {}, (s) => s.includes("image") && s.includes("Set-of-Mark"));
    await call("browser_evaluate", { expression: "1+1" }, (s) => s.includes("eval:1+1"));
    await call("browser_click", { text: "OK" }, (s) => s.includes("clicked"));
    await call("browser_click", { targetId: 1 }, (s) => s.includes("clicked"));
    await call("browser_type", { selector: "#q", textValue: "olá mundo" }, (s) => s.includes("typed"));
    await call("browser_type", { targetId: 2, textValue: "olá target" }, (s) => s.includes("typed"));
    await call("browser_press_key", { key: "Enter" }, (s) => s.includes("Enter"));
    await call("browser_scroll", { direction: "down" }, (s) => s.includes("scrollY"));
    await call("browser_navigate", { url: "https://example.com/outra" }, (s) => s.includes("outra"));
    await call("browser_wait_for", { text: "pronto" }, (s) => s.includes("found"));
    await call("browser_console", { action: "start" }, (s) => s.includes("Gravação"));
    await call("browser_console", { action: "get" }, (s) => s.includes("fake log entry"));
    await call("browser_console", { action: "stop" }, null);
    await call("browser_network", { action: "start", captureBody: true }, (s) => s.includes("Gravação"));
    await call("browser_network", { action: "get" }, (s) => s.includes("fake-api"));
    await call("browser_network", { action: "stop" }, null);
    await call("browser_get_api_data", {}, (s) => s.includes("Respostas de API JSON"));
    await call("browser_cache_stats", {}, (s) => s.includes("Diagnóstico") && s.includes("Total de entradas ativas"));
    await call("browser_get_cached", {}, (s) => s.includes("Entradas no Cache SQLite") && s.includes("ID"));
    await call("browser_get_cached", { id: 1 }, (s) => s.includes("Cache [ID: 1]"));
    await call("browser_get_cached", { contentType: "screenshot", limit: 1 }, (s) => s.includes("screenshot"));

    // erro amigável sem extensão: mata a fake e espera o erro claro
    fake.kill();
    await sleep(1500);
    const res = await client.callTool({ name: "browser_active_tab", arguments: {} });
    const errText = res.isError ? (res.content ?? []).map((c) => c.text ?? "").join(" ") : null;
    if (errText && (errText.includes("Nenhuma extensão") || errText.includes("desconectou"))) {
      pass++;
      console.log("✔ erro amigável quando a extensão cai");
    } else {
      fail++;
      console.log(`✘ erro sem extensão deveria ser amigável — veio: ${errText?.slice(0, 120)}`);
    }

    await client.close();

    console.log(`\n=== RESULTADO: ${pass} passaram, ${fail} falharam ===`);
    process.exitCode = fail === 0 ? 0 : 1;
  } catch (e) {
    console.error("SMOKE FALHOU:", e.message);
    process.exitCode = 1;
  } finally {
    cleanUp();
  }
}

await main();

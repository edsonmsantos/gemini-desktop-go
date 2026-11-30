// Diagnóstico: conecta ao daemon como cliente "agente" e testa comandos reais
// na extensão do navegador. Uso: node scripts/probe.mjs [cmd] [json-args]
// Ex.: node scripts/probe.mjs getActiveTab
//      node scripts/probe.mjs getContent '{"maxLength": 500}'

import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import crypto from "node:crypto";
import WebSocket from "ws";

const port = Number(process.env.BROWSER_BRIDGE_PORT ?? 9223);
const token =
  process.env.BROWSER_BRIDGE_TOKEN ??
  fs.readFileSync(path.join(os.homedir(), ".browser-bridge", "token.txt"), "utf8").trim();

const cmd = process.argv[2] ?? "getActiveTab";
let args = {};
if (process.argv[3]) {
  try {
    args = JSON.parse(process.argv[3]);
  } catch {
    console.error("args inválidos (JSON):", process.argv[3]);
    process.exit(1);
  }
}

const ws = new WebSocket(`ws://127.0.0.1:${port}/agent?token=${encodeURIComponent(token)}`);
const id = crypto.randomUUID();
const timer = setTimeout(() => {
  console.error("TIMEOUT: daemon ou extensão não responderam em 15s");
  process.exit(1);
}, 15_000);

ws.on("open", () => {
  ws.send(JSON.stringify({ type: "cmd", id, cmd, args }));
});

ws.on("message", (raw) => {
  const msg = JSON.parse(String(raw));
  if (msg.type === "result" && msg.id === id) {
    clearTimeout(timer);
    if (msg.ok) {
      const out = JSON.stringify(msg.data, null, 1);
      console.log(out.length > 3000 ? out.slice(0, 3000) + "\n…[truncado]" : out);
      process.exit(0);
    } else {
      console.error("ERRO:", msg.error);
      process.exit(1);
    }
  }
});

ws.on("error", (e) => {
  clearTimeout(timer);
  console.error("Falha ao conectar no daemon:", e.message);
  console.error("→ o daemon está rodando? (porta", port + ")");
  process.exit(1);
});

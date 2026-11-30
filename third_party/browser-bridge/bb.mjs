// Cliente direto do daemon browser-bridge para uso em sessão (sem MCP).
// Uso: node bb.mjs <cmd> ['{"json":"args"}'] [arquivo-saida-png]
import { readFileSync, writeFileSync } from "node:fs";
import os from "node:os";
import WebSocket from "ws";

const [cmd, argsJson, outFile] = process.argv.slice(2);
const token = readFileSync(`${os.homedir()}/.browser-bridge/token.txt`, "utf8").trim();
const ws = new WebSocket(`ws://127.0.0.1:9223/agent?token=${encodeURIComponent(token)}`);

const timeout = setTimeout(() => {
  console.error("TIMEOUT: extensão não respondeu (badge ON? aba aberta?)");
  process.exit(2);
}, 45000);

ws.on("open", () => {
  ws.send(JSON.stringify({ type: "cmd", id: `bb-${Date.now()}`, cmd, args: argsJson ? JSON.parse(argsJson) : {} }));
});
ws.on("message", (raw) => {
  const msg = JSON.parse(String(raw));
  if (msg.type === "pong") return;
  clearTimeout(timeout);
  if (msg.ok === false) {
    console.error("ERRO:", msg.error);
    process.exit(1);
  }
  const data = msg.data ?? msg;
  if (data?.data && data?.mimeType?.includes("png") && outFile) {
    writeFileSync(outFile, Buffer.from(data.data, "base64"));
    console.log(`PNG salvo em ${outFile}`);
  } else {
    console.log(JSON.stringify(data, null, 1));
  }
  ws.close();
  process.exit(0);
});
ws.on("error", (e) => {
  clearTimeout(timeout);
  console.error("WS erro:", e.message);
  process.exit(1);
});

#!/usr/bin/env node
import { StdioServerTransport } from "@modelcontextprotocol/sdk/server/stdio.js";
import { HostBridge } from "./host-bridge.js";
import { AgentClientBridge } from "./agent-bridge.js";
import { createMcpServer } from "./mcp-server.js";
import { loadOrCreateToken, log, portFromEnv, tokenFilePath, type Bridge } from "./util.js";

const port = portFromEnv();
const token = loadOrCreateToken();

if (process.argv.includes("--token")) {
  console.log(token);
  process.exit(0);
}

let bridge: Bridge;

// Referência estável para o MCP: aponta sempre para a ponte ativa atual.
const bridgeRef: Bridge = {
  sendCommand: (cmd, args, timeoutMs) => bridge.sendCommand(cmd, args, timeoutMs),
  info: () => bridge.info(),
  close: () => bridge.close(),
};

let primaryRetryTimer: NodeJS.Timeout | null = null;

function schedulePrimaryRetry(): void {
  if (primaryRetryTimer) return;
  primaryRetryTimer = setTimeout(async () => {
    primaryRetryTimer = null;
    const previous = bridge;
    try {
      const host = await HostBridge.create(port, token);
      previous.close();
      bridge = host;
      log(`assumiu como daemon primário na porta ${port}`);
    } catch {
      // Porta ocupada de novo — volta para modo agente.
      bridge = new AgentClientBridge(port, token, schedulePrimaryRetry);
    }
  }, 5_000);
  primaryRetryTimer.unref?.();
}

async function main(): Promise<void> {
  try {
    bridge = await HostBridge.create(port, token);
    log(`daemon primário escutando em ws://127.0.0.1:${port}`);
  } catch (err) {
    const code = (err as NodeJS.ErrnoException)?.code;
    if (code === "EADDRINUSE") {
      log(`porta ${port} já em uso — iniciando em modo agente (repassa ao daemon primário)`);
      bridge = new AgentClientBridge(port, token, schedulePrimaryRetry);
    } else {
      throw err;
    }
  }

  log(`token em ${tokenFilePath()}`);
  log("servidor MCP ativo (stdio)");

  const server = createMcpServer(bridgeRef);
  await server.connect(new StdioServerTransport());

  const shutdown = () => {
    bridge.close();
    process.exit(0);
  };
  process.on("SIGINT", shutdown);
  process.on("SIGTERM", shutdown);
}

main().catch((e) => {
  log("erro fatal:", e instanceof Error ? (e.stack ?? e.message) : String(e));
  process.exit(1);
});

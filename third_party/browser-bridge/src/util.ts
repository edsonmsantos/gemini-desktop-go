import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import crypto from "node:crypto";

/** Log exclusivamente para stderr — stdout é o canal do MCP (stdio). */
export function log(...args: unknown[]): void {
  const ts = new Date().toISOString();
  console.error(`[browser-bridge ${ts}]`, ...args);
}

export class BridgeError extends Error {
  constructor(
    public code: string,
    message: string,
  ) {
    super(message);
    this.name = "BridgeError";
  }
}

export function tokenFilePath(): string {
  return path.join(os.homedir(), ".browser-bridge", "token.txt");
}

/** Token compartilhado entre daemon e extensão. Override p/ testes: BROWSER_BRIDGE_TOKEN. */
export function loadOrCreateToken(): string {
  const env = process.env.BROWSER_BRIDGE_TOKEN;
  if (env) return env;
  const file = tokenFilePath();
  try {
    const t = fs.readFileSync(file, "utf8").trim();
    if (t) return t;
  } catch {
    // arquivo ainda não existe
  }
  const t = crypto.randomBytes(24).toString("base64url");
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, t + "\n", { mode: 0o600 });
  return t;
}

export function portFromEnv(): number {
  const p = Number(process.env.BROWSER_BRIDGE_PORT ?? 9223);
  return Number.isFinite(p) && p > 0 && p < 65536 ? p : 9223;
}

export interface BridgeInfo {
  mode: "primary" | "agente";
  port: number;
  extensionConnected: boolean | null; // null = desconhecido (modo agente)
  extensions: { name: string; version: string }[];
}

/** Interface estável usada pelo MCP; implementada por HostBridge e AgentClientBridge. */
export interface Bridge {
  sendCommand(cmd: string, args?: unknown, timeoutMs?: number): Promise<unknown>;
  info(): BridgeInfo;
  close(): void;
}

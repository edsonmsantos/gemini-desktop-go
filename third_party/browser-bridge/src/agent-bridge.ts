import crypto from "node:crypto";
import WebSocket from "ws";
import { BridgeError, log, type Bridge, type BridgeInfo } from "./util.js";

interface Pending {
  resolve: (v: unknown) => void;
  reject: (e: Error) => void;
  timer: NodeJS.Timeout;
}

const sleep = (ms: number) => new Promise<void>((r) => setTimeout(r, ms));

/**
 * Modo "agente"/shadow: outro processo browser-bridge já ocupa a porta.
 * Este processo conecta ao primário e apenas encaminha comandos.
 * Se o primário sumir, avisa o supervisor (onPrimaryRetry) para tentar
 * assumir a porta ele mesmo.
 */
export class AgentClientBridge implements Bridge {
  private ws: WebSocket | null = null;
  private readonly pending = new Map<string, Pending>();
  private failures = 0;
  private stopped = false;

  constructor(
    readonly port: number,
    private readonly token: string,
    private readonly onPrimaryRetry: () => void,
  ) {
    void this.loop();
  }

  private async loop(): Promise<void> {
    while (!this.stopped) {
      if (this.ws && this.ws.readyState === WebSocket.OPEN) {
        await sleep(2_000);
        continue;
      }
      await this.tryConnect();
      if (this.ws && this.ws.readyState === WebSocket.OPEN) continue;
      if (this.failures >= 5) {
        log("daemon primário inacessível há um tempo — tentando assumir a porta…");
        this.onPrimaryRetry();
        return;
      }
      await sleep(1_000);
    }
  }

  private tryConnect(): Promise<void> {
    if (this.ws && this.ws.readyState === WebSocket.OPEN) return Promise.resolve();
    return new Promise((resolve) => {
      let settled = false;
      const ws = new WebSocket(`ws://127.0.0.1:${this.port}/agent?token=${encodeURIComponent(this.token)}`);
      const done = (ok: boolean) => {
        if (settled) return;
        settled = true;
        if (!ok) {
          try {
            ws.terminate();
          } catch {
            /* ignore */
          }
        }
        resolve();
      };
      const timer = setTimeout(() => done(false), 3_000);
      ws.once("open", () => {
        clearTimeout(timer);
        this.ws = ws;
        this.failures = 0;
        log(`conectado ao daemon primário na porta ${this.port} (modo agente)`);
        done(true);
      });
      ws.once("error", () => {
        clearTimeout(timer);
        this.failures++;
        done(false);
      });
      ws.once("close", () => {
        if (this.ws === ws) {
          this.ws = null;
          this.rejectAllPending("Conexão com o daemon primário foi perdida.");
        }
      });
      ws.on("message", (raw) => this.onMessage(String(raw)));
    });
  }

  private onMessage(raw: string): void {
    let msg: Record<string, unknown>;
    try {
      msg = JSON.parse(raw) as Record<string, unknown>;
    } catch {
      return;
    }
    if (msg.type === "ping") {
      this.ws?.send(JSON.stringify({ type: "pong" }));
      return;
    }
    if (msg.type === "result") {
      const id = String(msg.id);
      const p = this.pending.get(id);
      if (!p) return;
      this.pending.delete(id);
      clearTimeout(p.timer);
      if (msg.ok) p.resolve(msg.data);
      else p.reject(new BridgeError("CMD_FAILED", String(msg.error ?? "erro desconhecido no daemon primário")));
    }
  }

  async sendCommand(cmd: string, args?: unknown, timeoutMs = 30_000): Promise<unknown> {
    const ws = this.ws;
    if (!ws || ws.readyState !== WebSocket.OPEN) {
      throw new BridgeError(
        "NO_DAEMON",
        "Este processo está em modo agente e o daemon primário não está acessível. " +
          "Feche e reabra o cliente de IA para reconectar.",
      );
    }
    const id = crypto.randomUUID();
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new BridgeError("TIMEOUT", `Comando "${cmd}" expirou após ${Math.round(timeoutMs / 1000)}s.`));
      }, timeoutMs);
      this.pending.set(id, { resolve, reject, timer });
      ws.send(JSON.stringify({ type: "cmd", id, cmd, args: args ?? {} }));
    });
  }

  private rejectAllPending(reason: string): void {
    for (const [, p] of this.pending) {
      clearTimeout(p.timer);
      p.reject(new BridgeError("NO_DAEMON", reason));
    }
    this.pending.clear();
  }

  info(): BridgeInfo {
    return {
      mode: "agente",
      port: this.port,
      extensionConnected: null,
      extensions: [],
    };
  }

  close(): void {
    this.stopped = true;
    this.rejectAllPending("daemon encerrando");
    try {
      this.ws?.close();
    } catch {
      /* ignore */
    }
    this.ws = null;
  }
}

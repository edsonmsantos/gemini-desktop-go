import http, { type IncomingMessage, type ServerResponse } from "node:http";
import fs from "node:fs";
import crypto from "node:crypto";
import { WebSocketServer, WebSocket } from "ws";
import { BridgeError, log, type Bridge, type BridgeInfo } from "./util.js";
import { defaultCache } from "./cache.js";
import { renderCacheDashboardHtml } from "./cache-dashboard.js";

interface Pending {
  resolve: (v: unknown) => void;
  reject: (e: Error) => void;
  timer: NodeJS.Timeout;
}

interface ExtConn {
  ws: WebSocket;
  name: string;
  version: string;
  alive: boolean;
}

interface AgentConn {
  ws: WebSocket;
  alive: boolean;
}

type Role = "extension" | "agent";

/**
 * Daemon primário: hospeda o servidor HTTP + WS (127.0.0.1) que a extensão do navegador
 * conecta, os "agentes" (outros processos browser-bridge em modo shadow), e o painel de cache.
 */
export class HostBridge implements Bridge {
  private readonly httpServer: http.Server;
  private readonly wss: WebSocketServer;
  private readonly extConns = new Map<WebSocket, ExtConn>();
  private readonly agentConns = new Map<WebSocket, AgentConn>();
  private readonly pending = new Map<string, Pending>();
  private readonly heartbeat: NodeJS.Timeout;
  private closed = false;

  private constructor(
    readonly port: number,
    private readonly token: string,
  ) {
    this.httpServer = http.createServer((req, res) => this.handleHttp(req, res));
    this.wss = new WebSocketServer({
      server: this.httpServer,
      maxPayload: 64 * 1024 * 1024, // screenshots em base64 podem ficar grandes
    });
    this.wss.on("error", (e: Error) => log("erro wss:", e.message));
    this.wss.on("connection", (ws, req) => this.onConnection(ws, req));
    this.heartbeat = setInterval(() => this.sweep(), 25_000);
    this.heartbeat.unref?.();
  }

  static create(port: number, token: string): Promise<HostBridge> {
    return new Promise((resolve, reject) => {
      const hb = new HostBridge(port, token);
      const onError = (err: Error) => {
        hb.httpServer.removeAllListeners("listening");
        void hb.close();
        reject(err);
      };
      hb.httpServer.once("error", onError);
      hb.httpServer.once("listening", () => {
        hb.httpServer.removeListener("error", onError);
        hb.httpServer.on("error", (e: Error) => log("erro no servidor HTTP/WS:", e.message));
        resolve(hb);
      });
      hb.httpServer.listen(port, "127.0.0.1");
    });
  }

  private onConnection(ws: WebSocket, req: IncomingMessage): void {
    let url: URL;
    try {
      url = new URL(req.url ?? "/", "http://127.0.0.1");
    } catch {
      ws.close();
      return;
    }

    if (url.searchParams.get("token") !== this.token) {
      log("conexão recusada (token inválido) de", req.socket.remoteAddress);
      ws.close(4001, "token inválido");
      return;
    }

    const role: Role = url.pathname === "/agent" ? "agent" : "extension";

    if (role === "extension") {
      const origin = req.headers.origin ?? "";
      if (origin && !origin.startsWith("chrome-extension://")) {
        log("conexão recusada (origem não é extensão):", origin);
        ws.close(4003, "origem não permitida");
        return;
      }
      const ext: ExtConn = { ws, name: "desconhecido", version: "?", alive: true };
      this.extConns.set(ws, ext);
      ws.on("pong", () => {
        ext.alive = true;
      });
      log("extensão conectada:", origin || "(sem origin)");
    } else {
      const agent: AgentConn = { ws, alive: true };
      this.agentConns.set(ws, agent);
      ws.on("pong", () => {
        agent.alive = true;
      });
      log("cliente agente conectado");
    }

    ws.on("message", (raw) => this.onMessage(ws, role, String(raw)));
    ws.on("close", () => this.onClose(ws, role));
    ws.on("error", () => {
      /* o evento close trata a limpeza */
    });
  }

  private onMessage(ws: WebSocket, role: Role, raw: string): void {
    let msg: Record<string, unknown>;
    try {
      msg = JSON.parse(raw) as Record<string, unknown>;
    } catch {
      return;
    }

    if (msg.type === "ping") {
      if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: "pong" }));
      return;
    }

    if (msg.type === "hello" && role === "extension") {
      const ext = this.extConns.get(ws);
      if (ext) {
        ext.name = String(msg.name ?? ext.name);
        ext.version = String(msg.version ?? ext.version);
        log(`extensão identificada: ${ext.name} v${ext.version}`);
      }
      return;
    }

    if (msg.type === "result") {
      const id = String(msg.id);
      const p = this.pending.get(id);
      if (!p) return;
      this.pending.delete(id);
      clearTimeout(p.timer);
      if (msg.ok) {
        p.resolve(msg.data);
      } else {
        p.reject(new BridgeError("CMD_FAILED", String(msg.error ?? "erro desconhecido na extensão")));
      }
      return;
    }

    // Cliente agente encaminhando um comando → repassa para a extensão.
    if (msg.type === "cmd" && role === "agent" && typeof msg.id === "string" && typeof msg.cmd === "string") {
      this.sendCommand(msg.cmd, msg.args).then(
        (data) => {
          if (ws.readyState === WebSocket.OPEN) {
            ws.send(JSON.stringify({ type: "result", id: msg.id, ok: true, data }));
          }
        },
        (err: Error) => {
          if (ws.readyState === WebSocket.OPEN) {
            ws.send(JSON.stringify({ type: "result", id: msg.id, ok: false, error: err.message }));
          }
        },
      );
    }
  }

  private pickExtension(): ExtConn | undefined {
    for (const ext of this.extConns.values()) {
      if (ext.ws.readyState === WebSocket.OPEN) return ext;
    }
    return undefined;
  }

  async sendCommand(cmd: string, args?: unknown, timeoutMs = 30_000): Promise<unknown> {
    const ext = this.pickExtension();
    if (!ext) {
      throw new BridgeError(
        "NO_BROWSER",
        "Nenhuma extensão do navegador está conectada ao daemon. " +
          "Abra o Brave e verifique: 1) a extensão Browser Bridge está carregada e ativa; " +
          "2) o token nas opções da extensão confere com o do daemon (rode `npm run token` para ver); " +
          "3) não há erro na página brave://extensions.",
      );
    }
    const id = crypto.randomUUID();
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new BridgeError("TIMEOUT", `Comando "${cmd}" expirou após ${Math.round(timeoutMs / 1000)}s.`));
      }, timeoutMs);
      this.pending.set(id, {
        resolve: (data) => {
          this.maybeCacheResponse(cmd, args, data);
          resolve(data);
        },
        reject,
        timer,
      });
      ext.ws.send(JSON.stringify({ type: "cmd", id, cmd, args: args ?? {} }));
    });
  }

  private maybeCacheResponse(cmd: string, args: unknown, data: unknown): void {
    if (!data || typeof data !== "object") return;
    try {
      const d = data as Record<string, unknown>;
      const url = String(d.url ?? "");
      const title = String(d.title ?? "");

      if (cmd === "screenshot") {
        if (typeof d.data === "string" && d.data.length > 0) {
          defaultCache.save({
            url,
            title,
            contentType: "screenshot",
            imageBase64: d.data,
            mimeType: String(d.mimeType || "image/png"),
          });
        }
      } else if (cmd === "somScreenshot") {
        if (typeof d.data === "string" && d.data.length > 0) {
          defaultCache.save({
            url,
            title,
            contentType: "som_screenshot",
            payload: d.legend ?? d.interactives ?? d.items,
            imageBase64: d.data,
            mimeType: String(d.mimeType || "image/jpeg"),
          });
        }
      } else if (cmd === "getContent" || cmd === "content") {
        const payload = d.content ?? d.text ?? (typeof d.formattedText === "string" ? d.formattedText : undefined);
        if (payload != null) {
          defaultCache.save({
            url,
            title,
            contentType: "content",
            payload,
          });
        }
      } else if (cmd === "getInteractives" || cmd === "interactives") {
        const payload = d.interactives ?? d.formattedText ?? d.items;
        if (payload != null) {
          defaultCache.save({
            url,
            title,
            contentType: "interactives",
            payload,
          });
        }
      } else if (cmd === "getHtml" || cmd === "html") {
        if (typeof d.html === "string") {
          defaultCache.save({
            url,
            title,
            contentType: "html",
            payload: d.html,
          });
        }
      } else if (cmd === "getApiData") {
        if (Array.isArray(d.entries) && d.entries.length > 0) {
          defaultCache.save({
            url,
            title,
            contentType: "api_data",
            payload: d.entries,
          });
        }
      }
    } catch (e) {
      log(`erro ao salvar no cache central: ${(e as Error).message}`);
    }
  }

  private onClose(ws: WebSocket, role: Role): void {
    if (role === "extension") {
      this.extConns.delete(ws);
      log("extensão desconectada");
      // Comandos em voo morreram junto — rejeita na hora em vez de esperar timeout.
      for (const [id, p] of this.pending) {
        clearTimeout(p.timer);
        this.pending.delete(id);
        p.reject(new BridgeError("NO_BROWSER", "A extensão desconectou durante o comando."));
      }
    } else {
      this.agentConns.delete(ws);
      log("cliente agente desconectado");
    }
  }

  /** Protocol ping frames; conexões mudas (sem pong) são terminadas. */
  private sweep(): void {
    const check = (alive: boolean, ping: () => void): boolean => {
      if (!alive) return false;
      try {
        ping();
      } catch {
        /* close cuida */
      }
      return true;
    };
    for (const [ws, ext] of this.extConns) {
      if (!check(ext.alive, () => ws.ping())) {
        ws.terminate();
        continue;
      }
      ext.alive = false;
    }
    for (const [ws, agent] of this.agentConns) {
      if (!check(agent.alive, () => ws.ping())) {
        ws.terminate();
        continue;
      }
      agent.alive = false;
    }
  }

  info(): BridgeInfo {
    return {
      mode: "primary",
      port: this.port,
      extensionConnected: this.extConns.size > 0,
      extensions: [...this.extConns.values()].map((e) => ({ name: e.name, version: e.version })),
    };
  }

  async close(): Promise<void> {
    if (this.closed) return;
    this.closed = true;
    clearInterval(this.heartbeat);
    for (const [, p] of this.pending) {
      clearTimeout(p.timer);
      p.reject(new BridgeError("SHUTDOWN", "daemon encerrando"));
    }
    this.pending.clear();
    for (const ws of [...this.extConns.keys(), ...this.agentConns.keys()]) {
      try {
        ws.close();
      } catch {
        /* ignore */
      }
    }
    await new Promise<void>((resolve) => this.wss.close(() => resolve()));
    await new Promise<void>((resolve) => this.httpServer.close(() => resolve()));
  }

  private handleHttp(req: IncomingMessage, res: ServerResponse): void {
    res.setHeader("Access-Control-Allow-Origin", "*");
    res.setHeader("Access-Control-Allow-Methods", "GET, POST, OPTIONS");
    res.setHeader("Access-Control-Allow-Headers", "Content-Type");

    if (req.method === "OPTIONS") {
      res.writeHead(204);
      res.end();
      return;
    }

    const u = new URL(req.url ?? "/", "http://127.0.0.1");

    if (u.pathname === "/api/stats") {
      const stats = defaultCache.stats();
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify(stats));
      return;
    }

    if (u.pathname === "/api/query") {
      const q = u.searchParams.get("query") || u.searchParams.get("q") || u.searchParams.get("url") || undefined;
      const domain = u.searchParams.get("domain") || undefined;
      const contentType = u.searchParams.get("contentType") || undefined;
      const limit = Number(u.searchParams.get("limit")) || 60;
      const entries = defaultCache.query({ query: q, domain, contentType, limit });
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify(entries));
      return;
    }

    if (u.pathname === "/api/entry") {
      const id = Number(u.searchParams.get("id"));
      const includeImage = u.searchParams.get("includeImage") === "true";
      if (!id) {
        res.writeHead(400, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ error: "id required" }));
        return;
      }
      const entry = defaultCache.getById(id, includeImage);
      if (!entry) {
        res.writeHead(404, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ error: "not found" }));
        return;
      }
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify(entry));
      return;
    }

    if (u.pathname === "/api/image") {
      const id = Number(u.searchParams.get("id"));
      if (!id) {
        res.writeHead(400);
        res.end();
        return;
      }
      const imgPath = defaultCache.getImagePath(id);
      if (!imgPath || !fs.existsSync(imgPath)) {
        res.writeHead(404);
        res.end();
        return;
      }
      let mime = "image/png";
      try {
        const fd = fs.openSync(imgPath, "r");
        const header = Buffer.alloc(4);
        fs.readSync(fd, header, 0, 4, 0);
        fs.closeSync(fd);
        if (header[0] === 0xff && header[1] === 0xd8 && header[2] === 0xff) {
          mime = "image/jpeg";
        } else if (header[0] === 0x52 && header[1] === 0x49 && header[2] === 0x46 && header[3] === 0x46) {
          mime = "image/webp";
        } else if (header[0] === 0x89 && header[1] === 0x50 && header[2] === 0x4e && header[3] === 0x47) {
          mime = "image/png";
        }
      } catch {
        if (imgPath.endsWith(".jpg") || imgPath.endsWith(".jpeg")) mime = "image/jpeg";
      }
      const stat = fs.statSync(imgPath);
      res.writeHead(200, {
        "Content-Type": mime,
        "Cache-Control": "public, max-age=86400",
        "Content-Length": stat.size,
      });
      fs.createReadStream(imgPath).pipe(res);
      return;
    }

    if (u.pathname === "/api/delete" && req.method === "POST") {
      const id = Number(u.searchParams.get("id"));
      if (!id) {
        res.writeHead(400, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ error: "id required" }));
        return;
      }
      const deleted = defaultCache.deleteById(id);
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ ok: true, deleted }));
      return;
    }

    if (u.pathname === "/api/clean-expired" && req.method === "POST") {
      const cleaned = defaultCache.cleanExpired();
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ ok: true, cleaned }));
      return;
    }

    if (u.pathname === "/api/clear-all" && req.method === "POST") {
      const result = defaultCache.clearAll();
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ ok: true, ...result }));
      return;
    }

    if (u.pathname === "/" || u.pathname === "/cache" || u.pathname === "/index.html") {
      res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
      res.end(renderCacheDashboardHtml());
      return;
    }

    res.writeHead(404, { "Content-Type": "text/plain" });
    res.end("Not Found");
  }
}

import { DatabaseSync } from "node:sqlite";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import crypto from "node:crypto";
import { log } from "./util.js";

export interface CacheEntry {
  id: number;
  url: string;
  domain: string;
  title: string;
  contentType: "content" | "html" | "interactives" | "screenshot" | "som_screenshot" | "api_data";
  payloadSnippet?: string;
  hasImage: boolean;
  imageRelPath: string | null;
  mimeType: string;
  sizeBytes: number;
  tokenEstimate: number;
  createdAt: number;
  ageMinutes: number;
}

export class CacheManager {
  private db: DatabaseSync;
  private storageDir: string;
  public static readonly TTL_MS = 48 * 60 * 60 * 1000; // 48 horas

  constructor(customBaseDir?: string) {
    const baseDir = customBaseDir || process.env.BROWSER_BRIDGE_DIR || path.join(os.homedir(), ".browser-bridge");
    const dbPath = path.join(baseDir, "cache.db");
    this.storageDir = path.join(baseDir, "storage");

    fs.mkdirSync(baseDir, { recursive: true });
    fs.mkdirSync(this.storageDir, { recursive: true });

    this.db = new DatabaseSync(dbPath);
    this.initDb();
    this.cleanExpired();
  }

  private initDb(): void {
    this.db.exec(`
      PRAGMA journal_mode = WAL;
      PRAGMA synchronous = NORMAL;

      CREATE TABLE IF NOT EXISTS page_cache (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        url TEXT NOT NULL,
        domain TEXT NOT NULL,
        title TEXT,
        content_type TEXT NOT NULL,
        payload TEXT,
        image_rel_path TEXT,
        mime_type TEXT,
        size_bytes INTEGER NOT NULL,
        token_estimate INTEGER NOT NULL,
        created_at INTEGER NOT NULL
      );

      CREATE INDEX IF NOT EXISTS idx_page_cache_url ON page_cache(url);
      CREATE INDEX IF NOT EXISTS idx_page_cache_domain ON page_cache(domain);
      CREATE INDEX IF NOT EXISTS idx_page_cache_type ON page_cache(content_type);
      CREATE INDEX IF NOT EXISTS idx_page_cache_created ON page_cache(created_at);
    `);
  }

  /** Remove registros com mais de 48h e seus respectivos arquivos em disco. */
  public cleanExpired(): number {
    try {
      const cutoff = Date.now() - CacheManager.TTL_MS;
      const expired = this.db
        .prepare("SELECT id, image_rel_path FROM page_cache WHERE created_at < ?")
        .all(cutoff) as Array<{ id: number; image_rel_path: string | null }>;

      for (const row of expired) {
        if (row.image_rel_path) {
          const fullPath = path.join(this.storageDir, row.image_rel_path);
          try {
            if (fs.existsSync(fullPath)) fs.unlinkSync(fullPath);
          } catch (e) {
            log("Erro ao remover imagem expirada do cache:", fullPath, e);
          }
        }
      }

      const res = this.db.prepare("DELETE FROM page_cache WHERE created_at < ?").run(cutoff);
      return Number(res.changes ?? 0);
    } catch (e) {
      log("Erro na limpeza periódica do cache:", e);
      return 0;
    }
  }

  /** Salva entrada no cache e imagem associada no disco se houver. */
  public save(entry: {
    url: string;
    title?: string;
    contentType: "content" | "html" | "interactives" | "screenshot" | "som_screenshot" | "api_data";
    payload?: unknown;
    imageBase64?: string;
    mimeType?: string;
  }): number {
    try {
      // Deduplica se idêntico nos últimos 2 segundos
      const recent = this.db.prepare(`
        SELECT id FROM page_cache 
        WHERE url = ? AND content_type = ? AND created_at >= ?
        ORDER BY id DESC LIMIT 1
      `).get(entry.url || "", entry.contentType, Date.now() - 2000) as { id: number } | undefined;
      if (recent) {
        return recent.id;
      }

      let domain = "unknown";
      try {
        if (entry.url && entry.url.startsWith("http")) {
          domain = new URL(entry.url).hostname;
        } else if (entry.url) {
          domain = entry.url.split("/")[0] || "unknown";
        }
      } catch {
        domain = "unknown";
      }

      let imageRelPath: string | null = null;
      let imgSizeBytes = 0;
      let finalMime = entry.mimeType || "text/plain";

      if (entry.imageBase64) {
        const today = new Date().toISOString().slice(0, 10);
        const dayDir = path.join(this.storageDir, today);
        fs.mkdirSync(dayDir, { recursive: true });

        const buf = Buffer.from(entry.imageBase64, "base64");
        imgSizeBytes = buf.length;

        let ext = "png";
        if (buf.length >= 3 && buf[0] === 0xff && buf[1] === 0xd8 && buf[2] === 0xff) {
          ext = "jpg";
          finalMime = "image/jpeg";
        } else if (buf.length >= 4 && buf[0] === 0x89 && buf[1] === 0x50 && buf[2] === 0x4e && buf[3] === 0x47) {
          ext = "png";
          finalMime = "image/png";
        } else if (buf.length >= 4 && buf[0] === 0x52 && buf[1] === 0x49 && buf[2] === 0x46 && buf[3] === 0x46) {
          ext = "webp";
          finalMime = "image/webp";
        } else if (entry.mimeType?.includes("jpeg")) {
          ext = "jpg";
          finalMime = "image/jpeg";
        } else if (entry.mimeType?.includes("webp")) {
          ext = "webp";
          finalMime = "image/webp";
        } else {
          ext = "png";
          finalMime = "image/png";
        }

        const filename = `${Date.now()}_${crypto.randomBytes(6).toString("hex")}.${ext}`;
        imageRelPath = path.join(today, filename);
        const fullPath = path.join(this.storageDir, imageRelPath);
        fs.writeFileSync(fullPath, buf);
      }

      let payloadStr: string | null = null;
      if (entry.payload != null) {
        payloadStr = typeof entry.payload === "string" ? entry.payload : JSON.stringify(entry.payload, null, 2);
      }

      const totalSizeBytes = (payloadStr ? Buffer.byteLength(payloadStr, "utf8") : 0) + imgSizeBytes;
      const tokenEstimate = payloadStr ? Math.round(payloadStr.length / 4) : Math.round(imgSizeBytes / 250);

      const stmt = this.db.prepare(`
        INSERT INTO page_cache (
          url, domain, title, content_type, payload, image_rel_path, mime_type, size_bytes, token_estimate, created_at
        ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
      `);

      const result = stmt.run(
        entry.url || "",
        domain,
        entry.title || "",
        entry.contentType,
        payloadStr,
        imageRelPath,
        finalMime,
        totalSizeBytes,
        tokenEstimate,
        Date.now(),
      );

      return Number(result.lastInsertRowid ?? 0);
    } catch (e) {
      log("Falha ao salvar no cache SQLite:", e);
      return 0;
    }
  }

  /** Consulta itens recentes no cache com filtro opcional por conteúdo, url, domínio ou tipo. */
  public query(opts: {
    query?: string;
    url?: string;
    domain?: string;
    contentType?: string;
    limit?: number;
  }): CacheEntry[] {
    this.cleanExpired();
    const limit = Math.min(opts.limit ?? 50, 100);
    const conditions: string[] = [];
    const params: Array<string | number> = [];

    const searchTerm = opts.query || opts.url;
    if (searchTerm) {
      conditions.push("(url LIKE ? OR title LIKE ? OR payload LIKE ?)");
      params.push(`%${searchTerm}%`, `%${searchTerm}%`, `%${searchTerm}%`);
    }
    if (opts.domain) {
      conditions.push("domain LIKE ?");
      params.push(`%${opts.domain}%`);
    }
    if (opts.contentType) {
      conditions.push("content_type = ?");
      params.push(opts.contentType);
    }

    const where = conditions.length ? `WHERE ${conditions.join(" AND ")}` : "";
    const sql = `
      SELECT id, url, domain, title, content_type, payload, image_rel_path, mime_type, size_bytes, token_estimate, created_at
      FROM page_cache
      ${where}
      ORDER BY created_at DESC
      LIMIT ?
    `;
    params.push(limit);

    const rows = this.db.prepare(sql).all(...params) as Array<{
      id: number;
      url: string;
      domain: string;
      title: string | null;
      content_type: string;
      payload: string | null;
      image_rel_path: string | null;
      mime_type: string;
      size_bytes: number;
      token_estimate: number;
      created_at: number;
    }>;

    const now = Date.now();
    return rows.map((r) => ({
      id: r.id,
      url: r.url,
      domain: r.domain,
      title: r.title ?? "",
      contentType: r.content_type as CacheEntry["contentType"],
      payloadSnippet: r.payload ? (r.payload.length > 500 ? r.payload.slice(0, 500) + "…" : r.payload) : undefined,
      hasImage: !!r.image_rel_path,
      imageRelPath: r.image_rel_path,
      mimeType: r.mime_type,
      sizeBytes: r.size_bytes,
      tokenEstimate: r.token_estimate,
      createdAt: r.created_at,
      ageMinutes: Math.round((now - r.created_at) / 60000),
    }));
  }

  /** Retorna entrada completa por ID com suporte opcional a carregar a imagem em base64. */
  public getById(id: number, includeImage?: boolean): {
    id: number;
    url: string;
    domain: string;
    title: string;
    contentType: string;
    payload: string | null;
    mimeType: string;
    sizeBytes: number;
    createdAt: number;
    imageBase64?: string;
  } | null {
    const row = this.db
      .prepare(`
        SELECT id, url, domain, title, content_type, payload, image_rel_path, mime_type, size_bytes, created_at
        FROM page_cache WHERE id = ?
      `)
      .get(id) as {
      id: number;
      url: string;
      domain: string;
      title: string | null;
      content_type: string;
      payload: string | null;
      image_rel_path: string | null;
      mime_type: string;
      size_bytes: number;
      created_at: number;
    } | undefined;

    if (!row) return null;

    let imageBase64: string | undefined;
    if (includeImage && row.image_rel_path) {
      const fullPath = path.join(this.storageDir, row.image_rel_path);
      try {
        if (fs.existsSync(fullPath)) {
          imageBase64 = fs.readFileSync(fullPath).toString("base64");
        }
      } catch (e) {
        log("Erro lendo imagem do cache:", fullPath, e);
      }
    }

    return {
      id: row.id,
      url: row.url,
      domain: row.domain,
      title: row.title ?? "",
      contentType: row.content_type,
      payload: row.payload,
      mimeType: row.mime_type,
      sizeBytes: row.size_bytes,
      createdAt: row.created_at,
      imageBase64,
    };
  }

  /** Estatísticas globais do cache de 48h. */
  public stats(): {
    totalEntries: number;
    totalSizeBytes: number;
    entriesByType: Record<string, number>;
    oldestEntryHoursAgo: number;
  } {
    this.cleanExpired();
    const total = this.db.prepare("SELECT COUNT(*) as count, SUM(size_bytes) as total_size FROM page_cache").get() as {
      count: number;
      total_size: number | null;
    };

    const byType = this.db.prepare("SELECT content_type, COUNT(*) as count FROM page_cache GROUP BY content_type").all() as Array<{
      content_type: string;
      count: number;
    }>;

    const oldest = this.db.prepare("SELECT MIN(created_at) as oldest_ts FROM page_cache").get() as {
      oldest_ts: number | null;
    };

    const typeMap: Record<string, number> = {};
    for (const b of byType) {
      typeMap[b.content_type] = b.count;
    }

    const now = Date.now();
    const oldestAgo = oldest.oldest_ts ? Math.round((now - oldest.oldest_ts) / 3600000) : 0;

    return {
      totalEntries: Number(total.count ?? 0),
      totalSizeBytes: Number(total.total_size ?? 0),
      entriesByType: typeMap,
      oldestEntryHoursAgo: oldestAgo,
    };
  }

  /** Retorna o caminho absoluto do arquivo de imagem do registro, se existir. */
  public getImagePath(id: number): string | null {
    const row = this.db.prepare("SELECT image_rel_path FROM page_cache WHERE id = ?").get(id) as {
      image_rel_path: string | null;
    } | undefined;
    if (!row || !row.image_rel_path) return null;
    const fullPath = path.join(this.storageDir, row.image_rel_path);
    return fs.existsSync(fullPath) ? fullPath : null;
  }

  /** Exclui um registro específico e seu respectivo arquivo no disco. */
  public deleteById(id: number): boolean {
    const imgPath = this.getImagePath(id);
    if (imgPath) {
      try {
        if (fs.existsSync(imgPath)) fs.unlinkSync(imgPath);
      } catch (e) {
        log("Erro ao remover arquivo de imagem na exclusão de id:", id, e);
      }
    }
    const res = this.db.prepare("DELETE FROM page_cache WHERE id = ?").run(id);
    return Number(res.changes ?? 0) > 0;
  }

  /** Limpa todos os registros do cache e remove todos os arquivos em disco. */
  public clearAll(): { deletedEntries: number; deletedFiles: number } {
    let deletedFiles = 0;
    try {
      const rows = this.db.prepare("SELECT image_rel_path FROM page_cache WHERE image_rel_path IS NOT NULL").all() as Array<{
        image_rel_path: string;
      }>;
      for (const r of rows) {
        const fullPath = path.join(this.storageDir, r.image_rel_path);
        try {
          if (fs.existsSync(fullPath)) {
            fs.unlinkSync(fullPath);
            deletedFiles++;
          }
        } catch {
          /* ignore */
        }
      }
    } catch (e) {
      log("Erro ao remover arquivos na limpeza geral do cache:", e);
    }
    const res = this.db.prepare("DELETE FROM page_cache").run();
    return {
      deletedEntries: Number(res.changes ?? 0),
      deletedFiles,
    };
  }
}

export const defaultCache = new CacheManager();


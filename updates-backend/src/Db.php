<?php

namespace GeminiUpdates;

use PDO;
use PDOException;

class Db
{
    private PDO $pdo;

    public function __construct(string $dbPath)
    {
        $dir = dirname($dbPath);
        if (!is_dir($dir)) {
            mkdir($dir, 0755, true);
        }

        $this->pdo = new PDO("sqlite:" . $dbPath);
        $this->pdo->setAttribute(PDO::ATTR_ERRMODE, PDO::ERRMODE_EXCEPTION);
        $this->pdo->setAttribute(PDO::ATTR_DEFAULT_FETCH_MODE, PDO::FETCH_ASSOC);

        // Otimizações SQLite para concorrência e integridade
        $this->pdo->exec('PRAGMA journal_mode = WAL;');
        $this->pdo->exec('PRAGMA synchronous = NORMAL;');
        $this->pdo->exec('PRAGMA busy_timeout = 5000;');

        $this->initSchema();
    }

    private function initSchema(): void
    {
        $this->pdo->exec('
            CREATE TABLE IF NOT EXISTS releases (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                app TEXT NOT NULL,
                os TEXT NOT NULL,
                arch TEXT NOT NULL,
                version TEXT NOT NULL,
                filename TEXT NOT NULL,
                sha256 TEXT NOT NULL,
                size INTEGER NOT NULL,
                notes TEXT DEFAULT "",
                active INTEGER NOT NULL DEFAULT 1,
                created_at DATETIME DEFAULT CURRENT_TIMESTAMP
            );
            CREATE INDEX IF NOT EXISTS idx_releases_lookup 
                ON releases(app, os, arch, active, id DESC);
        ');

        // Cria índice UNIQUE explícito para funcionar tanto em bancos novos quanto existentes
        try {
            $this->pdo->exec('
                CREATE UNIQUE INDEX IF NOT EXISTS idx_releases_unique 
                ON releases(app, os, arch, version);
            ');
        } catch (PDOException $e) {
            // Em caso de duplicatas em banco pré-existente, mantém apenas a de maior ID
            $this->pdo->exec('
                DELETE FROM releases WHERE id NOT IN (
                    SELECT MAX(id) FROM releases GROUP BY app, os, arch, version
                );
            ');
            $this->pdo->exec('
                CREATE UNIQUE INDEX IF NOT EXISTS idx_releases_unique 
                ON releases(app, os, arch, version);
            ');
        }
    }

    public function getLatestActive(string $app, string $os, string $arch, string $channel = 'stable'): ?array
    {
        $stmt = $this->pdo->prepare('
            SELECT id, app, os, arch, version, filename, sha256, size, notes, active, created_at
            FROM releases
            WHERE app = :app AND os = :os AND arch = :arch AND active = 1
        ');
        $stmt->execute([
            ':app' => $app,
            ':os' => $os,
            ':arch' => $arch,
        ]);
        $rows = $stmt->fetchAll();
        if (empty($rows)) {
            return null;
        }

        // Se canal stable, filtra builds pré-release (ex: 0.5.0-dev.1) e nunca serve dev se não houver stable
        if ($channel === 'stable') {
            $stables = array_filter($rows, function (array $r): bool {
                $v = ltrim($r['version'], 'v');
                return strpos($v, '-') === false;
            });
            if (empty($stables)) {
                return null;
            }
            $rows = array_values($stables);
        }

        // Ordena por versão semver decrescente para garantir que o cliente sempre
        // receba a maior versão real, mesmo com hotfixes publicados fora de ordem.
        usort($rows, function (array $a, array $b): int {
            $va = ltrim($a['version'], 'v');
            $vb = ltrim($b['version'], 'v');
            return version_compare($vb, $va);
        });

        return $rows[0];
    }

    public function getById(int $id): ?array
    {
        $stmt = $this->pdo->prepare('
            SELECT id, app, os, arch, version, filename, sha256, size, notes, active, created_at
            FROM releases
            WHERE id = :id AND active = 1
            LIMIT 1
        ');
        $stmt->execute([':id' => $id]);
        $res = $stmt->fetch();
        return $res ?: null;
    }

    public function createRelease(
        string $app,
        string $os,
        string $arch,
        string $version,
        string $filename,
        string $sha256,
        int $size,
        string $notes = ''
    ): int {
        $stmt = $this->pdo->prepare('
            INSERT INTO releases (app, os, arch, version, filename, sha256, size, notes, active)
            VALUES (:app, :os, :arch, :version, :filename, :sha256, :size, :notes, 1)
            ON CONFLICT(app, os, arch, version) DO UPDATE SET
                filename = excluded.filename,
                sha256 = excluded.sha256,
                size = excluded.size,
                notes = excluded.notes,
                active = 1,
                created_at = CURRENT_TIMESTAMP
        ');
        $stmt->execute([
            ':app' => $app,
            ':os' => $os,
            ':arch' => $arch,
            ':version' => $version,
            ':filename' => $filename,
            ':sha256' => $sha256,
            ':size' => $size,
            ':notes' => $notes,
        ]);
        $id = (int)$this->pdo->lastInsertId();
        if ($id === 0) {
            // Se foi update via ON CONFLICT, recupera o id existente
            $sel = $this->pdo->prepare('SELECT id FROM releases WHERE app = ? AND os = ? AND arch = ? AND version = ?');
            $sel->execute([$app, $os, $arch, $version]);
            $id = (int)$sel->fetchColumn();
        }
        return $id;
    }

    public function deactivate(int $id): bool
    {
        $stmt = $this->pdo->prepare('
            UPDATE releases SET active = 0 WHERE id = :id
        ');
        $stmt->execute([':id' => $id]);
        return $stmt->rowCount() > 0;
    }

    public function deactivateByVersion(string $app, string $os, string $arch, string $version): int
    {
        $stmt = $this->pdo->prepare('
            UPDATE releases
            SET active = 0
            WHERE app = :app AND os = :os AND arch = :arch AND version = :version
        ');
        $stmt->execute([
            ':app' => $app,
            ':os' => $os,
            ':arch' => $arch,
            ':version' => $version,
        ]);
        return $stmt->rowCount();
    }
}

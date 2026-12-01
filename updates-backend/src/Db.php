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

        $this->initLicenseSchema();
    }

    private function initLicenseSchema(): void
    {
        $this->pdo->exec('
            CREATE TABLE IF NOT EXISTS licenses (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                email TEXT NOT NULL,
                google_sub TEXT,
                name TEXT DEFAULT "",
                note TEXT DEFAULT "",
                status TEXT NOT NULL DEFAULT "active",
                plan TEXT DEFAULT "default",
                expires_at DATETIME,
                created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
                updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
                last_seen_at DATETIME,
                last_seen_version TEXT DEFAULT "",
                last_seen_os TEXT DEFAULT ""
            );
            CREATE INDEX IF NOT EXISTS idx_licenses_status ON licenses(status);
            CREATE INDEX IF NOT EXISTS idx_licenses_sub ON licenses(google_sub);
        ');

        // E-mails são normalizados (lowercase) pela aplicação; índice único garante
        // que uma conta não seja cadastrada duas vezes.
        try {
            $this->pdo->exec('CREATE UNIQUE INDEX IF NOT EXISTS idx_licenses_email ON licenses(email);');
        } catch (PDOException $e) {
            $this->pdo->exec('
                DELETE FROM licenses WHERE id NOT IN (
                    SELECT MAX(id) FROM licenses GROUP BY email
                );
            ');
            $this->pdo->exec('CREATE UNIQUE INDEX IF NOT EXISTS idx_licenses_email ON licenses(email);');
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

    // ---------------------------------------------------------------- licenças

    private const LICENSE_COLUMNS = 'id, email, google_sub, name, note, status, plan, expires_at, created_at, updated_at, last_seen_at, last_seen_version, last_seen_os';

    /**
     * Localiza a licença de uma conta autenticada pelo Google.
     * Prioriza o `sub` (imutável); usa o e-mail apenas como fallback, permitindo
     * que o admin cadastre apenas o e-mail e o `sub` seja gravado no 1º acesso.
     */
    public function findLicense(string $email, ?string $sub = null): ?array
    {
        $email = self::normalizeEmail($email);
        $sub = $sub !== null && trim($sub) !== '' ? trim($sub) : null;

        if ($sub !== null) {
            $stmt = $this->pdo->prepare('SELECT ' . self::LICENSE_COLUMNS . ' FROM licenses WHERE google_sub = :sub LIMIT 1');
            $stmt->execute([':sub' => $sub]);
            $row = $stmt->fetch();
            if ($row) {
                return $row;
            }
        }

        if ($email === '') {
            return null;
        }

        $stmt = $this->pdo->prepare('SELECT ' . self::LICENSE_COLUMNS . ' FROM licenses WHERE email = :email LIMIT 1');
        $stmt->execute([':email' => $email]);
        $row = $stmt->fetch();
        return $row ?: null;
    }

    /** Grava o `sub` na primeira verificação e atualiza telemetria de acesso. */
    public function touchLicense(int $id, ?string $sub, string $version = '', string $os = ''): void
    {
        $stmt = $this->pdo->prepare('
            UPDATE licenses
            SET google_sub = COALESCE(NULLIF(:sub, \'\'), google_sub),
                last_seen_at = CURRENT_TIMESTAMP,
                last_seen_version = :version,
                last_seen_os = :os
            WHERE id = :id
        ');
        $stmt->execute([
            ':sub' => $sub ?? '',
            ':version' => $version,
            ':os' => $os,
            ':id' => $id,
        ]);
    }

    public function listLicenses(string $query = ''): array
    {
        if ($query !== '') {
            $stmt = $this->pdo->prepare('
                SELECT ' . self::LICENSE_COLUMNS . ' FROM licenses
                WHERE email LIKE :q OR name LIKE :q OR google_sub LIKE :q
                ORDER BY email ASC
            ');
            $stmt->execute([':q' => '%' . $query . '%']);
            return $stmt->fetchAll();
        }

        return $this->pdo
            ->query('SELECT ' . self::LICENSE_COLUMNS . ' FROM licenses ORDER BY email ASC')
            ->fetchAll();
    }

    public function getLicense(int $id): ?array
    {
        $stmt = $this->pdo->prepare('SELECT ' . self::LICENSE_COLUMNS . ' FROM licenses WHERE id = :id LIMIT 1');
        $stmt->execute([':id' => $id]);
        $row = $stmt->fetch();
        return $row ?: null;
    }

    public function createLicense(
        string $email,
        string $name = '',
        string $note = '',
        string $status = 'active',
        string $plan = 'default',
        ?string $expiresAt = null
    ): int {
        $stmt = $this->pdo->prepare('
            INSERT INTO licenses (email, name, note, status, plan, expires_at)
            VALUES (:email, :name, :note, :status, :plan, :expires_at)
        ');
        $stmt->execute([
            ':email' => self::normalizeEmail($email),
            ':name' => $name,
            ':note' => $note,
            ':status' => self::normalizeStatus($status),
            ':plan' => $plan,
            ':expires_at' => $expiresAt,
        ]);
        return (int)$this->pdo->lastInsertId();
    }

    public function updateLicense(
        int $id,
        string $email,
        string $name,
        string $note,
        string $status,
        string $plan,
        ?string $expiresAt
    ): bool {
        $stmt = $this->pdo->prepare('
            UPDATE licenses
            SET email = :email,
                name = :name,
                note = :note,
                status = :status,
                plan = :plan,
                expires_at = :expires_at,
                updated_at = CURRENT_TIMESTAMP
            WHERE id = :id
        ');
        $stmt->execute([
            ':email' => self::normalizeEmail($email),
            ':name' => $name,
            ':note' => $note,
            ':status' => self::normalizeStatus($status),
            ':plan' => $plan,
            ':expires_at' => $expiresAt,
            ':id' => $id,
        ]);
        return $stmt->rowCount() > 0;
    }

    public function deleteLicense(int $id): bool
    {
        $stmt = $this->pdo->prepare('DELETE FROM licenses WHERE id = :id');
        $stmt->execute([':id' => $id]);
        return $stmt->rowCount() > 0;
    }

    public function countLicenses(): int
    {
        return (int)$this->pdo->query('SELECT COUNT(*) FROM licenses')->fetchColumn();
    }

    public static function normalizeEmail(string $email): string
    {
        return strtolower(trim($email));
    }

    private static function normalizeStatus(string $status): string
    {
        return $status === 'suspended' ? 'suspended' : 'active';
    }
}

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
        $this->pdo->exec('PRAGMA foreign_keys = ON;');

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
        $this->initTelemetrySchema();
        $this->initLlmSchema();
        $this->initSkillsSchema();
    }

    /**
     * Schema de grupos de usuário e pacotes de skills distribuídos ao app desktop.
     */
    private function initSkillsSchema(): void
    {
        $this->pdo->exec("
            CREATE TABLE IF NOT EXISTS user_groups (
                id          INTEGER PRIMARY KEY AUTOINCREMENT,
                slug        TEXT NOT NULL UNIQUE,
                name        TEXT NOT NULL,
                description TEXT DEFAULT '',
                active      INTEGER NOT NULL DEFAULT 1,
                created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
                updated_at  DATETIME DEFAULT CURRENT_TIMESTAMP
            );

            CREATE TABLE IF NOT EXISTS license_groups (
                license_id  INTEGER NOT NULL,
                group_id    INTEGER NOT NULL,
                created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
                PRIMARY KEY (license_id, group_id),
                FOREIGN KEY(license_id) REFERENCES licenses(id) ON DELETE CASCADE,
                FOREIGN KEY(group_id)   REFERENCES user_groups(id) ON DELETE CASCADE
            );

            CREATE TABLE IF NOT EXISTS skill_packs (
                id                   INTEGER PRIMARY KEY AUTOINCREMENT,
                slug                 TEXT NOT NULL UNIQUE,
                name                 TEXT NOT NULL,
                description          TEXT DEFAULT '',
                version              TEXT NOT NULL,
                filename             TEXT NOT NULL,
                sha256               TEXT NOT NULL,
                size                 INTEGER NOT NULL,
                min_plan             TEXT NOT NULL DEFAULT 'free',
                skills_manifest_json TEXT NOT NULL DEFAULT '[]',
                active               INTEGER NOT NULL DEFAULT 1,
                created_at           DATETIME DEFAULT CURRENT_TIMESTAMP,
                updated_at           DATETIME DEFAULT CURRENT_TIMESTAMP
            );

            CREATE TABLE IF NOT EXISTS group_skill_packs (
                group_id  INTEGER NOT NULL,
                pack_id   INTEGER NOT NULL,
                required  INTEGER NOT NULL DEFAULT 1,
                PRIMARY KEY (group_id, pack_id),
                FOREIGN KEY(group_id) REFERENCES user_groups(id) ON DELETE CASCADE,
                FOREIGN KEY(pack_id)  REFERENCES skill_packs(id) ON DELETE CASCADE
            );

            CREATE INDEX IF NOT EXISTS idx_license_groups_group ON license_groups(group_id);
            CREATE INDEX IF NOT EXISTS idx_group_skill_packs_pack ON group_skill_packs(pack_id);
        ");
    }

    /**
     * Schema do modo "Tokens Stivetec": uma conta por licença, com a chave de
     * API emitida no OmniRoute e o limite INTERNO em custo (nunca em tokens).
     *
     * `llm_usage_cache` guarda tokens (exibição ao usuário) e custo (aplicação
     * do limite). Não reaproveita telemetry_usage_daily: aquela é keyed por
     * device_id, não tem license_id e soma cumulativos duas vezes.
     */
    private function initLlmSchema(): void
    {
        $this->pdo->exec("
            CREATE TABLE IF NOT EXISTS llm_accounts (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                license_id INTEGER NOT NULL UNIQUE,
                plan TEXT NOT NULL DEFAULT 'free',
                status TEXT NOT NULL DEFAULT 'active',
                monthly_cost_limit_micros INTEGER NOT NULL DEFAULT 0,
                omni_key_id TEXT DEFAULT '',
                omni_key_name TEXT DEFAULT '',
                created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
                updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
                FOREIGN KEY(license_id) REFERENCES licenses(id) ON DELETE CASCADE
            );

            CREATE INDEX IF NOT EXISTS idx_llm_accounts_status
                ON llm_accounts(status);

            CREATE TABLE IF NOT EXISTS llm_usage_cache (
                account_id INTEGER NOT NULL,
                day TEXT NOT NULL,
                input_tokens INTEGER NOT NULL DEFAULT 0,
                cache_tokens INTEGER NOT NULL DEFAULT 0,
                output_tokens INTEGER NOT NULL DEFAULT 0,
                cost_micros INTEGER NOT NULL DEFAULT 0,
                requests INTEGER NOT NULL DEFAULT 0,
                PRIMARY KEY (account_id, day),
                FOREIGN KEY(account_id) REFERENCES llm_accounts(id) ON DELETE CASCADE
            );

            CREATE INDEX IF NOT EXISTS idx_llm_usage_day
                ON llm_usage_cache(day);

            CREATE TABLE IF NOT EXISTS llm_plan_settings (
                plan TEXT PRIMARY KEY,
                default_model TEXT NOT NULL
            );
        ");
    }

    /**
     * Schema de telemetria: um registro por dispositivo (heartbeat), eventos de
     * erro agrupados por fingerprint e agregado diário de uso.
     *
     * Privacidade: nenhuma coluna guarda prompt, texto de conversa ou caminho
     * absoluto. Eventos passam por anonimização antes de chegar aqui.
     */
    private function initTelemetrySchema(): void
    {
        $this->pdo->exec("
            CREATE TABLE IF NOT EXISTS telemetry_devices (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                license_id INTEGER,
                device_id TEXT NOT NULL,
                device_name TEXT DEFAULT '',
                email TEXT DEFAULT '',
                platform TEXT DEFAULT '',
                arch TEXT DEFAULT '',
                app_version TEXT DEFAULT '',
                app_channel TEXT DEFAULT '',
                engine TEXT DEFAULT '',
                provider TEXT DEFAULT '',
                os_version TEXT DEFAULT '',
                online INTEGER NOT NULL DEFAULT 1,
                first_seen_at DATETIME DEFAULT CURRENT_TIMESTAMP,
                last_seen_at DATETIME DEFAULT CURRENT_TIMESTAMP,
                last_heartbeat_at DATETIME,
                total_sessions INTEGER NOT NULL DEFAULT 0,
                active_days INTEGER NOT NULL DEFAULT 0,
                last_active_day TEXT DEFAULT '',
                FOREIGN KEY(license_id) REFERENCES licenses(id) ON DELETE SET NULL
            );
            CREATE UNIQUE INDEX IF NOT EXISTS idx_telemetry_devices_unique
                ON telemetry_devices(device_id);
            CREATE INDEX IF NOT EXISTS idx_telemetry_devices_version
                ON telemetry_devices(app_version);
            CREATE INDEX IF NOT EXISTS idx_telemetry_devices_seen
                ON telemetry_devices(last_seen_at DESC);
            CREATE INDEX IF NOT EXISTS idx_telemetry_devices_license
                ON telemetry_devices(license_id);
        ");

        $this->pdo->exec("
            CREATE TABLE IF NOT EXISTS telemetry_events (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                device_id TEXT NOT NULL,
                app_version TEXT DEFAULT '',
                kind TEXT NOT NULL,
                fingerprint TEXT NOT NULL,
                message TEXT DEFAULT '',
                count INTEGER NOT NULL DEFAULT 1,
                first_seen_at DATETIME DEFAULT CURRENT_TIMESTAMP,
                last_seen_at DATETIME DEFAULT CURRENT_TIMESTAMP
            );
            CREATE UNIQUE INDEX IF NOT EXISTS idx_telemetry_events_unique
                ON telemetry_events(device_id, fingerprint);
            CREATE INDEX IF NOT EXISTS idx_telemetry_events_kind
                ON telemetry_events(kind, last_seen_at DESC);
            CREATE INDEX IF NOT EXISTS idx_telemetry_events_fingerprint
                ON telemetry_events(fingerprint);
        ");

        $this->pdo->exec("
            CREATE TABLE IF NOT EXISTS telemetry_usage_daily (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                device_id TEXT NOT NULL,
                day TEXT NOT NULL,
                turns INTEGER NOT NULL DEFAULT 0,
                input_tokens INTEGER NOT NULL DEFAULT 0,
                cache_tokens INTEGER NOT NULL DEFAULT 0,
                output_tokens INTEGER NOT NULL DEFAULT 0,
                cost_micros INTEGER NOT NULL DEFAULT 0,
                tool_calls INTEGER NOT NULL DEFAULT 0,
                conversations INTEGER NOT NULL DEFAULT 0
            );
            CREATE UNIQUE INDEX IF NOT EXISTS idx_telemetry_usage_unique
                ON telemetry_usage_daily(device_id, day);
            CREATE INDEX IF NOT EXISTS idx_telemetry_usage_day
                ON telemetry_usage_daily(day);
        ");
    }

    private function initLicenseSchema(): void
    {
        $this->pdo->exec('
            CREATE TABLE IF NOT EXISTS licenses (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                email TEXT NOT NULL,
                google_sub TEXT,
                activation_code TEXT,
                name TEXT DEFAULT "",
                note TEXT DEFAULT "",
                status TEXT NOT NULL DEFAULT "active",
                plan TEXT DEFAULT "default",
                max_devices INTEGER NOT NULL DEFAULT 3,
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

        // Migração segura para bancos existentes criados sem max_devices / activation_code.
        $cols = $this->pdo->query('PRAGMA table_info(licenses)')->fetchAll();
        $hasMaxDevices = false;
        $hasActivationCode = false;
        foreach ($cols as $col) {
            $colName = (string)($col['name'] ?? '');
            if ($colName === 'max_devices') {
                $hasMaxDevices = true;
            } elseif ($colName === 'activation_code') {
                $hasActivationCode = true;
            }
        }
        if (!$hasMaxDevices) {
            $this->pdo->exec('ALTER TABLE licenses ADD COLUMN max_devices INTEGER NOT NULL DEFAULT 3;');
        }
        if (!$hasActivationCode) {
            $this->pdo->exec('ALTER TABLE licenses ADD COLUMN activation_code TEXT;');
        }
        $missingCodes = $this->pdo->query("SELECT id FROM licenses WHERE activation_code IS NULL OR TRIM(activation_code) = ''")->fetchAll();
        foreach ($missingCodes as $row) {
            $upd = $this->pdo->prepare('UPDATE licenses SET activation_code = :code WHERE id = :id');
            $upd->execute([':code' => self::generateActivationCode(), ':id' => (int)$row['id']]);
        }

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

        $this->pdo->exec('
            CREATE TABLE IF NOT EXISTS license_devices (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                license_id INTEGER NOT NULL,
                device_id TEXT NOT NULL,
                device_name TEXT DEFAULT "",
                os TEXT DEFAULT "",
                app_version TEXT DEFAULT "",
                first_seen_at DATETIME DEFAULT CURRENT_TIMESTAMP,
                last_seen_at DATETIME DEFAULT CURRENT_TIMESTAMP,
                FOREIGN KEY(license_id) REFERENCES licenses(id) ON DELETE CASCADE
            );
            CREATE UNIQUE INDEX IF NOT EXISTS idx_license_devices_unique
                ON license_devices(license_id, device_id);
            CREATE INDEX IF NOT EXISTS idx_license_devices_license
                ON license_devices(license_id);
        ');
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

    private const LICENSE_COLUMNS = 'id, email, google_sub, activation_code, name, note, status, plan, max_devices, expires_at, created_at, updated_at, last_seen_at, last_seen_version, last_seen_os, (SELECT COUNT(*) FROM license_devices d WHERE d.license_id = licenses.id) AS devices_used';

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

    public static function generateActivationCode(): string
    {
        $alphabet = 'ABCDEFGHJKLMNPQRSTUVWXYZ23456789';
        $max = strlen($alphabet) - 1;
        $groups = [];
        for ($g = 0; $g < 3; $g++) {
            $part = '';
            for ($i = 0; $i < 4; $i++) {
                $part .= $alphabet[random_int(0, $max)];
            }
            $groups[] = $part;
        }
        return 'GMD-' . implode('-', $groups);
    }

    public function createLicense(
        string $email,
        string $name = '',
        string $note = '',
        string $status = 'active',
        string $plan = 'default',
        ?string $expiresAt = null,
        int $maxDevices = 3,
        ?string $activationCode = null
    ): int {
        $code = strtoupper(trim((string)($activationCode ?? '')));
        if ($code === '') {
            $code = self::generateActivationCode();
        }
        $stmt = $this->pdo->prepare('
            INSERT INTO licenses (email, activation_code, name, note, status, plan, max_devices, expires_at)
            VALUES (:email, :activation_code, :name, :note, :status, :plan, :max_devices, :expires_at)
        ');
        $stmt->execute([
            ':email' => self::normalizeEmail($email),
            ':activation_code' => $code,
            ':name' => $name,
            ':note' => $note,
            ':status' => self::normalizeStatus($status),
            ':plan' => $plan,
            ':max_devices' => max(0, $maxDevices),
            ':expires_at' => $expiresAt,
        ]);
        return (int)$this->pdo->lastInsertId();
    }

    public function regenerateActivationCode(int $id): string
    {
        $code = self::generateActivationCode();
        $stmt = $this->pdo->prepare('UPDATE licenses SET activation_code = :code, updated_at = CURRENT_TIMESTAMP WHERE id = :id');
        $stmt->execute([':code' => $code, ':id' => $id]);
        return $code;
    }

    public function updateLicense(
        int $id,
        string $email,
        string $name,
        string $note,
        string $status,
        string $plan,
        ?string $expiresAt,
        int $maxDevices = 3
    ): bool {
        $stmt = $this->pdo->prepare('
            UPDATE licenses
            SET email = :email,
                name = :name,
                note = :note,
                status = :status,
                plan = :plan,
                max_devices = :max_devices,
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
            ':max_devices' => max(0, $maxDevices),
            ':expires_at' => $expiresAt,
            ':id' => $id,
        ]);
        return $stmt->rowCount() > 0;
    }

    public function deleteLicense(int $id): bool
    {
        $delDevices = $this->pdo->prepare('DELETE FROM license_devices WHERE license_id = :id');
        $delDevices->execute([':id' => $id]);

        $stmt = $this->pdo->prepare('DELETE FROM licenses WHERE id = :id');
        $stmt->execute([':id' => $id]);
        return $stmt->rowCount() > 0;
    }

    /**
     * Verifica se o dispositivo já está vinculado à licença ou se ainda há vaga
     * disponível; registra atomicamente sob BEGIN IMMEDIATE para evitar corrida.
     */
    public function registerOrCheckDevice(
        int $licenseId,
        int $maxDevices,
        string $deviceId,
        string $deviceName = '',
        string $os = '',
        string $version = ''
    ): array {
        $maxDevices = max(0, $maxDevices);
        $this->pdo->exec('BEGIN IMMEDIATE');
        try {
            $find = $this->pdo->prepare('
                SELECT id FROM license_devices
                WHERE license_id = :license_id AND device_id = :device_id
                LIMIT 1
            ');
            $find->execute([':license_id' => $licenseId, ':device_id' => $deviceId]);
            $existingId = $find->fetchColumn();

            if ($existingId !== false) {
                $upd = $this->pdo->prepare('
                    UPDATE license_devices
                    SET device_name = COALESCE(NULLIF(:name, \'\'), device_name),
                        os = COALESCE(NULLIF(:os, \'\'), os),
                        app_version = COALESCE(NULLIF(:version, \'\'), app_version),
                        last_seen_at = CURRENT_TIMESTAMP
                    WHERE id = :id
                ');
                $upd->execute([
                    ':name' => $deviceName,
                    ':os' => $os,
                    ':version' => $version,
                    ':id' => (int)$existingId,
                ]);
                $used = $this->countLicenseDevices($licenseId);
                $this->pdo->exec('COMMIT');
                return ['allowed' => true, 'devices_used' => $used, 'max_devices' => $maxDevices];
            }

            $used = $this->countLicenseDevices($licenseId);
            if ($maxDevices > 0 && $used >= $maxDevices) {
                $this->pdo->exec('ROLLBACK');
                return ['allowed' => false, 'devices_used' => $used, 'max_devices' => $maxDevices];
            }

            $ins = $this->pdo->prepare('
                INSERT INTO license_devices (license_id, device_id, device_name, os, app_version)
                VALUES (:license_id, :device_id, :name, :os, :version)
            ');
            $ins->execute([
                ':license_id' => $licenseId,
                ':device_id' => $deviceId,
                ':name' => $deviceName,
                ':os' => $os,
                ':version' => $version,
            ]);
            $this->pdo->exec('COMMIT');
            return ['allowed' => true, 'devices_used' => $used + 1, 'max_devices' => $maxDevices];
        } catch (\Throwable $e) {
            if ($this->pdo->inTransaction()) {
                $this->pdo->exec('ROLLBACK');
            }
            throw $e;
        }
    }

    public function countLicenseDevices(int $licenseId): int
    {
        $stmt = $this->pdo->prepare('SELECT COUNT(*) FROM license_devices WHERE license_id = :id');
        $stmt->execute([':id' => $licenseId]);
        return (int)$stmt->fetchColumn();
    }

    public function listLicenseDevices(int $licenseId): array
    {
        $stmt = $this->pdo->prepare('
            SELECT id, license_id, device_id, device_name, os, app_version, first_seen_at, last_seen_at
            FROM license_devices
            WHERE license_id = :id
            ORDER BY last_seen_at DESC, id DESC
        ');
        $stmt->execute([':id' => $licenseId]);
        return $stmt->fetchAll();
    }

    public function removeLicenseDevice(int $licenseId, int $deviceRowId): bool
    {
        $stmt = $this->pdo->prepare('
            DELETE FROM license_devices WHERE id = :row_id AND license_id = :license_id
        ');
        $stmt->execute([':row_id' => $deviceRowId, ':license_id' => $licenseId]);
        return $stmt->rowCount() > 0;
    }

    public function clearLicenseDevices(int $licenseId): int
    {
        $stmt = $this->pdo->prepare('DELETE FROM license_devices WHERE license_id = :license_id');
        $stmt->execute([':license_id' => $licenseId]);
        return $stmt->rowCount();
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

    // ---------------------------------------------------------------- telemetria

    /**
     * Registra/atualiza o heartbeat de um dispositivo.
     * Cria a linha na primeira vez; depois atualiza versão, último contato e
     * contadores de sessão/dia ativo (uma sessão por heartbeat recebido).
     */
    public function upsertTelemetryDevice(array $d): array
    {
        $deviceId = trim((string)($d['device_id'] ?? ''));
        if ($deviceId === '') {
            throw new \InvalidArgumentException('device_id obrigatório');
        }
        $day = gmdate('Y-m-d');

        $this->pdo->exec('BEGIN IMMEDIATE');
        try {
            $find = $this->pdo->prepare('SELECT id, total_sessions, active_days, last_active_day FROM telemetry_devices WHERE device_id = :d LIMIT 1');
            $find->execute([':d' => $deviceId]);
            $row = $find->fetch();

            if ($row) {
                $sameDay = ((string)($row['last_active_day'] ?? '') === $day);
                $upd = $this->pdo->prepare('
                    UPDATE telemetry_devices
                    SET license_id = :license_id,
                        device_name = COALESCE(NULLIF(:device_name, ""), device_name),
                        email = COALESCE(NULLIF(:email, ""), email),
                        platform = COALESCE(NULLIF(:platform, ""), platform),
                        arch = COALESCE(NULLIF(:arch, ""), arch),
                        app_version = COALESCE(NULLIF(:app_version, ""), app_version),
                        app_channel = COALESCE(NULLIF(:channel, ""), app_channel),
                        engine = COALESCE(NULLIF(:engine, ""), engine),
                        provider = COALESCE(NULLIF(:provider, ""), provider),
                        os_version = COALESCE(NULLIF(:os_version, ""), os_version),
                        online = 1,
                        last_seen_at = CURRENT_TIMESTAMP,
                        last_heartbeat_at = CURRENT_TIMESTAMP,
                        total_sessions = total_sessions + 1,
                        active_days = active_days + :day_inc,
                        last_active_day = :day
                    WHERE id = :id
                ');
                $upd->execute([
                    ':license_id' => $d['license_id'] ?? null,
                    ':device_name' => (string)($d['device_name'] ?? ''),
                    ':email' => (string)($d['email'] ?? ''),
                    ':platform' => (string)($d['platform'] ?? ''),
                    ':arch' => (string)($d['arch'] ?? ''),
                    ':app_version' => (string)($d['app_version'] ?? ''),
                    ':channel' => (string)($d['app_channel'] ?? ''),
                    ':engine' => (string)($d['engine'] ?? ''),
                    ':provider' => (string)($d['provider'] ?? ''),
                    ':os_version' => (string)($d['os_version'] ?? ''),
                    ':day_inc' => $sameDay ? 0 : 1,
                    ':day' => $day,
                    ':id' => (int)$row['id'],
                ]);
                $this->pdo->exec('COMMIT');
                return ['created' => false, 'id' => (int)$row['id']];
            }

            $ins = $this->pdo->prepare('
                INSERT INTO telemetry_devices
                    (license_id, device_id, device_name, email, platform, arch, app_version,
                     app_channel, engine, provider, os_version, online, last_heartbeat_at,
                     total_sessions, active_days, last_active_day)
                VALUES
                    (:license_id, :device_id, :device_name, :email, :platform, :arch, :app_version,
                     :channel, :engine, :provider, :os_version, 1, CURRENT_TIMESTAMP, 1, 1, :day)
            ');
            $ins->execute([
                ':license_id' => $d['license_id'] ?? null,
                ':device_id' => $deviceId,
                ':device_name' => (string)($d['device_name'] ?? ''),
                ':email' => (string)($d['email'] ?? ''),
                ':platform' => (string)($d['platform'] ?? ''),
                ':arch' => (string)($d['arch'] ?? ''),
                ':app_version' => (string)($d['app_version'] ?? ''),
                ':channel' => (string)($d['app_channel'] ?? ''),
                ':engine' => (string)($d['engine'] ?? ''),
                ':provider' => (string)($d['provider'] ?? ''),
                ':os_version' => (string)($d['os_version'] ?? ''),
                ':day' => $day,
            ]);
            $id = (int)$this->pdo->lastInsertId();
            $this->pdo->exec('COMMIT');
            return ['created' => true, 'id' => $id];
        } catch (\Throwable $e) {
            $this->pdo->exec('ROLLBACK');
            throw $e;
        }
    }

    /** Agrega um evento anonimizado por (device, fingerprint). */
    public function recordTelemetryEvent(string $deviceId, string $appVersion, string $kind, string $fingerprint, string $message): void
    {
        $stmt = $this->pdo->prepare('
            INSERT INTO telemetry_events (device_id, app_version, kind, fingerprint, message, count)
            VALUES (:device, :version, :kind, :fp, :message, 1)
            ON CONFLICT(device_id, fingerprint) DO UPDATE SET
                count = count + 1,
                last_seen_at = CURRENT_TIMESTAMP,
                app_version = :version,
                message = :message
        ');
        $stmt->execute([
            ':device' => $deviceId,
            ':version' => $appVersion,
            ':kind' => $kind,
            ':fp' => $fingerprint,
            ':message' => $message,
        ]);
    }

    /** Soma métricas de uso de um dispositivo num dia (upsert aditivo). */
    public function addTelemetryUsage(string $deviceId, string $day, array $m): void
    {
        $stmt = $this->pdo->prepare('
            INSERT INTO telemetry_usage_daily
                (device_id, day, turns, input_tokens, cache_tokens, output_tokens, cost_micros, tool_calls, conversations)
            VALUES (:device, :day, :turns, :in, :cache, :out, :cost, :tools, :convs)
            ON CONFLICT(device_id, day) DO UPDATE SET
                turns = turns + :turns,
                input_tokens = input_tokens + :in,
                cache_tokens = cache_tokens + :cache,
                output_tokens = output_tokens + :out,
                cost_micros = cost_micros + :cost,
                tool_calls = tool_calls + :tools,
                conversations = conversations + :convs
        ');
        $stmt->execute([
            ':device' => $deviceId,
            ':day' => $day,
            ':turns' => (int)($m['turns'] ?? 0),
            ':in' => (int)($m['input_tokens'] ?? 0),
            ':cache' => (int)($m['cache_tokens'] ?? 0),
            ':out' => (int)($m['output_tokens'] ?? 0),
            ':cost' => (int)($m['cost_micros'] ?? 0),
            ':tools' => (int)($m['tool_calls'] ?? 0),
            ':convs' => (int)($m['conversations'] ?? 0),
        ]);
    }

    /** Lista dispositivos vistos nos últimos N dias (para o painel). */
    public function listTelemetryDevices(int $days = 60): array
    {
        $stmt = $this->pdo->prepare('
            SELECT d.*,
                   (SELECT COUNT(*) FROM telemetry_events e WHERE e.device_id = d.device_id) AS events_count
            FROM telemetry_devices d
            WHERE d.last_seen_at >= datetime("now", :window)
            ORDER BY d.last_seen_at DESC
        ');
        $stmt->execute([':window' => '-' . max(1, $days) . ' days']);
        return $stmt->fetchAll();
    }

    /** Contagem de dispositivos por versão (adoção de rollout). */
    public function telemetryVersionAdoption(int $days = 30): array
    {
        $stmt = $this->pdo->prepare('
            SELECT COALESCE(NULLIF(app_version, ""), "desconhecida") AS version,
                   COUNT(*) AS devices
            FROM telemetry_devices
            WHERE last_seen_at >= datetime("now", :window)
            GROUP BY version
            ORDER BY devices DESC
        ');
        $stmt->execute([':window' => '-' . max(1, $days) . ' days']);
        return $stmt->fetchAll();
    }

    /** Eventos mais frequentes, agrupados por fingerprint entre dispositivos. */
    public function telemetryTopEvents(int $days = 30, int $limit = 50): array
    {
        $stmt = $this->pdo->prepare('
            SELECT fingerprint,
                   MIN(kind) AS kind,
                   MIN(message) AS message,
                   SUM(count) AS total,
                   COUNT(DISTINCT device_id) AS devices,
                   MAX(last_seen_at) AS last_seen_at
            FROM telemetry_events
            WHERE last_seen_at >= datetime("now", :window)
            GROUP BY fingerprint
            ORDER BY total DESC
            LIMIT :limit
        ');
        $stmt->bindValue(':window', '-' . max(1, $days) . ' days');
        $stmt->bindValue(':limit', max(1, $limit), PDO::PARAM_INT);
        $stmt->execute();
        return $stmt->fetchAll();
    }

    /** Eventos de um dispositivo específico. */
    public function telemetryDeviceEvents(string $deviceId, int $limit = 20): array
    {
        $stmt = $this->pdo->prepare('
            SELECT kind, fingerprint, message, count, first_seen_at, last_seen_at
            FROM telemetry_events
            WHERE device_id = :d
            ORDER BY last_seen_at DESC
            LIMIT :limit
        ');
        $stmt->bindValue(':d', $deviceId);
        $stmt->bindValue(':limit', max(1, $limit), PDO::PARAM_INT);
        $stmt->execute();
        return $stmt->fetchAll();
    }

    /** Totais agregados dos últimos N dias (uso do produto). */
    public function telemetryUsageTotals(int $days = 30): array
    {
        $stmt = $this->pdo->prepare('
            SELECT COALESCE(SUM(turns), 0) AS turns,
                   COALESCE(SUM(input_tokens), 0) AS input_tokens,
                   COALESCE(SUM(cache_tokens), 0) AS cache_tokens,
                   COALESCE(SUM(output_tokens), 0) AS output_tokens,
                   COALESCE(SUM(cost_micros), 0) AS cost_micros,
                   COALESCE(SUM(tool_calls), 0) AS tool_calls,
                   COALESCE(SUM(conversations), 0) AS conversations,
                   COUNT(DISTINCT device_id) AS devices
            FROM telemetry_usage_daily
            WHERE day >= date("now", :window)
        ');
        $stmt->execute([':window' => '-' . max(1, $days) . ' days']);
        $row = $stmt->fetch();
        return $row ?: [];
    }

    // ---------------------------------------------------------------- Contas LLM

    /** Conta vinculada à licença, ou null. */
    public function getLlmAccountByLicense(int $licenseId): ?array
    {
        $stmt = $this->pdo->prepare('SELECT * FROM llm_accounts WHERE license_id = :lid');
        $stmt->execute([':lid' => $licenseId]);
        $row = $stmt->fetch();
        return $row ?: null;
    }

    /** Conta pelo id, ou null. */
    public function getLlmAccount(int $accountId): ?array
    {
        $stmt = $this->pdo->prepare('SELECT * FROM llm_accounts WHERE id = :id');
        $stmt->execute([':id' => $accountId]);
        $row = $stmt->fetch();
        return $row ?: null;
    }

    /** Cria a conta para a licença. Idempotente (license_id é UNIQUE). */
    public function createLlmAccount(int $licenseId, string $plan, int $costLimitMicros): int
    {
        $stmt = $this->pdo->prepare("
            INSERT INTO llm_accounts (license_id, plan, monthly_cost_limit_micros)
            VALUES (:lid, :plan, :limit)
            ON CONFLICT(license_id) DO NOTHING
        ");
        $stmt->execute([':lid' => $licenseId, ':plan' => $plan, ':limit' => $costLimitMicros]);

        $existing = $this->getLlmAccountByLicense($licenseId);
        return $existing !== null ? (int)$existing['id'] : 0;
    }

    /** Atualiza a chave do OmniRoute vinculada à conta. */
    public function setLlmAccountKey(int $accountId, string $keyId, string $keyName): void
    {
        $stmt = $this->pdo->prepare("
            UPDATE llm_accounts
               SET omni_key_id = :kid, omni_key_name = :kname, updated_at = CURRENT_TIMESTAMP
             WHERE id = :id
        ");
        $stmt->execute([':kid' => $keyId, ':kname' => $keyName, ':id' => $accountId]);
    }

    /** Aplica plano, status e limite de custo. */
    public function updateLlmAccount(int $accountId, string $plan, string $status, int $costLimitMicros): void
    {
        $stmt = $this->pdo->prepare("
            UPDATE llm_accounts
               SET plan = :plan, status = :status,
                   monthly_cost_limit_micros = :limit, updated_at = CURRENT_TIMESTAMP
             WHERE id = :id
        ");
        $stmt->execute([
            ':plan' => $plan,
            ':status' => $status,
            ':limit' => $costLimitMicros,
            ':id' => $accountId,
        ]);
    }

    /** Contas ativas (para sincronização em lote). */
    public function listActiveLlmAccounts(): array
    {
        $stmt = $this->pdo->query("
            SELECT a.*, l.email, l.plan AS license_plan, l.status AS license_status
              FROM llm_accounts a
              JOIN licenses l ON l.id = a.license_id
             WHERE a.status = 'active'
             ORDER BY a.id
        ");
        return $stmt->fetchAll() ?: [];
    }

    /** Todas as contas, para o painel administrativo. */
    public function listLlmAccounts(int $limit = 200): array
    {
        $stmt = $this->pdo->prepare("
            SELECT a.*, l.email, l.status AS license_status
              FROM llm_accounts a
              JOIN licenses l ON l.id = a.license_id
             ORDER BY a.id DESC
             LIMIT :lim
        ");
        $stmt->bindValue(':lim', max(1, $limit), PDO::PARAM_INT);
        $stmt->execute();
        return $stmt->fetchAll() ?: [];
    }

    /** Substitui o agregado diário de uma conta (valores absolutos do gateway). */
    public function replaceLlmUsageDay(
        int $accountId,
        string $day,
        int $inputTokens,
        int $cacheTokens,
        int $outputTokens,
        int $costMicros,
        int $requests
    ): void {
        $stmt = $this->pdo->prepare("
            INSERT INTO llm_usage_cache
                (account_id, day, input_tokens, cache_tokens, output_tokens, cost_micros, requests)
            VALUES (:aid, :day, :in, :cache, :out, :cost, :req)
            ON CONFLICT(account_id, day) DO UPDATE SET
                input_tokens = excluded.input_tokens,
                cache_tokens = excluded.cache_tokens,
                output_tokens = excluded.output_tokens,
                cost_micros  = excluded.cost_micros,
                requests     = excluded.requests
        ");
        $stmt->execute([
            ':aid' => $accountId,
            ':day' => $day,
            ':in' => $inputTokens,
            ':cache' => $cacheTokens,
            ':out' => $outputTokens,
            ':cost' => $costMicros,
            ':req' => $requests,
        ]);
    }

    /**
     * Atualiza SOMENTE o custo e as requisições do dia, preservando os tokens.
     *
     * O custo vem do gateway; os tokens vêm do cliente (recordClientUsage).
     * Usar replaceLlmUsageDay aqui zeraria os tokens já contabilizados.
     */
    public function setLlmUsageCost(int $accountId, string $day, int $costMicros, int $requests): void
    {
        $stmt = $this->pdo->prepare("
            INSERT INTO llm_usage_cache
                (account_id, day, input_tokens, cache_tokens, output_tokens, cost_micros, requests)
            VALUES (:aid, :day, 0, 0, 0, :cost, :req)
            ON CONFLICT(account_id, day) DO UPDATE SET
                cost_micros = excluded.cost_micros,
                requests    = CASE WHEN excluded.requests > 0
                                   THEN excluded.requests ELSE requests END
        ");
        $stmt->execute([
            ':aid' => $accountId,
            ':day' => $day,
            ':cost' => $costMicros,
            ':req' => $requests,
        ]);
    }

    /** Soma tokens reportados pelo cliente ao dia (não sobrescreve o custo). */
    public function addLlmUsageTokens(
        int $accountId,
        string $day,
        int $inputTokens,
        int $cacheTokens,
        int $outputTokens,
        int $requests
    ): void {
        $stmt = $this->pdo->prepare("
            INSERT INTO llm_usage_cache
                (account_id, day, input_tokens, cache_tokens, output_tokens, cost_micros, requests)
            VALUES (:aid, :day, :in, :cache, :out, 0, :req)
            ON CONFLICT(account_id, day) DO UPDATE SET
                input_tokens  = input_tokens  + excluded.input_tokens,
                cache_tokens  = cache_tokens  + excluded.cache_tokens,
                output_tokens = output_tokens + excluded.output_tokens,
                requests      = requests      + excluded.requests
        ");
        $stmt->execute([
            ':aid' => $accountId,
            ':day' => $day,
            ':in' => $inputTokens,
            ':cache' => $cacheTokens,
            ':out' => $outputTokens,
            ':req' => $requests,
        ]);
    }

    /** Soma do mês corrente (UTC) para uma conta. */
    public function llmUsageMonth(int $accountId): array
    {
        $stmt = $this->pdo->prepare("
            SELECT COALESCE(SUM(input_tokens), 0) AS input_tokens,
                   COALESCE(SUM(cache_tokens), 0) AS cache_tokens,
                   COALESCE(SUM(output_tokens), 0) AS output_tokens,
                   COALESCE(SUM(cost_micros), 0)  AS cost_micros,
                   COALESCE(SUM(requests), 0)     AS requests
              FROM llm_usage_cache
             WHERE account_id = :aid
               AND day >= :start
        ");
        $stmt->execute([
            ':aid' => $accountId,
            ':start' => gmdate('Y-m-01'),
        ]);
        $row = $stmt->fetch();
        return $row ?: [
            'input_tokens' => 0, 'cache_tokens' => 0, 'output_tokens' => 0,
            'cost_micros' => 0, 'requests' => 0,
        ];
    }

    /** Agregado de todas as contas num período (painel admin). */
    public function llmUsageTotals(int $days = 30): array
    {
        $stmt = $this->pdo->prepare("
            SELECT COALESCE(SUM(input_tokens), 0)  AS input_tokens,
                   COALESCE(SUM(cache_tokens), 0)  AS cache_tokens,
                   COALESCE(SUM(output_tokens), 0) AS output_tokens,
                   COALESCE(SUM(cost_micros), 0)   AS cost_micros,
                   COALESCE(SUM(requests), 0)      AS requests
              FROM llm_usage_cache
             WHERE day >= :window
        ");
        $stmt->bindValue(':window', gmdate('Y-m-d', time() - max(1, $days) * 86400));
        $stmt->execute();
        $row = $stmt->fetch();
        return $row ?: [];
    }

    /**
     * Modelo padrão por plano definido no painel.
     *
     * @return array<string,string> [plano => modelo]
     */
    public function llmPlanSettings(): array
    {
        $rows = $this->pdo->query('SELECT plan, default_model FROM llm_plan_settings')->fetchAll() ?: [];
        $out = [];
        foreach ($rows as $row) {
            $plan = strtolower(trim((string)($row['plan'] ?? '')));
            if ($plan === '') {
                continue;
            }
            $out[$plan] = (string)($row['default_model'] ?? '');
        }
        return $out;
    }

    /** Grava (upsert) o modelo padrão de um plano. */
    public function setLlmPlanDefaultModel(string $plan, string $model): void
    {
        $stmt = $this->pdo->prepare("
            INSERT INTO llm_plan_settings (plan, default_model)
            VALUES (:plan, :model)
            ON CONFLICT(plan) DO UPDATE SET
                default_model = excluded.default_model
        ");
        $stmt->execute([
            ':plan' => strtolower(trim($plan)),
            ':model' => trim($model),
        ]);
    }

    // --------------------------------------------------------- Grupos & Skill Packs

    public function listUserGroups(bool $onlyActive = false): array
    {
        $where = $onlyActive ? 'WHERE g.active = 1' : '';
        $sql = "
            SELECT g.*,
                   (SELECT COUNT(*) FROM license_groups lg WHERE lg.group_id = g.id) AS licenses_count,
                   (SELECT COUNT(*) FROM group_skill_packs gp WHERE gp.group_id = g.id) AS packs_count
              FROM user_groups g
              $where
             ORDER BY LOWER(g.name) ASC, g.id ASC
        ";
        return $this->pdo->query($sql)->fetchAll() ?: [];
    }

    public function getUserGroup(int $id): ?array
    {
        $stmt = $this->pdo->prepare('SELECT * FROM user_groups WHERE id = :id LIMIT 1');
        $stmt->execute([':id' => $id]);
        $row = $stmt->fetch();
        return $row ?: null;
    }

    public function findUserGroupBySlug(string $slug): ?array
    {
        $stmt = $this->pdo->prepare('SELECT * FROM user_groups WHERE slug = :slug LIMIT 1');
        $stmt->execute([':slug' => strtolower(trim($slug))]);
        $row = $stmt->fetch();
        return $row ?: null;
    }

    public function createUserGroup(string $slug, string $name, string $description = '', int $active = 1): int
    {
        $stmt = $this->pdo->prepare('
            INSERT INTO user_groups (slug, name, description, active)
            VALUES (:slug, :name, :description, :active)
        ');
        $stmt->execute([
            ':slug' => strtolower(trim($slug)),
            ':name' => trim($name),
            ':description' => trim($description),
            ':active' => $active ? 1 : 0,
        ]);
        return (int)$this->pdo->lastInsertId();
    }

    public function updateUserGroup(int $id, string $slug, string $name, string $description, int $active): bool
    {
        $stmt = $this->pdo->prepare('
            UPDATE user_groups
               SET slug = :slug,
                   name = :name,
                   description = :description,
                   active = :active,
                   updated_at = CURRENT_TIMESTAMP
             WHERE id = :id
        ');
        $stmt->execute([
            ':slug' => strtolower(trim($slug)),
            ':name' => trim($name),
            ':description' => trim($description),
            ':active' => $active ? 1 : 0,
            ':id' => $id,
        ]);
        return $stmt->rowCount() > 0;
    }

    public function deleteUserGroup(int $id): bool
    {
        $stmt = $this->pdo->prepare('DELETE FROM user_groups WHERE id = :id');
        $stmt->execute([':id' => $id]);
        return $stmt->rowCount() > 0;
    }

    /** @return int[] */
    public function getLicenseGroupIds(int $licenseId): array
    {
        $stmt = $this->pdo->prepare('SELECT group_id FROM license_groups WHERE license_id = :lid');
        $stmt->execute([':lid' => $licenseId]);
        return array_map('intval', $stmt->fetchAll(PDO::FETCH_COLUMN) ?: []);
    }

    /** @param int[] $groupIds */
    public function setLicenseGroups(int $licenseId, array $groupIds): void
    {
        $cleanIds = array_values(array_unique(array_filter(array_map('intval', $groupIds), static fn ($id) => $id > 0)));
        $this->pdo->exec('BEGIN IMMEDIATE');
        try {
            $del = $this->pdo->prepare('DELETE FROM license_groups WHERE license_id = :lid');
            $del->execute([':lid' => $licenseId]);

            if ($cleanIds !== []) {
                $ins = $this->pdo->prepare('INSERT OR IGNORE INTO license_groups (license_id, group_id) VALUES (:lid, :gid)');
                foreach ($cleanIds as $gid) {
                    $ins->execute([':lid' => $licenseId, ':gid' => $gid]);
                }
            }
            $this->pdo->exec('COMMIT');
        } catch (\Throwable $e) {
            $this->pdo->exec('ROLLBACK');
            throw $e;
        }
    }

    public function listLicenseGroups(int $licenseId, bool $onlyActive = true): array
    {
        $activeFilter = $onlyActive ? 'AND g.active = 1' : '';
        $stmt = $this->pdo->prepare("
            SELECT g.*
              FROM user_groups g
              JOIN license_groups lg ON lg.group_id = g.id
             WHERE lg.license_id = :lid
               $activeFilter
             ORDER BY LOWER(g.name) ASC, g.id ASC
        ");
        $stmt->execute([':lid' => $licenseId]);
        return $stmt->fetchAll() ?: [];
    }

    /** @return array<int, array<int, array<string,mixed>>> */
    public function listLicenseGroupMap(): array
    {
        $rows = $this->pdo->query("
            SELECT lg.license_id, g.id, g.slug, g.name, g.active
              FROM license_groups lg
              JOIN user_groups g ON g.id = lg.group_id
             ORDER BY LOWER(g.name) ASC
        ")->fetchAll() ?: [];
        $map = [];
        foreach ($rows as $row) {
            $lid = (int)$row['license_id'];
            $map[$lid][] = $row;
        }
        return $map;
    }

    public function listSkillPacks(bool $onlyActive = false): array
    {
        $where = $onlyActive ? 'WHERE active = 1' : '';
        return $this->pdo->query("SELECT * FROM skill_packs $where ORDER BY LOWER(name) ASC, id ASC")->fetchAll() ?: [];
    }

    public function getSkillPack(int $id): ?array
    {
        $stmt = $this->pdo->prepare('SELECT * FROM skill_packs WHERE id = :id LIMIT 1');
        $stmt->execute([':id' => $id]);
        $row = $stmt->fetch();
        return $row ?: null;
    }

    public function findSkillPackBySlug(string $slug): ?array
    {
        $stmt = $this->pdo->prepare('SELECT * FROM skill_packs WHERE slug = :slug LIMIT 1');
        $stmt->execute([':slug' => strtolower(trim($slug))]);
        $row = $stmt->fetch();
        return $row ?: null;
    }

    public function createSkillPack(
        string $slug,
        string $name,
        string $description,
        string $version,
        string $filename,
        string $sha256,
        int $size,
        string $minPlan = 'free',
        string $skillsManifestJson = '[]',
        int $active = 1
    ): int {
        $stmt = $this->pdo->prepare('
            INSERT INTO skill_packs (slug, name, description, version, filename, sha256, size, min_plan, skills_manifest_json, active)
            VALUES (:slug, :name, :description, :version, :filename, :sha256, :size, :min_plan, :manifest, :active)
        ');
        $stmt->execute([
            ':slug' => strtolower(trim($slug)),
            ':name' => trim($name),
            ':description' => trim($description),
            ':version' => trim($version),
            ':filename' => $filename,
            ':sha256' => $sha256,
            ':size' => max(0, $size),
            ':min_plan' => strtolower(trim($minPlan)) ?: 'free',
            ':manifest' => $skillsManifestJson,
            ':active' => $active ? 1 : 0,
        ]);
        return (int)$this->pdo->lastInsertId();
    }

    public function updateSkillPack(
        int $id,
        string $name,
        string $description,
        string $version,
        string $filename,
        string $sha256,
        int $size,
        string $minPlan,
        string $skillsManifestJson,
        int $active
    ): bool {
        $stmt = $this->pdo->prepare('
            UPDATE skill_packs
               SET name = :name,
                   description = :description,
                   version = :version,
                   filename = :filename,
                   sha256 = :sha256,
                   size = :size,
                   min_plan = :min_plan,
                   skills_manifest_json = :manifest,
                   active = :active,
                   updated_at = CURRENT_TIMESTAMP
             WHERE id = :id
        ');
        $stmt->execute([
            ':name' => trim($name),
            ':description' => trim($description),
            ':version' => trim($version),
            ':filename' => $filename,
            ':sha256' => $sha256,
            ':size' => max(0, $size),
            ':min_plan' => strtolower(trim($minPlan)) ?: 'free',
            ':manifest' => $skillsManifestJson,
            ':active' => $active ? 1 : 0,
            ':id' => $id,
        ]);
        return $stmt->rowCount() > 0;
    }

    public function deleteSkillPack(int $id): bool
    {
        $stmt = $this->pdo->prepare('DELETE FROM skill_packs WHERE id = :id');
        $stmt->execute([':id' => $id]);
        return $stmt->rowCount() > 0;
    }

    /** @param array<int,int> $groupRequiredMap [groupId => 0|1] */
    public function setPackGroups(int $packId, array $groupRequiredMap): void
    {
        $this->pdo->exec('BEGIN IMMEDIATE');
        try {
            $del = $this->pdo->prepare('DELETE FROM group_skill_packs WHERE pack_id = :pid');
            $del->execute([':pid' => $packId]);

            if ($groupRequiredMap !== []) {
                $ins = $this->pdo->prepare('
                    INSERT INTO group_skill_packs (group_id, pack_id, required)
                    VALUES (:gid, :pid, :req)
                ');
                foreach ($groupRequiredMap as $gid => $req) {
                    $gid = (int)$gid;
                    if ($gid <= 0) {
                        continue;
                    }
                    $ins->execute([
                        ':gid' => $gid,
                        ':pid' => $packId,
                        ':req' => $req ? 1 : 0,
                    ]);
                }
            }
            $this->pdo->exec('COMMIT');
        } catch (\Throwable $e) {
            $this->pdo->exec('ROLLBACK');
            throw $e;
        }
    }

    /** @return array<int, array<int, array{group_id:int,slug:string,name:string,required:int}>> */
    public function getPackGroupMap(): array
    {
        $rows = $this->pdo->query("
            SELECT gp.pack_id, gp.group_id, gp.required, g.slug, g.name
              FROM group_skill_packs gp
              JOIN user_groups g ON g.id = gp.group_id
             ORDER BY LOWER(g.name) ASC
        ")->fetchAll() ?: [];
        $map = [];
        foreach ($rows as $row) {
            $pid = (int)$row['pack_id'];
            $map[$pid][] = [
                'group_id' => (int)$row['group_id'],
                'slug' => (string)$row['slug'],
                'name' => (string)$row['name'],
                'required' => (int)$row['required'],
            ];
        }
        return $map;
    }

    /**
     * Pacotes ativos disponíveis para uma licença via seus grupos ativos.
     */
    public function listSkillPacksForLicense(int $licenseId): array
    {
        $stmt = $this->pdo->prepare("
            SELECT p.*,
                   MAX(gp.required) AS required,
                   GROUP_CONCAT(DISTINCT g.slug) AS group_slugs
              FROM skill_packs p
              JOIN group_skill_packs gp ON gp.pack_id = p.id
              JOIN user_groups g ON g.id = gp.group_id AND g.active = 1
              JOIN license_groups lg ON lg.group_id = g.id
             WHERE lg.license_id = :lid
               AND p.active = 1
             GROUP BY p.id
             ORDER BY LOWER(p.name) ASC, p.id ASC
        ");
        $stmt->execute([':lid' => $licenseId]);
        return $stmt->fetchAll() ?: [];
    }
}

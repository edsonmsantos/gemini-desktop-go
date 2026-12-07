<?php

declare(strict_types=1);

namespace GeminiUpdates;

use ZipArchive;

/**
 * Gestão de pacotes de skills por grupo de usuário.
 *
 * Responsabilidades:
 * - validar e armazenar arquivos .zip de skills em data/skill-packs/ (fora de public/);
 * - extrair o manifesto de skills (<skill-slug>/SKILL.md + frontmatter) no upload;
 * - montar o manifesto personalizado para uma licença (grupos + plano);
 * - autorizar e resolver o arquivo seguro para download.
 */
final class SkillPack
{
    public const MAX_ARCHIVE_BYTES = 10 * 1024 * 1024;
    public const MAX_UNCOMPRESSED_BYTES = 25 * 1024 * 1024;
    public const MAX_FILES = 300;

    private Db $db;
    private string $dataDir;

    public function __construct(Db $db, string $dataDir)
    {
        $this->db = $db;
        $this->dataDir = rtrim($dataDir, '/\\');
    }

    public static function normalizeSlug(string $raw): string
    {
        $s = strtolower(trim($raw));
        $s = preg_replace('/[^a-z0-9-]+/', '-', $s) ?? '';
        return trim($s, '-');
    }

    public static function isValidSlug(string $slug): bool
    {
        return (bool)preg_match('/^[a-z0-9][a-z0-9-]{1,62}[a-z0-9]?$/', $slug);
    }

    public static function normalizeMinPlan(string $plan): string
    {
        $p = strtolower(trim($plan));
        if ($p === '' || $p === 'default') {
            return 'free';
        }
        return in_array($p, ['free', 'essencial', 'pro'], true) ? $p : 'free';
    }

    public static function planRank(string $plan): int
    {
        return match (strtolower(trim($plan))) {
            'pro' => 2,
            'essencial' => 1,
            default => 0,
        };
    }

    public function packsDir(): string
    {
        return $this->dataDir . DIRECTORY_SEPARATOR . 'skill-packs';
    }

    public function resolvePackPath(string $filename): string
    {
        $base = basename($filename);
        if ($base === '' || $base !== $filename || str_contains($base, '..')) {
            throw new LicenseException('invalid_pack', 'Nome de arquivo de pacote inválido');
        }
        return $this->packsDir() . DIRECTORY_SEPARATOR . $base;
    }

    /**
     * Valida um .zip enviado, extrai os metadados das skills e grava em data/skill-packs/.
     *
     * Estrutura esperada no .zip:
     *   <skill-slug>/SKILL.md
     *   <skill-slug>/... (opcional: scripts/, references/, assets/)
     *
     * @return array{filename:string,sha256:string,size:int,skills:array<int,array{slug:string,name:string,description:string}>}
     */
    public function inspectAndStoreZip(string $sourcePath, string $slug, string $version): array
    {
        if (!is_file($sourcePath) || !is_readable($sourcePath)) {
            throw new LicenseException('invalid_archive', 'Arquivo de pacote não encontrado');
        }
        $size = filesize($sourcePath);
        if ($size === false || $size <= 0 || $size > self::MAX_ARCHIVE_BYTES) {
            throw new LicenseException('invalid_archive', 'Tamanho do pacote inválido (máximo 10 MB)');
        }
        if (!class_exists(ZipArchive::class)) {
            throw new LicenseException('server_error', 'Extensão PHP ZipArchive indisponível');
        }

        $zip = new ZipArchive();
        if ($zip->open($sourcePath) !== true) {
            throw new LicenseException('invalid_archive', 'Arquivo .zip inválido ou corrompido');
        }

        $skillsFound = [];
        $totalUncompressed = 0;

        try {
            if ($zip->numFiles <= 0 || $zip->numFiles > self::MAX_FILES) {
                throw new LicenseException('invalid_archive', 'Pacote vazio ou com arquivos demais');
            }

            for ($i = 0; $i < $zip->numFiles; $i++) {
                $stat = $zip->statIndex($i);
                if (!is_array($stat)) {
                    continue;
                }
                $entryName = (string)($stat['name'] ?? '');
                if ($entryName === '' || str_contains($entryName, "\0") || str_contains($entryName, '\\')) {
                    throw new LicenseException('invalid_archive', 'Entrada inválida no .zip');
                }
                if (str_starts_with($entryName, '/')) {
                    throw new LicenseException('invalid_archive', 'Caminho absoluto não permitido no .zip');
                }

                // Bloqueia symlinks Unix (S_IFLNK = 0120000).
                $opsys = (int)($stat['opsys'] ?? -1);
                $extAttr = (int)($stat['external_attributes'] ?? 0);
                if ($opsys === ZipArchive::OPSYS_UNIX && ((($extAttr >> 16) & 0170000) === 0120000)) {
                    throw new LicenseException('invalid_archive', 'Symlinks não são permitidos no pacote');
                }

                $parts = array_values(array_filter(explode('/', $entryName), static fn ($p) => $p !== ''));
                foreach ($parts as $part) {
                    if ($part === '.' || $part === '..') {
                        throw new LicenseException('invalid_archive', 'Path traversal não permitido no .zip');
                    }
                }
                if ($parts === []) {
                    continue;
                }

                $uncompressed = (int)($stat['size'] ?? 0);
                if ($uncompressed < 0 || $uncompressed > self::MAX_ARCHIVE_BYTES) {
                    throw new LicenseException('invalid_archive', 'Arquivo interno excede o limite permitido');
                }
                $totalUncompressed += $uncompressed;
                if ($totalUncompressed > self::MAX_UNCOMPRESSED_BYTES) {
                    throw new LicenseException('invalid_archive', 'Conteúdo descompactado excede 25 MB');
                }

                // Ignora entradas de diretório puro para detectar SKILL.md
                if (str_ends_with($entryName, '/')) {
                    continue;
                }

                // Espera <skill-slug>/SKILL.md
                if (count($parts) === 2 && strcasecmp($parts[1], 'SKILL.md') === 0) {
                    $skillSlug = $parts[0];
                    if (!self::isValidSlug($skillSlug)) {
                        throw new LicenseException('invalid_archive', "Slug de skill inválido no .zip: {$skillSlug}");
                    }
                    $rawMd = $zip->getFromIndex($i);
                    if ($rawMd === false) {
                        throw new LicenseException('invalid_archive', "Falha ao ler {$entryName}");
                    }
                    [$skName, $skDesc, $skSecretsCount] = self::parseSkillFrontmatter($skillSlug, $rawMd);
                    $skillsFound[$skillSlug] = [
                        'slug' => $skillSlug,
                        'name' => $skName,
                        'description' => $skDesc,
                        'secretsCount' => $skSecretsCount,
                    ];
                }
            }
        } finally {
            $zip->close();
        }

        if ($skillsFound === []) {
            throw new LicenseException(
                'invalid_archive',
                'Nenhuma skill encontrada. O .zip deve conter pastas no formato <slug-da-skill>/SKILL.md'
            );
        }

        ksort($skillsFound);
        $skillsList = array_values($skillsFound);

        $sha256 = hash_file('sha256', $sourcePath);
        if ($sha256 === false) {
            throw new LicenseException('server_error', 'Falha ao calcular SHA-256 do pacote');
        }

        $dir = $this->packsDir();
        if (!is_dir($dir) && !mkdir($dir, 0755, true) && !is_dir($dir)) {
            throw new LicenseException('server_error', 'Falha ao criar diretório de pacotes');
        }

        $safeVer = preg_replace('/[^a-zA-Z0-9._-]+/', '-', $version) ?? '1.0.0';
        $filename = sprintf('%s-%s-%s.zip', $slug, trim($safeVer, '-') ?: '1.0.0', substr($sha256, 0, 8));
        $destPath = $dir . DIRECTORY_SEPARATOR . $filename;

        if (!copy($sourcePath, $destPath)) {
            throw new LicenseException('server_error', 'Falha ao gravar arquivo do pacote');
        }
        @chmod($destPath, 0644);

        return [
            'filename' => $filename,
            'sha256' => $sha256,
            'size' => (int)$size,
            'skills' => $skillsList,
        ];
    }

    /**
     * Extrai name, description e quantidade de placeholders confidenciais de um SKILL.md.
     *
     * @return array{0:string,1:string,2:int}
     */
    public static function parseSkillFrontmatter(string $fallbackSlug, string $content): array
    {
        $name = $fallbackSlug;
        $desc = '';
        $normalized = ltrim(str_replace("\r\n", "\n", $content), " \t\n");
        $ids = [];
        if (preg_match_all('/\{\{(?:VAULT:(?:[a-zA-Z0-9._-]+:)?(\d+)|SECRET_(\d+))\}\}/', $normalized, $pm)) {
            foreach ($pm[1] as $idx => $v1) {
                $id = $v1 !== '' ? $v1 : ($pm[2][$idx] ?? '');
                if ($id !== '') {
                    $ids[$id] = true;
                }
            }
        }
        if (!str_starts_with($normalized, "---\n") && !str_starts_with($normalized, "---\r\n")) {
            return [$name, $desc, count($ids)];
        }
        $after = substr($normalized, 4);
        $endPos = strpos($after, "\n---");
        if ($endPos === false) {
            return [$name, $desc, count($ids)];
        }
        $block = substr($after, 0, $endPos);
        foreach (explode("\n", $block) as $line) {
            if (preg_match('/^\s*name\s*:\s*(.+?)\s*$/', $line, $m)) {
                $v = trim($m[1], " \t\"'");
                if ($v !== '') {
                    $name = $v;
                }
            } elseif (preg_match('/^\s*description\s*:\s*(.+?)\s*$/', $line, $m)) {
                $desc = trim($m[1], " \t\"'");
            } elseif (preg_match('/^\s*-\s*id\s*:\s*(\d+)\s*$/', $line, $m)) {
                $ids[$m[1]] = true;
            }
        }
        return [$name, $desc, count($ids)];
    }

    /**
     * Manifesto personalizado de grupos e pacotes para uma licença.
     *
     * @return array{plan:string,groups:array<int,array{slug:string,name:string}>,packs:array<int,array<string,mixed>>,syncHash:string}
     */
    public function manifestForLicense(array $license): array
    {
        $licenseId = (int)$license['id'];
        $plan = strtolower(trim((string)($license['plan'] ?? 'free')));
        if ($plan === '' || $plan === 'default') {
            $plan = 'free';
        }
        $userRank = self::planRank($plan);

        $groups = array_map(static fn (array $g) => [
            'slug' => (string)$g['slug'],
            'name' => (string)$g['name'],
        ], $this->db->listLicenseGroups($licenseId, true));

        $rawPacks = $this->db->listSkillPacksForLicense($licenseId);
        $packs = [];
        foreach ($rawPacks as $p) {
            $minPlan = self::normalizeMinPlan((string)($p['min_plan'] ?? 'free'));
            $unlocked = $userRank >= self::planRank($minPlan);
            $skills = json_decode((string)($p['skills_manifest_json'] ?? '[]'), true);
            if (!is_array($skills)) {
                $skills = [];
            }
            $groupSlugs = array_values(array_filter(explode(',', (string)($p['group_slugs'] ?? ''))));

            $packs[] = [
                'slug' => (string)$p['slug'],
                'name' => (string)$p['name'],
                'description' => (string)($p['description'] ?? ''),
                'version' => (string)$p['version'],
                'sha256' => (string)$p['sha256'],
                'size' => (int)$p['size'],
                'minPlan' => $minPlan,
                'unlocked' => $unlocked,
                'required' => ((int)($p['required'] ?? 1)) === 1,
                'groups' => $groupSlugs,
                'downloadUrl' => $unlocked ? ('/api/skills/download/' . rawurlencode((string)$p['slug'])) : '',
                'skills' => $skills,
            ];
        }

        $syncPayload = [
            'plan' => $plan,
            'groups' => $groups,
            'packs' => array_map(static fn (array $p) => [
                'slug' => $p['slug'],
                'version' => $p['version'],
                'sha256' => $p['sha256'],
                'unlocked' => $p['unlocked'],
                'required' => $p['required'],
            ], $packs),
        ];

        return [
            'plan' => $plan,
            'groups' => $groups,
            'packs' => $packs,
            'syncHash' => hash('sha256', (string)json_encode($syncPayload, JSON_UNESCAPED_SLASHES)),
        ];
    }

    /**
     * Valida acesso da licença ao pacote e retorna metadados + caminho no disco.
     *
     * @return array{pack:array<string,mixed>,path:string}
     */
    public function authorizeDownload(array $license, string $slug): array
    {
        $slug = self::normalizeSlug($slug);
        if (!self::isValidSlug($slug)) {
            throw new LicenseException('invalid_pack', 'Slug de pacote inválido');
        }

        $licenseId = (int)$license['id'];
        $plan = strtolower(trim((string)($license['plan'] ?? 'free')));
        if ($plan === '' || $plan === 'default') {
            $plan = 'free';
        }
        $userRank = self::planRank($plan);

        $available = $this->db->listSkillPacksForLicense($licenseId);
        $match = null;
        foreach ($available as $p) {
            if ((string)$p['slug'] === $slug) {
                $match = $p;
                break;
            }
        }
        if ($match === null) {
            throw new LicenseException('pack_forbidden', 'Pacote não liberado para o seu grupo');
        }

        $minPlan = self::normalizeMinPlan((string)($match['min_plan'] ?? 'free'));
        if ($userRank < self::planRank($minPlan)) {
            throw new LicenseException('plan_required', "Este pacote requer o plano {$minPlan}");
        }

        $path = $this->resolvePackPath((string)$match['filename']);
        if (!is_file($path)) {
            throw new LicenseException('pack_missing', 'Arquivo do pacote indisponível no servidor');
        }

        return ['pack' => $match, 'path' => $path];
    }
}

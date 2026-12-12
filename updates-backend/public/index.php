<?php

declare(strict_types=1);

require_once __DIR__ . '/../src/Db.php';
require_once __DIR__ . '/../src/LicenseException.php';
require_once __DIR__ . '/../src/License.php';
require_once __DIR__ . '/../src/TelemetrySanitizer.php';
require_once __DIR__ . '/../src/Telemetry.php';
require_once __DIR__ . '/../src/OmniRouteClient.php';
require_once __DIR__ . '/../src/LlmAccount.php';
require_once __DIR__ . '/../src/LicenseResolver.php';
require_once __DIR__ . '/../src/SkillPack.php';

use GeminiUpdates\Db;
use GeminiUpdates\License;
use GeminiUpdates\LicenseException;
use GeminiUpdates\LicenseResolver;
use GeminiUpdates\LlmAccount;
use GeminiUpdates\OmniRouteClient;
use GeminiUpdates\SkillPack;
use GeminiUpdates\Telemetry;

// Headers padrão para JSON
header('X-Content-Type-Options: nosniff');

// Carregamento de configuração
$configFile = __DIR__ . '/../config.php';
if (!file_exists($configFile)) {
    $configFile = __DIR__ . '/../config.example.php';
}

$config = file_exists($configFile) ? require $configFile : [];
$token = getenv('UPDATE_TOKEN') ?: ($config['token'] ?? 'CHANGE_ME_SECRET_TOKEN');
$dataDir = $config['data_dir'] ?? (__DIR__ . '/../data');
$dbPath = $config['db_path'] ?? ($dataDir . '/updates.db');

if (!is_dir($dataDir)) {
    mkdir($dataDir, 0755, true);
}

$db = new Db($dbPath);

// Roteamento simples
$method = $_SERVER['REQUEST_METHOD'] ?? 'GET';
$uri = parse_url($_SERVER['REQUEST_URI'] ?? '/', PHP_URL_PATH);

// Painel administrativo (HTML) — tratado antes do roteador JSON.
if ($uri === '/admin' || str_starts_with((string)$uri, '/admin/')) {
    require __DIR__ . '/../src/Admin.php';
    exit;
}

// Helper para resposta JSON
function jsonResponse(array $data, int $status = 200): void
{
    http_response_code($status);
    header('Content-Type: application/json; charset=utf-8');
    echo json_encode($data, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
    exit;
}

// Helper para autenticação por token
function requireAuth(string $expectedToken): void
{
    if (empty($expectedToken) || $expectedToken === 'CHANGE_ME_SECRET_TOKEN') {
        jsonResponse(['error' => 'Servidor não configurado com token seguro (defina UPDATE_TOKEN no ambiente ou config.php)'], 503);
    }
    $authHeader = $_SERVER['HTTP_X_UPDATE_TOKEN'] ?? '';
    if (empty($authHeader) || !hash_equals($expectedToken, $authHeader)) {
        jsonResponse(['error' => 'Acesso não autorizado'], 401);
    }
}

// Rate limit por IP baseado em arquivo (janela deslizante simples).
// Usado nas rotas públicas para evitar abuso. Retorna true se a requisição é permitida.
function rateLimitAllowed(string $dataDir, string $bucket, int $max, int $windowSeconds): bool
{
    $ip = (string)($_SERVER['REMOTE_ADDR'] ?? 'unknown');
    $key = hash('sha256', $bucket . '|' . $ip);
    $file = $dataDir . '/ratelimit-' . $bucket . '.json';

    $now = time();
    $entries = [];
    if (is_file($file)) {
        $decoded = json_decode((string)@file_get_contents($file), true);
        if (is_array($decoded)) {
            $entries = $decoded;
        }
    }

    $hits = array_values(array_filter(
        $entries[$key] ?? [],
        static fn ($ts) => is_int($ts) && $ts > $now - $windowSeconds
    ));

    if (count($hits) >= $max) {
        $entries[$key] = $hits;
        @file_put_contents($file, json_encode($entries), LOCK_EX);
        return false;
    }

    $hits[] = $now;
    $entries[$key] = $hits;

    // Poda chaves antigas para o arquivo não crescer indefinidamente.
    foreach ($entries as $k => $list) {
        if (!is_array($list)) {
            unset($entries[$k]);
            continue;
        }
        $fresh = array_values(array_filter($list, static fn ($ts) => is_int($ts) && $ts > $now - $windowSeconds));
        if (empty($fresh)) {
            unset($entries[$k]);
        } else {
            $entries[$k] = $fresh;
        }
    }

    @file_put_contents($file, json_encode($entries), LOCK_EX);
    return true;
}

// 1. GET /api/latest?app=&os=&arch=&current=
if ($method === 'GET' && $uri === '/api/latest') {
    $app = trim($_GET['app'] ?? 'geminidesktop');
    $os = trim($_GET['os'] ?? '');
    $arch = trim($_GET['arch'] ?? '');
    $channel = trim($_GET['channel'] ?? 'stable');

    if ($os === '' || $arch === '') {
        jsonResponse(['error' => 'Parâmetros os e arch são obrigatórios'], 400);
    }

    $release = $db->getLatestActive($app, $os, $arch, $channel);
    if (!$release) {
        jsonResponse(['upToDate' => true]);
    }

    jsonResponse([
        'upToDate'   => false,
        'app'        => $release['app'],
        'version'    => $release['version'],
        'url'        => '/api/download/' . $release['id'],
        'sha256'     => $release['sha256'],
        'size'       => (int)$release['size'],
        'notes'      => $release['notes'] ?? '',
        'releasedAt' => $release['created_at'],
    ]);
}

// 2. GET /api/download/{id}
if ($method === 'GET' && preg_match('#^/api/download/(\d+)$#', $uri, $matches)) {
    $id = (int)$matches[1];
    $release = $db->getById($id);

    if (!$release) {
        jsonResponse(['error' => 'Versão não encontrada'], 404);
    }

    $filename = $release['filename'];
    if (!preg_match('/^[A-Za-z0-9._-]+$/', $filename)) {
        jsonResponse(['error' => 'Nome de arquivo inválido'], 400);
    }

    $realDataDir = realpath($dataDir);
    if (!$realDataDir) {
        jsonResponse(['error' => 'Diretório de dados indisponível'], 500);
    }

    $filePath = $realDataDir . DIRECTORY_SEPARATOR . $filename;
    if (!is_file($filePath)) {
        jsonResponse(['error' => 'Arquivo binário não encontrado no servidor'], 404);
    }

    $canonicalFile = realpath($filePath);
    if ($canonicalFile === false || !str_starts_with($canonicalFile, $realDataDir . DIRECTORY_SEPARATOR)) {
        jsonResponse(['error' => 'Acesso a caminho não autorizado'], 403);
    }

    $fileSize = filesize($canonicalFile);
    header('Content-Type: application/octet-stream');
    header('Content-Disposition: attachment; filename="' . basename($filename) . '"');
    header('Content-Length: ' . (string)$fileSize);
    header('Cache-Control: public, max-age=86400');
    readfile($canonicalFile);
    exit;
}

// 3. POST /api/publish
if ($method === 'POST' && $uri === '/api/publish') {
    requireAuth($token);

    $app = trim($_POST['app'] ?? 'geminidesktop');
    $os = trim($_POST['os'] ?? '');
    $arch = trim($_POST['arch'] ?? '');
    $version = trim($_POST['version'] ?? '');
    $notes = trim($_POST['notes'] ?? '');

    if ($app === '' || $os === '' || $arch === '' || $version === '') {
        jsonResponse(['error' => 'Campos app, os, arch e version são obrigatórios'], 400);
    }

    if (!preg_match('/^[A-Za-z0-9._-]+$/', $app) ||
        !preg_match('/^[A-Za-z0-9_-]+$/', $os) ||
        !preg_match('/^[A-Za-z0-9_-]+$/', $arch) ||
        !preg_match('/^[A-Za-z0-9._-]+$/', $version)) {
        jsonResponse(['error' => 'Formatos de caracteres inválidos nos metadados'], 400);
    }

    $upload = $_FILES['file'] ?? $_FILES['binary'] ?? null;
    if (!$upload || ($upload['error'] ?? UPLOAD_ERR_NO_FILE) !== UPLOAD_ERR_OK) {
        jsonResponse(['error' => 'Arquivo binário ausente ou falha no upload: ' . ($upload['error'] ?? 'desconhecido')], 400);
    }

    // Limite de upload defensivo no backend PHP (250MB)
    $maxBytes = 250 * 1024 * 1024;
    if (($upload['size'] ?? 0) > $maxBytes) {
        jsonResponse(['error' => 'Arquivo enviado excede o limite máximo de 250MB'], 413);
    }

    $tmpPath = $upload['tmp_name'];
    if (!is_uploaded_file($tmpPath)) {
        jsonResponse(['error' => 'Arquivo temporário de upload inválido'], 400);
    }

    $sha256 = hash_file('sha256', $tmpPath);
    $size = filesize($tmpPath);
    if ($sha256 === false || $size === false || $size <= 0) {
        jsonResponse(['error' => 'Falha ao ler integridade do arquivo enviado'], 500);
    }

    // Nome determinístico e seguro para armazenamento
    $ext = ($os === 'windows') ? '.exe' : '';
    $storedFilename = sprintf('%s-%s-%s-%s-%s%s', $app, $version, $os, $arch, substr($sha256, 0, 8), $ext);
    $destPath = $dataDir . DIRECTORY_SEPARATOR . $storedFilename;

    if (!move_uploaded_file($tmpPath, $destPath)) {
        jsonResponse(['error' => 'Falha ao salvar arquivo binário no armazenamento'], 500);
    }

    chmod($destPath, 0644);

    try {
        $id = $db->createRelease($app, $os, $arch, $version, $storedFilename, $sha256, (int)$size, $notes);
    } catch (\Throwable $e) {
        @unlink($destPath);
        jsonResponse(['error' => 'Falha ao registrar release no banco: ' . $e->getMessage()], 500);
    }

    jsonResponse([
        'ok'          => true,
        'id'          => $id,
        'app'         => $app,
        'os'          => $os,
        'arch'        => $arch,
        'version'     => $version,
        'sha256'      => $sha256,
        'size'        => (int)$size,
        'downloadUrl' => '/api/download/' . $id,
    ], 201);
}

// 4. POST /api/deactivate
if ($method === 'POST' && $uri === '/api/deactivate') {
    requireAuth($token);

    $raw = file_get_contents('php://input');
    $payload = [];
    if (!empty($raw)) {
        $payload = json_decode($raw, true) ?? [];
    }
    $id = (int)($payload['id'] ?? $_POST['id'] ?? 0);
    $app = trim((string)($payload['app'] ?? $_POST['app'] ?? ''));
    $os = trim((string)($payload['os'] ?? $_POST['os'] ?? ''));
    $arch = trim((string)($payload['arch'] ?? $_POST['arch'] ?? ''));
    $version = trim((string)($payload['version'] ?? $_POST['version'] ?? ''));

    if ($id > 0) {
        $ok = $db->deactivate($id);
        jsonResponse(['ok' => $ok, 'deactivatedId' => $id]);
    } elseif ($app !== '' && $os !== '' && $arch !== '' && $version !== '') {
        $count = $db->deactivateByVersion($app, $os, $arch, $version);
        jsonResponse(['ok' => $count > 0, 'deactivatedCount' => $count]);
    } else {
        jsonResponse(['error' => 'Informe id ou combinação app, os, arch, version'], 400);
    }
}

// 5. POST /api/license/verify {email?, idToken?, activationCode?, deviceId, deviceName?}
if ($method === 'POST' && $uri === '/api/license/verify') {
    // Rate limit simples por IP para proteger a consulta pública de licenças.
    if (!rateLimitAllowed($dataDir, 'license-verify', 30, 60)) {
        jsonResponse(['error' => 'Muitas requisições; tente novamente em instantes'], 429);
    }

    $raw = file_get_contents('php://input');
    $payload = json_decode((string)$raw, true);
    $rawEmail = is_array($payload) ? trim((string)($payload['email'] ?? '')) : '';
    $rawIdToken = is_array($payload) ? trim((string)($payload['idToken'] ?? $payload['id_token'] ?? '')) : '';
    $rawActivationCode = is_array($payload) ? trim((string)($payload['activationCode'] ?? $payload['activation_code'] ?? '')) : '';
    $rawDeviceId = is_array($payload) ? trim((string)($payload['deviceId'] ?? '')) : '';
    $deviceName = is_array($payload) ? substr(trim((string)($payload['deviceName'] ?? '')), 0, 120) : '';

    $requireIdToken = (bool)($config['require_id_token'] ?? true);
    $licenseService = new License($config);
    $sub = null;
    $activationCode = null;

    try {
        if ($rawIdToken !== '') {
            $verified = $licenseService->verifyGoogleIdToken($rawIdToken, $dataDir);
            $sub = $verified['sub'];
            $email = $verified['email'];
            if ($rawEmail !== '' && License::normalizeEmail($rawEmail) !== $email) {
                throw new LicenseException('invalid_token', 'E-mail informado não confere com a conta do token Google');
            }
        } elseif ($rawActivationCode !== '') {
            if ($rawEmail === '') {
                jsonResponse(['error' => 'Campo email é obrigatório com código de ativação'], 400);
            }
            $email = License::normalizeEmail($rawEmail);
            $activationCode = License::normalizeActivationCode($rawActivationCode);
        } elseif ($requireIdToken) {
            throw new LicenseException('invalid_token', 'Informe o código de ativação ou entre com uma conta Google');
        } else {
            if ($rawEmail === '') {
                jsonResponse(['error' => 'Campo email é obrigatório'], 400);
            }
            $email = License::normalizeEmail($rawEmail);
        }

        // Janela de compatibilidade: clientes anteriores ao controle de
        // dispositivos não enviam deviceId. Por padrão é exigido; defina
        // "require_device_id" => false no config para aceitar clientes antigos
        // durante a migração (eles ficam licenciados, sem contagem de dispositivo).
        $requireDeviceId = (bool)($config['require_device_id'] ?? true);
        $deviceId = License::normalizeDeviceId($rawDeviceId, $requireDeviceId);
    } catch (LicenseException $e) {
        jsonResponse(['error' => $e->getMessage(), 'code' => $e->errorCode()], $e->httpStatus());
    }

    $license = $db->findLicense($email, $sub);
    if (!$license) {
        if ($activationCode !== null) {
            jsonResponse(['error' => 'E-mail ou código de ativação inválido', 'code' => 'invalid_activation_code'], 401);
        }
        jsonResponse(['licensed' => false, 'reason' => 'not_licensed', 'email' => $email]);
    }
    if ($sub !== null && !empty($license['google_sub']) && (string)$license['google_sub'] !== $sub) {
        jsonResponse(['licensed' => false, 'reason' => 'not_licensed', 'email' => $email]);
    }
    if ($activationCode !== null) {
        $expectedCode = strtoupper(trim((string)($license['activation_code'] ?? '')));
        if ($expectedCode === '' || !hash_equals($expectedCode, $activationCode)) {
            jsonResponse(['error' => 'E-mail ou código de ativação inválido', 'code' => 'invalid_activation_code'], 401);
        }
    }

    $evaluation = License::evaluate($license);
    if (!$evaluation['licensed']) {
        jsonResponse([
            'licensed' => false,
            'reason' => $evaluation['reason'],
            'email' => $email,
        ]);
    }

    $clientVersion = substr(trim((string)($_SERVER['HTTP_X_GMD_VERSION'] ?? '')), 0, 40);
    $clientOS = substr(trim((string)($_SERVER['HTTP_X_GMD_OS'] ?? '')), 0, 20);

    // Sem deviceId (cliente legado), não registra nem bloqueia por limite de
    // dispositivos: o recibo é emitido sem deviceId e o cliente o aceita.
    $deviceCheck = ['allowed' => true, 'devices_used' => 0, 'max_devices' => (int)($license['max_devices'] ?? 3)];
    if ($deviceId !== '') {
        $deviceCheck = $db->registerOrCheckDevice(
            (int)$license['id'],
            (int)($license['max_devices'] ?? 3),
            $deviceId,
            $deviceName,
            $clientOS,
            $clientVersion
        );
    }
    if (!$deviceCheck['allowed']) {
        jsonResponse([
            'licensed' => false,
            'reason' => 'device_limit_reached',
            'email' => $email,
            'maxDevices' => $deviceCheck['max_devices'],
            'devicesUsed' => $deviceCheck['devices_used'],
        ]);
    }

    try {
        $receipt = $licenseService->issueReceipt($license, $deviceId, (int)$deviceCheck['devices_used']);
    } catch (LicenseException $e) {
        jsonResponse(['error' => $e->getMessage(), 'code' => $e->errorCode()], $e->httpStatus());
    }

    $db->touchLicense(
        (int)$license['id'],
        $sub,
        $clientVersion,
        $clientOS
    );

    $receipt['groups'] = array_map(
        static fn (array $g): string => (string)$g['slug'],
        $db->listLicenseGroups((int)$license['id'], true)
    );

    jsonResponse($receipt);
}

// ------------------------------------------------------------------
// Telemetria (heartbeat de dispositivos, eventos anonimizados e resumo)
// ------------------------------------------------------------------
$telemetryEnabled = (bool)($config['telemetry_enabled'] ?? true);

// POST /api/telemetry/heartbeat
if ($method === 'POST' && $uri === '/api/telemetry/heartbeat') {
    if (!$telemetryEnabled) {
        jsonResponse(['ok' => false, 'error' => 'telemetria desativada'], 404);
    }
    if (!rateLimitAllowed($dataDir, 'telemetry-hb', 240, 60)) {
        jsonResponse(['error' => 'Muitas requisições; tente novamente em instantes'], 429);
    }
    $payload = json_decode((string)file_get_contents('php://input'), true);
    if (!is_array($payload)) {
        jsonResponse(['error' => 'JSON inválido'], 400);
    }
    try {
        $telemetry = new Telemetry($db, $config);
        jsonResponse($telemetry->heartbeat($payload));
    } catch (LicenseException $e) {
        jsonResponse(['error' => $e->getMessage(), 'code' => $e->errorCode()], $e->httpStatus());
    }
}

// POST /api/telemetry/event
if ($method === 'POST' && $uri === '/api/telemetry/event') {
    if (!$telemetryEnabled) {
        jsonResponse(['ok' => false, 'error' => 'telemetria desativada'], 404);
    }
    if (!rateLimitAllowed($dataDir, 'telemetry-ev', 300, 60)) {
        jsonResponse(['error' => 'Muitas requisições; tente novamente em instantes'], 429);
    }
    $payload = json_decode((string)file_get_contents('php://input'), true);
    if (!is_array($payload)) {
        jsonResponse(['error' => 'JSON inválido'], 400);
    }
    try {
        $telemetry = new Telemetry($db, $config);
        jsonResponse($telemetry->event($payload));
    } catch (LicenseException $e) {
        jsonResponse(['error' => $e->getMessage(), 'code' => $e->errorCode()], $e->httpStatus());
    }
}

// GET /api/telemetry/summary?days=30 — protegido pelo token administrativo.
if ($method === 'GET' && $uri === '/api/telemetry/summary') {
    requireAuth($token);
    $days = (int)($_GET['days'] ?? 30);
    if ($days < 1 || $days > 365) {
        $days = 30;
    }
    $telemetry = new Telemetry($db, $config);
    jsonResponse($telemetry->summary($days));
}

// ---------------------------------------------------------------- Tokens Stivetec
//
// O cliente autentica com a MESMA identidade da licença (id token Google,
// código de ativação ou e-mail), recebe uma chave própria do gateway e passa a
// falar direto com ele em /v1. Estas rotas só provisionam e informam consumo.

// POST /api/llm/credentials — devolve baseURL + chave + plano + consumo.
if ($method === 'POST' && $uri === '/api/llm/credentials') {
    if (!rateLimitAllowed($dataDir, 'llm-credentials', 60, 60)) {
        jsonResponse(['error' => 'Muitas requisições; tente novamente em instantes'], 429);
    }

    $payload = json_decode((string)file_get_contents('php://input'), true);
    if (!is_array($payload)) {
        jsonResponse(['error' => 'JSON inválido'], 400);
    }

    try {
        $license = LicenseResolver::requireLicensed($payload, $config, new License($config), $db, $dataDir);
        $accounts = new LlmAccount($db, $config);
        $credentials = $accounts->credentials((int)$license['id'], (string)($license['plan'] ?? 'free'));
        jsonResponse($credentials);
    } catch (LicenseException $e) {
        jsonResponse(['error' => $e->getMessage(), 'code' => $e->errorCode()], $e->httpStatus());
    }
}

// POST /api/llm/usage — consumo do mês (tokens para o usuário, % do limite).
if ($method === 'POST' && $uri === '/api/llm/usage') {
    if (!rateLimitAllowed($dataDir, 'llm-usage', 120, 60)) {
        jsonResponse(['error' => 'Muitas requisições; tente novamente em instantes'], 429);
    }

    $payload = json_decode((string)file_get_contents('php://input'), true);
    if (!is_array($payload)) {
        jsonResponse(['error' => 'JSON inválido'], 400);
    }

    try {
        $license = LicenseResolver::requireLicensed($payload, $config, new License($config), $db, $dataDir);
        $accounts = new LlmAccount($db, $config);
        // Inclui as janelas diária/semanal/mensal para o tooltip de cota da UI.
        jsonResponse($accounts->usageSummary((int)$license['id'], true));
    } catch (LicenseException $e) {
        jsonResponse(['error' => $e->getMessage(), 'code' => $e->errorCode()], $e->httpStatus());
    }
}

// GET /api/llm/summary?days=30 — visão administrativa agregada.
if ($method === 'GET' && $uri === '/api/llm/summary') {
    requireAuth($token);
    $days = (int)($_GET['days'] ?? 30);
    if ($days < 1 || $days > 365) {
        $days = 30;
    }
    $accounts = new LlmAccount($db, $config);
    jsonResponse([
        'accounts' => $accounts->adminOverview(),
        'totals' => $db->llmUsageTotals($days),
        'gatewayHealthy' => (new OmniRouteClient($config))->health(),
    ]);
}

// POST /api/llm/usage/report — o cliente informa tokens que ele mesmo metrificou.
//
// O gateway não expõe tokens por chave (`/api/usage/analytics` agrega todas e
// ignora filtro; `/api/usage/logs` é texto sem chave). O desktop, porém, já
// conta tokens com precisão no tokenmeter. Então o cliente reporta o DELTA do
// que consumiu — gravamos como soma, e o custo continua vindo do gateway.
if ($method === 'POST' && $uri === '/api/llm/usage/report') {
    if (!rateLimitAllowed($dataDir, 'llm-usage-report', 240, 60)) {
        jsonResponse(['error' => 'Muitas requisições; tente novamente em instantes'], 429);
    }

    $payload = json_decode((string)file_get_contents('php://input'), true);
    if (!is_array($payload)) {
        jsonResponse(['error' => 'JSON inválido'], 400);
    }

    try {
        $license = LicenseResolver::requireLicensed($payload, $config, new License($config), $db, $dataDir);
        $accounts = new LlmAccount($db, $config);
        $result = $accounts->recordClientUsage((int)$license['id'], [
            'inputTokens' => (int)($payload['inputTokens'] ?? 0),
            'cacheTokens' => (int)($payload['cacheTokens'] ?? 0),
            'outputTokens' => (int)($payload['outputTokens'] ?? 0),
            'requests' => (int)($payload['requests'] ?? 0),
        ]);
        jsonResponse($result);
    } catch (LicenseException $e) {
        jsonResponse(['error' => $e->getMessage(), 'code' => $e->errorCode()], $e->httpStatus());
    }
}

// ------------------------------------------------------------------
// Pacotes de Skills por Grupo de Usuário
// ------------------------------------------------------------------

// POST /api/skills/manifest — retorna grupos ativos da licença e pacotes disponíveis.
if ($method === 'POST' && $uri === '/api/skills/manifest') {
    if (!rateLimitAllowed($dataDir, 'skills-manifest', 60, 60)) {
        jsonResponse(['error' => 'Muitas requisições; tente novamente em instantes'], 429);
    }

    $payload = json_decode((string)file_get_contents('php://input'), true);
    if (!is_array($payload)) {
        jsonResponse(['error' => 'JSON inválido'], 400);
    }

    try {
        $license = LicenseResolver::requireLicensed($payload, $config, new License($config), $db, $dataDir);
        $skillPacks = new SkillPack($db, $dataDir);
        jsonResponse($skillPacks->manifestForLicense($license));
    } catch (LicenseException $e) {
        jsonResponse(['error' => $e->getMessage(), 'code' => $e->errorCode()], $e->httpStatus());
    }
}

// POST /api/skills/download/{slug} — download autenticado do .zip de um pacote.
if ($method === 'POST' && preg_match('#^/api/skills/download/([A-Za-z0-9-]+)$#', $uri, $sm)) {
    if (!rateLimitAllowed($dataDir, 'skills-download', 60, 60)) {
        jsonResponse(['error' => 'Muitas requisições; tente novamente em instantes'], 429);
    }

    $payload = json_decode((string)file_get_contents('php://input'), true);
    if (!is_array($payload)) {
        jsonResponse(['error' => 'JSON inválido'], 400);
    }

    try {
        $license = LicenseResolver::requireLicensed($payload, $config, new License($config), $db, $dataDir);
        $skillPacks = new SkillPack($db, $dataDir);
        $resolved = $skillPacks->authorizeDownload($license, $sm[1]);
        $pack = $resolved['pack'];
        $path = $resolved['path'];
        $fileSize = filesize($path);

        header('Content-Type: application/zip');
        header('Content-Disposition: attachment; filename="' . basename((string)$pack['filename']) . '"');
        header('Content-Length: ' . (string)$fileSize);
        header('X-Checksum-Sha256: ' . (string)$pack['sha256']);
        header('Cache-Control: private, max-age=300');
        readfile($path);
        exit;
    } catch (LicenseException $e) {
        jsonResponse(['error' => $e->getMessage(), 'code' => $e->errorCode()], $e->httpStatus());
    }
}

// Rota não encontrada
jsonResponse(['error' => 'Endpoint não encontrado'], 404);

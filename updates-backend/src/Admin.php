<?php

declare(strict_types=1);

/*
 * Painel administrativo de licenças do Gemini Desktop.
 *
 * Incluído por public/index.php, que já definiu $config, $dataDir, $db,
 * $method e $uri. Não é acessível diretamente (fica fora de public/).
 */

use GeminiUpdates\Db;

/** @var array $config */
/** @var string $dataDir */
/** @var Db $db */
/** @var string $method */
/** @var string $uri */

// ------------------------------------------------------------------ sessão

$isHttps = (!empty($_SERVER['HTTPS']) && $_SERVER['HTTPS'] !== 'off')
    || (($_SERVER['HTTP_X_FORWARDED_PROTO'] ?? '') === 'https');

session_set_cookie_params([
    'httponly' => true,
    'samesite' => 'Strict',
    'secure' => $isHttps,
    'path' => '/',
]);
session_start();

if (empty($_SESSION['csrf'])) {
    $_SESSION['csrf'] = bin2hex(random_bytes(32));
}

$adminHash = (string)($config['admin_password_hash'] ?? '');

function e(string $value): string
{
    return htmlspecialchars($value, ENT_QUOTES | ENT_SUBSTITUTE, 'UTF-8');
}

function adminRedirect(string $location): never
{
    header('Location: ' . $location, true, 303);
    exit;
}

function isLoggedIn(): bool
{
    return !empty($_SESSION['admin_authed']);
}

function requireLogin(): void
{
    if (!isLoggedIn()) {
        adminRedirect('/admin');
    }
}

function verifyCsrf(): void
{
    $sent = (string)($_POST['csrf'] ?? '');
    if ($sent === '' || !hash_equals((string)$_SESSION['csrf'], $sent)) {
        http_response_code(403);
        echo '<!doctype html><meta charset="utf-8"><p>Requisição inválida (CSRF). <a href="/admin">Voltar</a></p>';
        exit;
    }
}

/** Rate limit por IP usando o mesmo helper de arquivo do index.php. */
function loginRateLimit(string $dataDir): bool
{
    $ip = (string)($_SERVER['REMOTE_ADDR'] ?? 'unknown');
    $file = $dataDir . '/ratelimit-admin-login.json';
    $now = time();
    $window = 300;
    $max = 5;

    $entries = [];
    if (is_file($file)) {
        $decoded = json_decode((string)@file_get_contents($file), true);
        if (is_array($decoded)) {
            $entries = $decoded;
        }
    }

    $key = hash('sha256', $ip);
    $hits = array_values(array_filter($entries[$key] ?? [], static fn ($ts) => is_int($ts) && $ts > $now - $window));
    if (count($hits) >= $max) {
        return false;
    }
    $hits[] = $now;
    $entries = [$key => $hits];
    @file_put_contents($file, json_encode($entries), LOCK_EX);
    return true;
}

// ------------------------------------------------------------------ rotas

$path = rtrim((string)$uri, '/');
if ($path === '') {
    $path = '/admin';
}

// POST /admin/login
if ($method === 'POST' && $path === '/admin/login') {
    verifyCsrf();

    if (!loginRateLimit($dataDir)) {
        renderLogin('Muitas tentativas. Aguarde alguns minutos.', '');
        exit;
    }

    if ($adminHash === '') {
        renderLogin('O painel não está configurado (admin_password_hash ausente).', '');
        exit;
    }

    $password = (string)($_POST['password'] ?? '');
    if (password_verify($password, $adminHash)) {
        session_regenerate_id(true);
        $_SESSION['admin_authed'] = true;
        $_SESSION['csrf'] = bin2hex(random_bytes(32));
        adminRedirect('/admin/licenses');
    }

    renderLogin('Senha incorreta.', '');
    exit;
}

// POST /admin/logout
if ($method === 'POST' && $path === '/admin/logout') {
    verifyCsrf();
    $_SESSION = [];
    session_destroy();
    adminRedirect('/admin');
}

// GET /admin — login ou redireciona
if ($method === 'GET' && $path === '/admin') {
    if (isLoggedIn()) {
        adminRedirect('/admin/licenses');
    }
    if ($adminHash === '') {
        renderLogin('', 'O painel ainda não foi configurado. Defina admin_password_hash no config.php.');
        exit;
    }
    renderLogin('', '');
    exit;
}

// GET /admin/licenses — listagem
if ($method === 'GET' && $path === '/admin/licenses') {
    requireLogin();
    $q = trim((string)($_GET['q'] ?? ''));
    $licenses = $db->listLicenses($q);
    $groupMap = $db->listLicenseGroupMap();
    renderList($licenses, $q, flashTake(), $groupMap);
    exit;
}

// GET /admin/telemetry — saúde dos clientes, adoção de versões e erros
if ($method === 'GET' && $path === '/admin/telemetry') {
    requireLogin();
    $days = (int)($_GET['days'] ?? 30);
    if ($days < 1 || $days > 365) {
        $days = 30;
    }
    renderTelemetry($db, $days);
    exit;
}

// GET /admin/accounts — contas do modo "Tokens Stivetec"
if ($method === 'GET' && $path === '/admin/accounts') {
    requireLogin();
    $days = (int)($_GET['days'] ?? 30);
    if ($days < 1 || $days > 365) {
        $days = 30;
    }
    renderAccounts($db, $config, $days, flashTake());
    exit;
}

// POST /admin/accounts/plans — modelo padrão por plano (free/essencial/pro)
if ($method === 'POST' && $path === '/admin/accounts/plans') {
    requireLogin();
    verifyCsrf();
    require_once __DIR__ . '/License.php';
    require_once __DIR__ . '/OmniRouteClient.php';
    require_once __DIR__ . '/LlmAccount.php';

    foreach (['free', 'essencial', 'pro'] as $planSlug) {
        // Valor inválido é ignorado em silêncio: o formulário é operacional e
        // não vale abortar o salvamento dos outros planos por causa de um campo.
        $model = (string)preg_replace('/[\x00-\x1F\x7F]/', '', trim((string)($_POST['model_' . $planSlug] ?? '')));
        $model = trim($model);
        if ($model === '' || strlen($model) > 120) {
            continue;
        }
        $db->setLlmPlanDefaultModel($planSlug, $model);
    }
    flashSet('Modelos padrão atualizados.');
    adminRedirect('/admin/accounts');
}

// POST /admin/accounts/{id}/plan — troca o plano e reaplica o limite
if ($method === 'POST' && preg_match('#^/admin/accounts/(\d+)/plan$#', $path, $m)) {
    requireLogin();
    verifyCsrf();
    $accountId = (int)$m[1];
    $plan = strtolower(trim((string)($_POST['plan'] ?? 'free')));

    $account = $db->getLlmAccount($accountId);
    if ($account === null) {
        flashSet('Conta não encontrada.');
        adminRedirect('/admin/accounts');
    }
    $licenseId = (int)$account['license_id'];
    $newStatus = trim((string)($_POST['status'] ?? (string)$account['status']));
    if (!in_array($newStatus, ['active', 'suspended'], true)) {
        $newStatus = 'active';
    }

    try {
        require_once __DIR__ . '/License.php';
        require_once __DIR__ . '/OmniRouteClient.php';
        require_once __DIR__ . '/LlmAccount.php';

        $accounts = new \GeminiUpdates\LlmAccount($db, $config);
        if ($newStatus !== (string)$account['status']) {
            $db->updateLlmAccount(
                $accountId,
                (string)$account['plan'],
                $newStatus,
                (int)$account['monthly_cost_limit_micros']
            );
        }
        $res = $accounts->applyPlan($licenseId, $plan);
        flashSet('Plano aplicado: ' . $plan . ' (limite US$ '
            . number_format((float)$res['monthlyCostLimitUsd'], 2, ',', '.') . '/mês).');
    } catch (\Throwable $e) {
        flashSet('Falha ao aplicar plano: ' . $e->getMessage());
    }
    adminRedirect('/admin/accounts');
}

// POST /admin/accounts/{id}/sync — sincroniza consumo e custo do gateway
if ($method === 'POST' && preg_match('#^/admin/accounts/(\d+)/sync$#', $path, $m)) {
    requireLogin();
    verifyCsrf();
    $accountId = (int)$m[1];
    try {
        require_once __DIR__ . '/License.php';
        require_once __DIR__ . '/OmniRouteClient.php';
        require_once __DIR__ . '/LlmAccount.php';
        $accounts = new \GeminiUpdates\LlmAccount($db, $config);
        $res = $accounts->refreshUsage($accountId);
        flashSet('Consumo sincronizado: US$ '
            . number_format((float)($res['costUsd'] ?? 0), 4, ',', '.') . ' no período.');
    } catch (\Throwable $e) {
        flashSet('Falha ao sincronizar: ' . $e->getMessage());
    }
    adminRedirect('/admin/accounts');
}

// GET /admin/skills — grupos de usuário e pacotes de skills
if ($method === 'GET' && $path === '/admin/skills') {
    requireLogin();
    $editGroupId = (int)($_GET['edit_group'] ?? 0);
    $editPackId = (int)($_GET['edit_pack'] ?? 0);
    renderSkillsAdmin($db, $dataDir, flashTake(), $editGroupId, $editPackId);
    exit;
}

// POST /admin/skills/groups — criar ou atualizar grupo
if ($method === 'POST' && $path === '/admin/skills/groups') {
    requireLogin();
    verifyCsrf();
    require_once __DIR__ . '/LicenseException.php';
    require_once __DIR__ . '/SkillPack.php';

    $id = (int)($_POST['id'] ?? 0);
    $slug = \GeminiUpdates\SkillPack::normalizeSlug((string)($_POST['slug'] ?? ''));
    $name = trim((string)($_POST['name'] ?? ''));
    $description = trim((string)($_POST['description'] ?? ''));
    $active = !empty($_POST['active']) ? 1 : 0;

    if (!\GeminiUpdates\SkillPack::isValidSlug($slug) || $name === '') {
        flashSet('Informe um slug válido (letras minúsculas, números, hífen) e um nome para o grupo.');
        adminRedirect('/admin/skills');
    }

    $existing = $db->findUserGroupBySlug($slug);
    if ($existing !== null && (int)$existing['id'] !== $id) {
        flashSet("Já existe um grupo com o slug '{$slug}'.");
        adminRedirect('/admin/skills');
    }

    if ($id > 0) {
        $db->updateUserGroup($id, $slug, $name, $description, $active);
        flashSet("Grupo '{$name}' atualizado.");
    } else {
        $db->createUserGroup($slug, $name, $description, $active);
        flashSet("Grupo '{$name}' criado.");
    }
    adminRedirect('/admin/skills');
}

// POST /admin/skills/groups/{id}/delete — excluir grupo
if ($method === 'POST' && preg_match('#^/admin/skills/groups/(\d+)/delete$#', $path, $gm)) {
    requireLogin();
    verifyCsrf();
    $db->deleteUserGroup((int)$gm[1]);
    flashSet('Grupo excluído.');
    adminRedirect('/admin/skills');
}

// POST /admin/skills/packs — criar ou atualizar pacote de skills (.zip)
if ($method === 'POST' && $path === '/admin/skills/packs') {
    requireLogin();
    verifyCsrf();
    require_once __DIR__ . '/LicenseException.php';
    require_once __DIR__ . '/SkillPack.php';

    $id = (int)($_POST['id'] ?? 0);
    $existing = $id > 0 ? $db->getSkillPack($id) : null;
    if ($id > 0 && $existing === null) {
        flashSet('Pacote não encontrado.');
        adminRedirect('/admin/skills');
    }

    $slug = $existing !== null
        ? (string)$existing['slug']
        : \GeminiUpdates\SkillPack::normalizeSlug((string)($_POST['slug'] ?? ''));
    $name = trim((string)($_POST['name'] ?? ''));
    $description = trim((string)($_POST['description'] ?? ''));
    $version = trim((string)($_POST['version'] ?? '1.0.0')) ?: '1.0.0';
    $minPlan = \GeminiUpdates\SkillPack::normalizeMinPlan((string)($_POST['min_plan'] ?? 'free'));
    $active = !empty($_POST['active']) ? 1 : 0;

    if (!\GeminiUpdates\SkillPack::isValidSlug($slug) || $name === '') {
        flashSet('Informe um slug válido e um nome para o pacote.');
        adminRedirect('/admin/skills');
    }
    if ($existing === null && $db->findSkillPackBySlug($slug) !== null) {
        flashSet("Já existe um pacote com o slug '{$slug}'.");
        adminRedirect('/admin/skills');
    }

    $skillPacks = new \GeminiUpdates\SkillPack($db, $dataDir);
    $upload = $_FILES['archive'] ?? null;
    $hasUpload = is_array($upload) && ($upload['error'] ?? UPLOAD_ERR_NO_FILE) === UPLOAD_ERR_OK;

    if (is_array($upload) && ($upload['error'] ?? UPLOAD_ERR_NO_FILE) !== UPLOAD_ERR_NO_FILE && !$hasUpload) {
        flashSet('Falha no upload do arquivo .zip (código ' . (int)($upload['error'] ?? -1) . ').');
        adminRedirect('/admin/skills');
    }

    if ($existing === null && !$hasUpload) {
        flashSet('Envie um arquivo .zip contendo as skills (<slug>/SKILL.md) para criar o pacote.');
        adminRedirect('/admin/skills');
    }

    try {
        $oldFilename = $existing !== null ? (string)$existing['filename'] : '';
        if ($hasUpload) {
            $tmpPath = (string)$upload['tmp_name'];
            $stored = $skillPacks->inspectAndStoreZip($tmpPath, $slug, $version);
            $filename = $stored['filename'];
            $sha256 = $stored['sha256'];
            $size = $stored['size'];
            $manifestJson = (string)json_encode($stored['skills'], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
        } else {
            $filename = $oldFilename;
            $sha256 = (string)$existing['sha256'];
            $size = (int)$existing['size'];
            $manifestJson = (string)$existing['skills_manifest_json'];
        }

        if ($existing !== null) {
            $db->updateSkillPack($id, $name, $description, $version, $filename, $sha256, $size, $minPlan, $manifestJson, $active);
            $packId = $id;
            if ($hasUpload && $oldFilename !== '' && $oldFilename !== $filename) {
                @unlink($skillPacks->resolvePackPath($oldFilename));
            }
        } else {
            $packId = $db->createSkillPack($slug, $name, $description, $version, $filename, $sha256, $size, $minPlan, $manifestJson, $active);
        }

        $selectedGroups = $_POST['pack_groups'] ?? [];
        $requiredGroups = $_POST['pack_required'] ?? [];
        $groupMap = [];
        if (is_array($selectedGroups)) {
            foreach ($selectedGroups as $gid) {
                $gidInt = (int)$gid;
                if ($gidInt > 0) {
                    $groupMap[$gidInt] = is_array($requiredGroups) && in_array((string)$gidInt, array_map('strval', $requiredGroups), true) ? 1 : 0;
                }
            }
        }
        $db->setPackGroups($packId, $groupMap);

        flashSet($existing !== null ? "Pacote '{$name}' atualizado." : "Pacote '{$name}' publicado.");
    } catch (\Throwable $e) {
        flashSet('Erro ao salvar pacote: ' . $e->getMessage());
    }
    adminRedirect('/admin/skills');
}

// POST /admin/skills/packs/{id}/delete — excluir pacote
if ($method === 'POST' && preg_match('#^/admin/skills/packs/(\d+)/delete$#', $path, $pm)) {
    requireLogin();
    verifyCsrf();
    require_once __DIR__ . '/LicenseException.php';
    require_once __DIR__ . '/SkillPack.php';

    $id = (int)$pm[1];
    $pack = $db->getSkillPack($id);
    if ($pack !== null) {
        $filename = (string)$pack['filename'];
        $db->deleteSkillPack($id);
        if ($filename !== '') {
            try {
                $skillPacks = new \GeminiUpdates\SkillPack($db, $dataDir);
                @unlink($skillPacks->resolvePackPath($filename));
            } catch (\Throwable) {
            }
        }
        flashSet('Pacote excluído.');
    }
    adminRedirect('/admin/skills');
}

// GET /admin/licenses/new — formulário de criação
if ($method === 'GET' && $path === '/admin/licenses/new') {
    requireLogin();
    renderForm(null, [], '', [], $db->listUserGroups(false), []);
    exit;
}

// POST /admin/licenses — criação
if ($method === 'POST' && $path === '/admin/licenses') {
    requireLogin();
    verifyCsrf();

    $email = Db::normalizeEmail((string)($_POST['email'] ?? ''));
    $name = trim((string)($_POST['name'] ?? ''));
    $note = trim((string)($_POST['note'] ?? ''));
    $status = (string)($_POST['status'] ?? 'active');
    $plan = trim((string)($_POST['plan'] ?? 'default'));
    $maxDevices = parseMaxDevices((string)($_POST['max_devices'] ?? '3'));
    $expiresAt = parseExpires((string)($_POST['expires_at'] ?? ''));
    $groupIds = parseIntArray($_POST['groups'] ?? []);
    $allGroups = $db->listUserGroups(false);

    if (!filter_var($email, FILTER_VALIDATE_EMAIL)) {
        renderForm(null, ['email' => $email, 'name' => $name, 'note' => $note, 'status' => $status, 'plan' => $plan, 'max_devices' => (string)$maxDevices, 'expires_at' => (string)($_POST['expires_at'] ?? '')], 'Informe um e-mail válido.', [], $allGroups, $groupIds);
        exit;
    }

    if ($db->findLicense($email) !== null) {
        renderForm(null, ['email' => $email, 'name' => $name, 'note' => $note, 'status' => $status, 'plan' => $plan, 'max_devices' => (string)$maxDevices, 'expires_at' => (string)($_POST['expires_at'] ?? '')], 'Já existe uma licença para este e-mail.', [], $allGroups, $groupIds);
        exit;
    }

    $newId = $db->createLicense($email, $name, $note, $status, $plan !== '' ? $plan : 'default', $expiresAt, $maxDevices);
    $db->setLicenseGroups($newId, $groupIds);
    $created = $db->getLicense($newId);
    $codeMsg = !empty($created['activation_code']) ? (' Código de ativação: ' . $created['activation_code']) : '';
    flashSet('Licença criada com sucesso.' . $codeMsg);
    adminRedirect('/admin/licenses');
}

// POST /admin/licenses/{id}/code/regenerate
if (preg_match('#^/admin/licenses/(\d+)/code/regenerate$#', $path, $cm)) {
    requireLogin();
    verifyCsrf();
    $id = (int)$cm[1];
    $license = $db->getLicense($id);
    if ($license === null) {
        http_response_code(404);
        echo '<!doctype html><meta charset="utf-8"><p>Licença não encontrada. <a href="/admin/licenses">Voltar</a></p>';
        exit;
    }
    $newCode = $db->regenerateActivationCode($id);
    flashSet('Novo código de ativação gerado: ' . $newCode);
    adminRedirect('/admin/licenses/' . $id . '/edit');
}

// Rotas de dispositivos vinculados:
// POST /admin/licenses/{id}/devices/{deviceRowId}/delete
// POST /admin/licenses/{id}/devices/clear
if (preg_match('#^/admin/licenses/(\d+)/devices/(?:(\d+)/delete|clear)$#', $path, $dm)) {
    requireLogin();
    verifyCsrf();
    $id = (int)$dm[1];
    $license = $db->getLicense($id);
    if ($license === null) {
        http_response_code(404);
        echo '<!doctype html><meta charset="utf-8"><p>Licença não encontrada. <a href="/admin/licenses">Voltar</a></p>';
        exit;
    }
    if (!empty($dm[2])) {
        $db->removeLicenseDevice($id, (int)$dm[2]);
        flashSet('Dispositivo removido.');
    } else {
        $db->clearLicenseDevices($id);
        flashSet('Dispositivos vinculados limpos.');
    }
    adminRedirect('/admin/licenses/' . $id . '/edit');
}

// Rotas com id: /admin/licenses/{id}/edit, /admin/licenses/{id}, /admin/licenses/{id}/delete
if (preg_match('#^/admin/licenses/(\d+)(/edit|/delete)?$#', $path, $m)) {
    requireLogin();
    $id = (int)$m[1];
    $action = $m[2] ?? '';
    $license = $db->getLicense($id);
    if ($license === null) {
        http_response_code(404);
        echo '<!doctype html><meta charset="utf-8"><p>Licença não encontrada. <a href="/admin/licenses">Voltar</a></p>';
        exit;
    }

    if ($method === 'GET' && $action === '/edit') {
        $devices = $db->listLicenseDevices($id);
        $allGroups = $db->listUserGroups(false);
        $selectedGroupIds = $db->getLicenseGroupIds($id);
        renderForm($license, [], '', $devices, $allGroups, $selectedGroupIds);
        exit;
    }

    if ($method === 'POST' && $action === '/delete') {
        verifyCsrf();
        $db->deleteLicense($id);
        flashSet('Licença excluída.');
        adminRedirect('/admin/licenses');
    }

    if ($method === 'POST' && $action === '') {
        verifyCsrf();

        $email = Db::normalizeEmail((string)($_POST['email'] ?? ''));
        $name = trim((string)($_POST['name'] ?? ''));
        $note = trim((string)($_POST['note'] ?? ''));
        $status = (string)($_POST['status'] ?? 'active');
        $plan = trim((string)($_POST['plan'] ?? 'default'));
        $maxDevices = parseMaxDevices((string)($_POST['max_devices'] ?? (string)($license['max_devices'] ?? 3)));
        $expiresAt = parseExpires((string)($_POST['expires_at'] ?? ''));
        $groupIds = parseIntArray($_POST['groups'] ?? []);
        $allGroups = $db->listUserGroups(false);

        if (!filter_var($email, FILTER_VALIDATE_EMAIL)) {
            $devices = $db->listLicenseDevices($id);
            renderForm($license, ['email' => $email, 'name' => $name, 'note' => $note, 'status' => $status, 'plan' => $plan, 'max_devices' => (string)$maxDevices, 'expires_at' => (string)($_POST['expires_at'] ?? '')], 'Informe um e-mail válido.', $devices, $allGroups, $groupIds);
            exit;
        }

        $existing = $db->findLicense($email);
        if ($existing !== null && (int)$existing['id'] !== $id) {
            $devices = $db->listLicenseDevices($id);
            renderForm($license, ['email' => $email, 'name' => $name, 'note' => $note, 'status' => $status, 'plan' => $plan, 'max_devices' => (string)$maxDevices, 'expires_at' => (string)($_POST['expires_at'] ?? '')], 'Já existe outra licença com este e-mail.', $devices, $allGroups, $groupIds);
            exit;
        }

        $db->updateLicense($id, $email, $name, $note, $status, $plan !== '' ? $plan : 'default', $expiresAt, $maxDevices);
        $db->setLicenseGroups($id, $groupIds);
        flashSet('Licença atualizada.');
        adminRedirect('/admin/licenses');
    }
}

// 404 do painel
http_response_code(404);
echo '<!doctype html><meta charset="utf-8"><p>Página não encontrada. <a href="/admin/licenses">Voltar</a></p>';
exit;

// ------------------------------------------------------------- utilitários

function parseMaxDevices(string $value): int
{
    $n = (int)trim($value);
    return $n < 0 ? 0 : $n;
}

/** @return int[] */
function parseIntArray(mixed $raw): array
{
    if (!is_array($raw)) {
        return [];
    }
    return array_values(array_unique(array_filter(array_map('intval', $raw), static fn ($v) => $v > 0)));
}

function parseExpires(string $value): ?string
{
    $value = trim($value);
    if ($value === '') {
        return null;
    }
    $ts = strtotime($value . ' 23:59:59');
    if ($ts === false) {
        return null;
    }
    return date('Y-m-d H:i:s', $ts);
}

function flashSet(string $message): void
{
    $_SESSION['flash'] = $message;
}

function flashTake(): string
{
    $message = (string)($_SESSION['flash'] ?? '');
    unset($_SESSION['flash']);
    return $message;
}

// ---------------------------------------------------------------- renderers

function renderHead(string $title): void
{
    echo '<!doctype html>
<html lang="pt-BR">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex, nofollow">
<title>' . e($title) . ' — Licenças</title>
<style>
  :root {
    --bg: #f6f8fc; --panel: #fff; --line: rgba(17,24,39,.10); --text: #16181d;
    --muted: #565c6b; --blue: #1a73e8; --red: #c5221f; --green: #0f9d58;
    --font: "Google Sans", system-ui, -apple-system, "Segoe UI", Roboto, Arial, sans-serif;
  }
  * { box-sizing: border-box; }
  body { margin: 0; font-family: var(--font); background: var(--bg); color: var(--text); line-height: 1.55; }
  .topbar { display: flex; align-items: center; justify-content: space-between; gap: 16px;
    padding: 14px 24px; background: var(--panel); border-bottom: 1px solid var(--line); }
  .topbar strong { font-size: 15px; }
  .wrap { max-width: 1040px; margin: 0 auto; padding: 28px 24px 64px; }
  h1 { font-size: 22px; margin: 0 0 4px; }
  .sub { color: var(--muted); font-size: 14px; margin-bottom: 22px; }
  .card { background: var(--panel); border: 1px solid var(--line); border-radius: 14px; padding: 20px; }
  .card.narrow { max-width: 420px; margin: 8vh auto 0; }
  label { display: block; font-size: 13px; font-weight: 600; margin: 14px 0 6px; }
  input, select, textarea { width: 100%; padding: 9px 11px; font: inherit; font-size: 14px;
    border: 1px solid var(--line); border-radius: 9px; background: #fff; color: var(--text); }
  textarea { resize: vertical; min-height: 64px; }
  .btn { display: inline-flex; align-items: center; gap: 6px; padding: 9px 16px; font: inherit;
    font-size: 14px; font-weight: 600; border-radius: 9px; border: 1px solid transparent;
    background: var(--blue); color: #fff; cursor: pointer; text-decoration: none; }
  .btn.secondary { background: #fff; color: var(--text); border-color: var(--line); }
  .btn.danger { background: #fff; color: var(--red); border-color: rgba(197,34,31,.35); }
  .btn.small { padding: 5px 10px; font-size: 12.5px; }
  .row { display: flex; gap: 10px; flex-wrap: wrap; align-items: center; }
  .spacer { flex: 1; }
  table { width: 100%; border-collapse: collapse; font-size: 14px; }
  th, td { text-align: left; padding: 11px 10px; border-bottom: 1px solid var(--line); vertical-align: top; }
  th { font-size: 12px; text-transform: uppercase; letter-spacing: .04em; color: var(--muted); }
  tr:last-child td { border-bottom: 0; }
  .pill { display: inline-block; padding: 2px 9px; border-radius: 999px; font-size: 12px; font-weight: 600; }
  .pill.active { background: rgba(15,157,88,.12); color: var(--green); }
  .pill.suspended { background: rgba(197,34,31,.10); color: var(--red); }
  .pill.expired { background: rgba(120,120,120,.14); color: var(--muted); }
  .muted { color: var(--muted); font-size: 12.5px; }
  .msg { padding: 11px 14px; border-radius: 10px; font-size: 14px; margin-bottom: 16px; }
  .msg.ok { background: rgba(15,157,88,.10); color: #0b6b3e; }
  .msg.err { background: rgba(197,34,31,.08); color: var(--red); }
  .empty { text-align: center; padding: 36px 16px; color: var(--muted); }
  form.inline { display: inline; }
</style>
</head>
<body>';
}

function renderTopbar(): void
{
    echo '<div class="topbar"><strong>Gemini Desktop — Licenças</strong>'
        . '<div class="row" style="gap:8px">'
        . '<a class="btn secondary small" href="/admin/licenses">Licenças</a>'
        . '<a class="btn secondary small" href="/admin/skills">Grupos &amp; Skills</a>'
        . '<a class="btn secondary small" href="/admin/telemetry">Clientes</a>'
        . '<a class="btn secondary small" href="/admin/accounts">Tokens</a>'
        . '<form class="inline" method="post" action="/admin/logout">'
        . '<input type="hidden" name="csrf" value="' . e((string)$_SESSION['csrf']) . '">'
        . '<button class="btn secondary small" type="submit">Sair</button></form></div></div>';
}

function renderLogin(string $error, string $notice): void
{
    renderHead('Entrar');
    echo '<div class="wrap"><div class="card narrow"><h1>Painel de licenças</h1>'
        . '<div class="sub">Acesso restrito.</div>';
    if ($notice !== '') {
        echo '<div class="msg err">' . e($notice) . '</div>';
    }
    if ($error !== '') {
        echo '<div class="msg err">' . e($error) . '</div>';
    }
    echo '<form method="post" action="/admin/login">'
        . '<input type="hidden" name="csrf" value="' . e((string)$_SESSION['csrf']) . '">'
        . '<label for="password">Senha</label>'
        . '<input id="password" type="password" name="password" autocomplete="current-password" required autofocus>'
        . '<div style="margin-top:18px"><button class="btn" type="submit">Entrar</button></div>'
        . '</form></div></div></body></html>';
}

/**
 * Página de clientes/telemetria: adoção de versões, saúde por dispositivo,
 * erros agrupados e totais de uso. Nunca exibe conteúdo de conversa — apenas
 * metadados e mensagens de erro já anonimizadas.
 */
function renderTelemetry(Db $db, int $days): void
{
    $devices = $db->listTelemetryDevices($days);
    $adoption = $db->telemetryVersionAdoption($days);
    $topEvents = $db->telemetryTopEvents($days, 30);
    $usage = $db->telemetryUsageTotals($days);

    $totalDevices = count($devices);
    $now = time();
    $online24h = 0;
    $stale = 0;
    $latestVersion = $adoption[0]['version'] ?? '';
    $outdated = 0;
    foreach ($devices as $d) {
        $seen = !empty($d['last_seen_at']) ? strtotime((string)$d['last_seen_at']) : 0;
        if ($seen !== false && $seen > 0 && ($now - $seen) < 86400) {
            $online24h++;
        }
        if ($seen !== false && $seen > 0 && ($now - $seen) > 7 * 86400) {
            $stale++;
        }
        if ($latestVersion !== '' && (string)($d['app_version'] ?? '') !== $latestVersion) {
            $outdated++;
        }
    }

    renderHead('Clientes');
    renderTopbar();
    echo '<div class="wrap"><h1>Clientes</h1>'
        . '<div class="sub">Saúde dos computadores, versões em uso e erros recentes (últimos ' . (int)$days . ' dias).</div>';

    echo '<div class="row" style="margin:16px 0;gap:12px;flex-wrap:wrap">'
        . '<a class="btn secondary small" href="/admin/telemetry?days=7">7 dias</a>'
        . '<a class="btn secondary small" href="/admin/telemetry?days=30">30 dias</a>'
        . '<a class="btn secondary small" href="/admin/telemetry?days=90">90 dias</a>'
        . '<span class="spacer"></span>'
        . '<a class="btn secondary small" href="/api/telemetry/summary?days=' . (int)$days . '" target="_blank">JSON</a>'
        . '</div>';

    // Cartões de resumo
    echo '<div class="row" style="gap:12px;flex-wrap:wrap;margin-bottom:18px">';
    $cards = [
        ['Clientes vistos', (string)$totalDevices],
        ['Online (24h)', (string)$online24h],
        ['Desatualizados', (string)$outdated],
        ['Sem contato 7d+', (string)$stale],
    ];
    foreach ($cards as [$label, $value]) {
        echo '<div class="card" style="min-width:150px;padding:14px 16px">'
            . '<div class="muted" style="font-size:12px">' . e($label) . '</div>'
            . '<div style="font-size:24px;font-weight:600">' . e($value) . '</div></div>';
    }
    echo '</div>';

    // Adoção de versões
    echo '<div class="card" style="padding:14px 16px;margin-bottom:18px">'
        . '<strong>Adoção de versões</strong>'
        . '<div class="sub" style="margin:2px 0 10px">Quantos computadores estão em cada versão.</div>';
    if (empty($adoption)) {
        echo '<div class="muted">Ainda não há heartbeats no período.</div>';
    } else {
        $max = max(array_map(fn($a) => (int)$a['devices'], $adoption));
        echo '<table><thead><tr><th>Versão</th><th>Clientes</th><th style="width:55%">Distribuição</th></tr></thead><tbody>';
        foreach ($adoption as $a) {
            $count = (int)$a['devices'];
            $pct = $max > 0 ? (int)round($count * 100 / $max) : 0;
            $isLatest = ((string)$a['version'] === $latestVersion);
            echo '<tr><td><code>' . e((string)$a['version']) . '</code>'
                . ($isLatest ? ' <span class="pill active">mais recente</span>' : '')
                . '</td><td>' . $count . '</td>'
                . '<td><div style="background:#e8eefc;border-radius:6px;height:10px;width:100%">'
                . '<div style="background:' . ($isLatest ? '#0f9d58' : '#1a73e8') . ';border-radius:6px;height:10px;width:' . $pct . '%"></div>'
                . '</div></td></tr>';
        }
        echo '</tbody></table>';
    }
    echo '</div>';

    // Uso agregado
    if (!empty($usage) && (int)($usage['turns'] ?? 0) > 0) {
        $cost = ((int)($usage['cost_micros'] ?? 0)) / 1_000_000;
        echo '<div class="card" style="padding:14px 16px;margin-bottom:18px">'
            . '<strong>Uso agregado no período</strong>'
            . '<div class="sub" style="margin-top:6px;display:flex;gap:22px;flex-wrap:wrap">'
            . '<span>Turnos: <strong>' . number_format((int)$usage['turns'], 0, ',', '.') . '</strong></span>'
            . '<span>Conversas: <strong>' . number_format((int)$usage['conversations'], 0, ',', '.') . '</strong></span>'
            . '<span>Ferramentas: <strong>' . number_format((int)$usage['tool_calls'], 0, ',', '.') . '</strong></span>'
            . '<span>Tokens entrada: <strong>' . number_format((int)$usage['input_tokens'], 0, ',', '.') . '</strong></span>'
            . '<span>Cache: <strong>' . number_format((int)$usage['cache_tokens'], 0, ',', '.') . '</strong></span>'
            . '<span>Saída: <strong>' . number_format((int)$usage['output_tokens'], 0, ',', '.') . '</strong></span>'
            . '<span>Custo: <strong>US$ ' . number_format($cost, 2, ',', '.') . '</strong></span>'
            . '</div></div>';
    }

    // Lista de dispositivos
    echo '<div class="card" style="padding:6px 6px;margin-bottom:18px"><table><thead><tr>'
        . '<th>Computador</th><th>Versão</th><th>SO</th><th>Motor</th>'
        . '<th>Último contato</th><th>Sessões</th><th>Erros</th>'
        . '</tr></thead><tbody>';
    if (empty($devices)) {
        echo '<tr><td colspan="7" class="muted">Nenhum heartbeat recebido no período. '
            . 'Os clientes enviam ao abrir o app (pode levar alguns minutos após a atualização).</td></tr>';
    }
    foreach ($devices as $d) {
        $seen = !empty($d['last_seen_at']) ? strtotime((string)$d['last_seen_at']) : 0;
        $age = ($seen !== false && $seen > 0) ? ($now - $seen) : null;
        if ($age === null) {
            $seenLabel = '—';
            $dot = 'muted';
        } elseif ($age < 86400) {
            $seenLabel = 'hoje ' . date('H:i', $seen);
            $dot = 'active';
        } elseif ($age < 7 * 86400) {
            $seenLabel = date('d/m H:i', $seen);
            $dot = 'active';
        } else {
            $seenLabel = date('d/m/Y', $seen);
            $dot = 'suspended';
        }
        $isOutdated = $latestVersion !== '' && (string)($d['app_version'] ?? '') !== $latestVersion;
        $engine = trim((string)($d['engine'] ?? ''));
        if ($engine === '' && (string)($d['provider'] ?? '') !== '') {
            $engine = 'nativo · ' . (string)$d['provider'];
        }
        echo '<tr>'
            . '<td><span class="pill ' . $dot . '">●</span> <strong>' . e((string)($d['device_name'] ?: 'Sem nome')) . '</strong>'
            . (!empty($d['email']) ? '<div class="muted" style="font-size:11px">' . e((string)$d['email']) . '</div>' : '')
            . '</td>'
            . '<td><code>' . e((string)($d['app_version'] ?: '—')) . '</code>'
            . ($isOutdated ? ' <span class="pill suspended">antiga</span>' : '')
            . '</td>'
            . '<td class="muted">' . e(trim((string)$d['platform'] . '/' . (string)$d['arch'], '/')) . '</td>'
            . '<td class="muted">' . e($engine !== '' ? $engine : '—') . '</td>'
            . '<td class="muted">' . e($seenLabel) . '</td>'
            . '<td>' . (int)($d['total_sessions'] ?? 0) . '</td>'
            . '<td>' . (int)($d['events_count'] ?? 0) . '</td>'
            . '</tr>';
    }
    echo '</tbody></table></div>';

    // Erros mais frequentes
    echo '<div class="card" style="padding:14px 16px"><strong>Erros mais frequentes</strong>'
        . '<div class="sub" style="margin:2px 0 10px">Mensagens já anonimizadas (sem caminhos, e-mails ou tokens).</div>';
    if (empty($topEvents)) {
        echo '<div class="muted">Nenhum erro reportado no período.</div>';
    } else {
        echo '<table><thead><tr><th>Tipo</th><th>Mensagem</th><th>Ocorrências</th><th>PCs</th><th>Último</th></tr></thead><tbody>';
        foreach ($topEvents as $ev) {
            $last = !empty($ev['last_seen_at']) ? strtotime((string)$ev['last_seen_at']) : 0;
            echo '<tr>'
                . '<td><code>' . e((string)$ev['kind']) . '</code></td>'
                . '<td style="max-width:520px;word-break:break-word">' . e((string)$ev['message']) . '</td>'
                . '<td>' . number_format((int)$ev['total'], 0, ',', '.') . '</td>'
                . '<td>' . (int)$ev['devices'] . '</td>'
                . '<td class="muted">' . ($last ? e(date('d/m H:i', $last)) : '—') . '</td>'
                . '</tr>';
        }
        echo '</tbody></table>';
    }
    echo '</div>';

    echo '</div></body></html>';
}

function renderList(array $licenses, string $query, string $flash, array $groupMap = []): void
{
    renderHead('Licenças');
    renderTopbar();
    echo '<div class="wrap"><h1>Licenças</h1>'
        . '<div class="sub">Contas Google autorizadas a usar o aplicativo.</div>';

    if ($flash !== '') {
        echo '<div class="msg ok">' . e($flash) . '</div>';
    }

    echo '<div class="row" style="margin-bottom:16px">'
        . '<form method="get" action="/admin/licenses" class="row" style="gap:8px">'
        . '<input type="search" name="q" value="' . e($query) . '" placeholder="Buscar por e-mail, nome ou sub" style="max-width:320px">'
        . '<button class="btn secondary small" type="submit">Buscar</button>'
        . ($query !== '' ? '<a class="btn secondary small" href="/admin/licenses">Limpar</a>' : '')
        . '</form><span class="spacer"></span>'
        . '<a class="btn" href="/admin/licenses/new">Nova licença</a></div>';

    if (empty($licenses)) {
        echo '<div class="card empty">' . ($query !== '' ? 'Nenhuma licença encontrada.' : 'Nenhuma licença cadastrada ainda.') . '</div>';
        echo '</div></body></html>';
        return;
    }

    echo '<div class="card" style="padding:6px 6px"><table><thead><tr>'
        . '<th>E-mail</th><th>Código</th><th>Status</th><th>Plano</th><th>Grupos</th><th>Dispositivos</th><th>Expira</th><th>Último acesso</th><th></th>'
        . '</tr></thead><tbody>';

    foreach ($licenses as $license) {
        $status = (string)$license['status'];
        $expired = false;
        if (!empty($license['expires_at'])) {
            $ts = strtotime((string)$license['expires_at']);
            $expired = $ts !== false && $ts < time();
        }
        $pillClass = $expired ? 'expired' : ($status === 'suspended' ? 'suspended' : 'active');
        $pillLabel = $expired ? 'expirada' : ($status === 'suspended' ? 'suspensa' : 'ativa');

        $used = (int)($license['devices_used'] ?? 0);
        $maxDev = (int)($license['max_devices'] ?? 3);
        $devLabel = $maxDev > 0 ? ($used . ' / ' . $maxDev) : ($used . ' / ∞');
        $devClass = ($maxDev > 0 && $used >= $maxDev) ? 'suspended' : 'active';
        $lid = (int)$license['id'];
        $groups = $groupMap[$lid] ?? [];
        $groupHtml = '';
        if ($groups === []) {
            $groupHtml = '<span class="muted">—</span>';
        } else {
            foreach ($groups as $g) {
                $cls = ((int)$g['active'] === 1) ? 'active' : 'expired';
                $groupHtml .= '<span class="pill ' . $cls . '" style="margin:2px 3px 2px 0">' . e((string)$g['name']) . '</span>';
            }
        }

        echo '<tr>'
            . '<td><strong>' . e((string)$license['email']) . '</strong>'
            . (!empty($license['name']) ? '<div class="muted">' . e((string)$license['name']) . '</div>' : '')
            . (!empty($license['google_sub']) ? '<div class="muted">sub ' . e((string)$license['google_sub']) . '</div>' : '<div class="muted">sub não vinculado</div>')
            . '</td>'
            . '<td><code style="font-size:12px;background:#eef2f9;padding:3px 7px;border-radius:6px">' . e((string)($license['activation_code'] ?? '—')) . '</code></td>'
            . '<td><span class="pill ' . $pillClass . '">' . e($pillLabel) . '</span></td>'
            . '<td>' . e((string)($license['plan'] ?? 'default')) . '</td>'
            . '<td>' . $groupHtml . '</td>'
            . '<td><span class="pill ' . $devClass . '">' . e($devLabel) . '</span></td>'
            . '<td>' . (!empty($license['expires_at']) ? e(date('d/m/Y', (int)strtotime((string)$license['expires_at']))) : '<span class="muted">nunca</span>') . '</td>'
            . '<td class="muted">' . (!empty($license['last_seen_at']) ? e(date('d/m/Y H:i', (int)strtotime((string)$license['last_seen_at']))) : '—') . '</td>'
            . '<td><div class="row" style="gap:8px;justify-content:flex-end">'
            . '<a class="btn secondary small" href="/admin/licenses/' . (int)$license['id'] . '/edit">Editar</a>'
            . '<form class="inline" method="post" action="/admin/licenses/' . (int)$license['id'] . '/delete" '
            . 'onsubmit="return confirm(\'Excluir a licença de ' . e((string)$license['email']) . '?\');">'
            . '<input type="hidden" name="csrf" value="' . e((string)$_SESSION['csrf']) . '">'
            . '<button class="btn danger small" type="submit">Excluir</button></form>'
            . '</div></td>'
            . '</tr>';
    }

    echo '</tbody></table></div></div></body></html>';
}

function renderForm(?array $license, array $old, string $error = '', array $devices = [], array $allGroups = [], array $selectedGroupIds = []): void
{
    $isEdit = $license !== null;
    renderHead($isEdit ? 'Editar licença' : 'Nova licença');
    renderTopbar();

    $value = static function (string $key, string $default = '') use ($license, $old): string {
        if (array_key_exists($key, $old)) {
            return (string)$old[$key];
        }
        if ($license !== null && array_key_exists($key, $license) && $license[$key] !== null) {
            if ($key === 'expires_at') {
                $ts = strtotime((string)$license[$key]);
                return $ts !== false ? date('Y-m-d', $ts) : '';
            }
            return (string)$license[$key];
        }
        return $default;
    };

    $status = $value('status', 'active');
    $flash = $isEdit ? flashTake() : '';

    echo '<div class="wrap"><h1>' . ($isEdit ? 'Editar licença' : 'Nova licença') . '</h1>'
        . '<div class="sub">' . ($isEdit ? 'Alterações passam a valer na próxima verificação do aplicativo.' : 'Cadastre o e-mail da conta Google que poderá usar o aplicativo.') . '</div>';

    if ($flash !== '') {
        echo '<div class="msg ok">' . e($flash) . '</div>';
    }
    if ($error !== '') {
        echo '<div class="msg err">' . e($error) . '</div>';
    }

    $action = $isEdit ? '/admin/licenses/' . (int)$license['id'] : '/admin/licenses';

    echo '<div class="card" style="max-width:560px">'
        . '<form method="post" action="' . e($action) . '">'
        . '<input type="hidden" name="csrf" value="' . e((string)$_SESSION['csrf']) . '">'

        . '<label for="email">E-mail da conta Google *</label>'
        . '<input id="email" type="email" name="email" value="' . e($value('email')) . '" required>'

        . '<label for="name">Nome / referência</label>'
        . '<input id="name" type="text" name="name" value="' . e($value('name')) . '" placeholder="Ex.: Edson Luciano">'

        . '<label for="plan">Plano</label>'
        . '<input id="plan" type="text" name="plan" value="' . e($value('plan', 'free')) . '" placeholder="free">'
        . '<div class="muted" style="margin-top:6px">Tokens Stivetec: <code>free</code> (US$ 0,50), <code>essencial</code> (US$ 2,50), <code>pro</code> (US$ 5,00).</div>'

        . '<label for="max_devices">Limite de dispositivos</label>'
        . '<input id="max_devices" type="number" min="0" name="max_devices" value="' . e($value('max_devices', '3')) . '" required>'
        . '<div class="muted" style="margin-top:6px">Cada hardware distinto ocupa 1 vaga ao entrar (0 = ilimitado).</div>'

        . '<label for="status">Status</label>'
        . '<select id="status" name="status">'
        . '<option value="active"' . ($status === 'active' ? ' selected' : '') . '>Ativa</option>'
        . '<option value="suspended"' . ($status === 'suspended' ? ' selected' : '') . '>Suspensa</option>'
        . '</select>'

        . '<label for="expires_at">Expira em (opcional)</label>'
        . '<input id="expires_at" type="date" name="expires_at" value="' . e($value('expires_at')) . '">'
        . '<div class="muted" style="margin-top:6px">Deixe vazio para não expirar.</div>'

        . '<label for="note">Nota interna</label>'
        . '<textarea id="note" name="note" placeholder="Opcional">' . e($value('note')) . '</textarea>';

    if ($allGroups !== []) {
        echo '<label>Grupos de trabalho (pacotes de skills)</label>'
            . '<div style="display:flex;flex-wrap:wrap;gap:8px;padding:10px 12px;background:#f6f8fc;border:1px solid var(--line);border-radius:10px">';
        foreach ($allGroups as $g) {
            $gid = (int)$g['id'];
            $checked = in_array($gid, $selectedGroupIds, true) ? ' checked' : '';
            $inactiveNote = ((int)$g['active'] === 0) ? ' (inativo)' : '';
            echo '<label style="display:inline-flex;align-items:center;gap:6px;margin:0;font-weight:500;cursor:pointer">'
                . '<input type="checkbox" name="groups[]" value="' . $gid . '"' . $checked . ' style="width:auto;margin:0">'
                . '<span>' . e((string)$g['name']) . ' <code>' . e((string)$g['slug']) . '</code>' . e($inactiveNote) . '</span>'
                . '</label>';
        }
        echo '</div><div class="muted" style="margin-top:6px">O app desktop baixa automaticamente os pacotes de skills dos grupos selecionados.</div>';
    } else {
        echo '<div class="muted" style="margin-top:10px">Nenhum grupo cadastrado ainda — crie em <a href="/admin/skills">Grupos &amp; Skills</a>.</div>';
    }

    if ($isEdit && !empty($license['activation_code'])) {
        echo '<div style="margin-top:14px;padding:10px 12px;background:#f6f8fc;border:1px solid var(--line);border-radius:10px">'
            . '<div class="muted" style="margin-bottom:4px">Código de ativação (uso sem conta Google)</div>'
            . '<strong style="font-family:monospace;font-size:15px">' . e((string)$license['activation_code']) . '</strong>'
            . '</div>';
    }
    if ($isEdit && !empty($license['google_sub'])) {
        echo '<div class="muted" style="margin-top:14px">Google sub vinculado: ' . e((string)$license['google_sub']) . '</div>';
    }

    echo '<div class="row" style="margin-top:22px">'
        . '<button class="btn" type="submit">' . ($isEdit ? 'Salvar alterações' : 'Criar licença') . '</button>'
        . '<a class="btn secondary" href="/admin/licenses">Cancelar</a>'
        . '</div></form>';

    if ($isEdit) {
        echo '<form method="post" action="/admin/licenses/' . (int)$license['id'] . '/code/regenerate" style="margin-top:12px">'
            . '<input type="hidden" name="csrf" value="' . e((string)$_SESSION['csrf']) . '">'
            . '<button class="btn secondary small" type="submit">Gerar novo código de ativação</button>'
            . '</form>';
    }
    echo '</div>';

    if ($isEdit) {
        $used = count($devices);
        $maxDev = (int)($license['max_devices'] ?? 3);
        $capText = $maxDev > 0 ? ($used . ' de ' . $maxDev) : ($used . ' (ilimitado)');
        echo '<div class="card" style="margin-top:22px">'
            . '<div class="row" style="margin-bottom:12px">'
            . '<div><strong style="font-size:16px">Dispositivos vinculados (' . e($capText) . ')</strong>'
            . '<div class="muted">Remova um dispositivo antigo para liberar vaga para outra máquina.</div></div>'
            . '<span class="spacer"></span>';
        if ($used > 0) {
            echo '<form class="inline" method="post" action="/admin/licenses/' . (int)$license['id'] . '/devices/clear" '
                . 'onsubmit="return confirm(\'Remover todos os dispositivos vinculados?\');">'
                . '<input type="hidden" name="csrf" value="' . e((string)$_SESSION['csrf']) . '">'
                . '<button class="btn danger small" type="submit">Limpar todos</button></form>';
        }
        echo '</div>';

        if (empty($devices)) {
            echo '<div class="empty" style="padding:20px">Nenhum dispositivo registrado ainda.</div>';
        } else {
            echo '<table><thead><tr>'
                . '<th>Dispositivo</th><th>SO / Versão</th><th>ID de hardware</th><th>Primeiro acesso</th><th>Último acesso</th><th></th>'
                . '</tr></thead><tbody>';
            foreach ($devices as $dev) {
                $devName = trim((string)($dev['device_name'] ?? ''));
                $devId = (string)($dev['device_id'] ?? '');
                $shortId = strlen($devId) > 16 ? substr($devId, 0, 16) . '…' : $devId;
                $osVer = trim((string)($dev['os'] ?? '')) . (!empty($dev['app_version']) ? ' · v' . (string)$dev['app_version'] : '');
                echo '<tr>'
                    . '<td><strong>' . e($devName !== '' ? $devName : 'Dispositivo sem nome') . '</strong></td>'
                    . '<td class="muted">' . e($osVer !== '' ? $osVer : '—') . '</td>'
                    . '<td><code title="' . e($devId) . '">' . e($shortId) . '</code></td>'
                    . '<td class="muted">' . (!empty($dev['first_seen_at']) ? e(date('d/m/Y H:i', (int)strtotime((string)$dev['first_seen_at']))) : '—') . '</td>'
                    . '<td class="muted">' . (!empty($dev['last_seen_at']) ? e(date('d/m/Y H:i', (int)strtotime((string)$dev['last_seen_at']))) : '—') . '</td>'
                    . '<td style="text-align:right">'
                    . '<form class="inline" method="post" action="/admin/licenses/' . (int)$license['id'] . '/devices/' . (int)$dev['id'] . '/delete" '
                    . 'onsubmit="return confirm(\'Remover este dispositivo?\');">'
                    . '<input type="hidden" name="csrf" value="' . e((string)$_SESSION['csrf']) . '">'
                    . '<button class="btn danger small" type="submit">Remover</button></form>'
                    . '</td></tr>';
            }
            echo '</tbody></table>';
        }
        echo '</div>';
    }

    echo '</div></body></html>';
}

// ---------------------------------------------------------------- contas de tokens

/**
 * Painel do modo "Tokens Stivetec".
 *
 * Mostra, por conta: plano, consumo do mês em TOKENS (unidade exibida ao
 * usuário) e o percentual do limite de CUSTO já consumido. O valor em dólar
 * aparece aqui porque este é o painel interno — na UI do cliente nunca aparece.
 */
function renderAccounts(Db $db, array $config, int $days, string $flash): void
{
    require_once __DIR__ . '/License.php';
    require_once __DIR__ . '/OmniRouteClient.php';
    require_once __DIR__ . '/LlmAccount.php';

    $accounts = new \GeminiUpdates\LlmAccount($db, $config);
    $rows = $accounts->adminOverview();
    $totals = $db->llmUsageTotals($days);
    $gateway = new \GeminiUpdates\OmniRouteClient($config);
    $gatewayOk = $gateway->health();
    $combos = [];
    if ($gatewayOk) {
        try {
            $combos = $gateway->listCombos();
        } catch (\Throwable) {
            $combos = [];
        }
    }

    $active = 0;
    $suspended = 0;
    $overLimit = 0;
    $tokensMonth = 0;
    $costMonth = 0.0;
    $noKey = 0;
    foreach ($rows as $r) {
        if ($r['status'] === 'active') {
            $active++;
        } else {
            $suspended++;
        }
        if ($r['percent'] >= 100) {
            $overLimit++;
        }
        if (!$r['hasKey']) {
            $noKey++;
        }
        $tokensMonth += (int)$r['tokens'];
        $costMonth += (float)$r['costUsd'];
    }

    renderHead('Tokens');
    renderTopbar();

    echo '<div class="wrap"><h1>Tokens Stivetec</h1>'
        . '<div class="sub">Contas com chave própria no gateway de IA. '
        . 'O limite é aplicado sobre o <strong>custo</strong>; os tokens são a unidade exibida ao usuário.</div>';

    if ($flash !== '') {
        echo '<div class="msg ok">' . e($flash) . '</div>';
    }

    // Estado do gateway — sem ele, nenhuma chave nova pode ser emitida.
    echo '<div class="card" style="padding:12px 16px;margin:14px 0">'
        . '<strong>Gateway:</strong> '
        . ($gatewayOk
            ? '<span class="pill active">online</span>'
            : '<span class="pill">offline</span>')
        . ($combos !== []
            ? ' <span class="muted" style="margin-left:10px">combos: '
              . e(implode(', ', $combos)) . '</span>'
            : '')
        . '</div>';

    // Modelo padrão por plano — entregue ao cliente que usa Tokens Stivetec e
    // ainda não escolheu modelo. A escolha local do usuário tem prioridade.
    echo '<div class="card" style="padding:12px 16px;margin:0 0 18px">'
        . '<strong>Modelo padrão por plano</strong>'
        . '<div class="sub" style="margin-top:4px">Usado quando o cliente ainda não escolheu um modelo; '
        . 'a escolha do usuário no app sempre prevalece.</div>'
        . '<form method="post" action="/admin/accounts/plans">'
        . '<input type="hidden" name="csrf" value="' . e((string)$_SESSION['csrf']) . '">'
        . '<div class="row" style="gap:10px;flex-wrap:wrap;margin-top:10px">';
    foreach (['free', 'essencial', 'pro'] as $planSlug) {
        echo '<div style="flex:1;min-width:200px">'
            . '<label for="mdl_' . e($planSlug) . '">' . e($planSlug) . '</label>'
            . '<input id="mdl_' . e($planSlug) . '" type="text" name="model_' . e($planSlug) . '"'
            . ' value="' . e($accounts->defaultModelForPlan($planSlug)) . '" maxlength="120"'
            . ' placeholder="ex.: deepseek/deepseek-flash">'
            . '</div>';
    }
    echo '</div>'
        . '<div class="row" style="margin-top:12px">'
        . '<button class="btn" type="submit">Salvar</button>'
        . '</div></form></div>';

    // Cartões
    echo '<div class="row" style="gap:12px;flex-wrap:wrap;margin-bottom:18px">';
    $cards = [
        ['Contas ativas', (string)$active],
        ['Suspensas', (string)$suspended],
        ['No limite', (string)$overLimit],
        ['Sem chave', (string)$noKey],
        ['Tokens no mês', number_format($tokensMonth, 0, ',', '.')],
        ['Custo no mês', 'US$ ' . number_format($costMonth, 2, ',', '.')],
    ];
    foreach ($cards as [$label, $value]) {
        echo '<div class="card" style="min-width:140px;padding:14px 16px">'
            . '<div class="muted" style="font-size:12px">' . e($label) . '</div>'
            . '<div style="font-size:22px;font-weight:600">' . e($value) . '</div></div>';
    }
    echo '</div>';

    // Janelas
    echo '<div class="row" style="margin:0 0 14px;gap:8px">'
        . '<a class="btn secondary small" href="/admin/accounts?days=7">7 dias</a>'
        . '<a class="btn secondary small" href="/admin/accounts?days=30">30 dias</a>'
        . '<a class="btn secondary small" href="/admin/accounts?days=90">90 dias</a>'
        . '<span class="spacer"></span>'
        . '<a class="btn secondary small" href="/api/llm/summary?days=' . (int)$days . '" target="_blank">JSON</a>'
        . '</div>';

    // Tabela de contas
    echo '<div class="card" style="padding:6px 6px;margin-bottom:18px"><table><thead><tr>'
        . '<th>Conta</th><th>Plano</th><th>Status</th>'
        . '<th>Tokens (mês)</th><th>Limite consumido</th><th>Custo (mês)</th><th>Ações</th>'
        . '</tr></thead><tbody>';

    if (empty($rows)) {
        echo '<tr><td colspan="7" class="muted">Nenhuma conta provisionada ainda. '
            . 'A conta é criada no primeiro pedido de credencial feito pelo app.</td></tr>';
    }

    foreach ($rows as $r) {
        $pct = (int)$r['percent'];
        $barColor = $pct >= 100 ? '#d93025' : ($pct >= 80 ? '#f9ab00' : '#1a73e8');
        $statusPill = $r['status'] === 'active'
            ? '<span class="pill active">ativa</span>'
            : '<span class="pill">suspensa</span>';

        echo '<tr>'
            . '<td>' . e($r['email']) . ($r['hasKey'] ? '' : ' <span class="muted">(sem chave)</span>') . '</td>'
            . '<td><code>' . e($r['plan']) . '</code></td>'
            . '<td>' . $statusPill . '</td>'
            . '<td>' . number_format((int)$r['tokens'], 0, ',', '.') . '</td>'
            . '<td style="min-width:160px">'
              . '<div style="background:#e8eefc;border-radius:6px;height:8px;width:100%;margin-bottom:4px">'
              . '<div style="background:' . $barColor . ';border-radius:6px;height:8px;width:'
              . max(0, min(100, $pct)) . '%"></div></div>'
              . '<span class="muted" style="font-size:12px">' . $pct . '% de US$ '
              . number_format((float)$r['limitUsd'], 2, ',', '.') . '</span>'
            . '</td>'
            . '<td>US$ ' . number_format((float)$r['costUsd'], 2, ',', '.') . '</td>'
            . '<td><div class="row" style="gap:6px;flex-wrap:wrap">';

        // Troca de plano / status
        echo '<form class="inline" method="post" action="/admin/accounts/' . (int)$r['id'] . '/plan">'
            . '<input type="hidden" name="csrf" value="' . e((string)$_SESSION['csrf']) . '">'
            . '<select name="plan" style="padding:4px 6px">';
        foreach (['free', 'essencial', 'pro'] as $p) {
            $sel = ($r['plan'] === $p) ? ' selected' : '';
            echo '<option value="' . e($p) . '"' . $sel . '>' . e($p) . '</option>';
        }
        echo '</select>'
            . '<select name="status" style="padding:4px 6px;margin-left:4px">';
        foreach (['active' => 'ativa', 'suspended' => 'suspensa'] as $val => $label) {
            $sel = ($r['status'] === $val) ? ' selected' : '';
            echo '<option value="' . e($val) . '"' . $sel . '>' . e($label) . '</option>';
        }
        echo '</select>'
            . '<button class="btn secondary small" type="submit" style="margin-left:4px">Aplicar</button>'
            . '</form>';

        // Sincronização de consumo
        echo '<form class="inline" method="post" action="/admin/accounts/' . (int)$r['id'] . '/sync">'
            . '<input type="hidden" name="csrf" value="' . e((string)$_SESSION['csrf']) . '">'
            . '<button class="btn secondary small" type="submit">Sincronizar</button>'
            . '</form>';

        echo '</div></td></tr>';
    }

    echo '</tbody></table></div>';

    // Nota sobre a origem dos números
    echo '<div class="card" style="padding:12px 16px">'
        . '<strong>Origem dos números</strong>'
        . '<div class="sub" style="margin-top:6px;line-height:1.5">'
        . 'O <strong>custo</strong> vem do gateway (é o que ele cobra de fato). '
        . 'Os <strong>tokens</strong> vêm do próprio aplicativo, que os mede no tokenmeter: '
        . 'o gateway não expõe tokens por chave.'
        . '</div></div>';

    echo '</div></body></html>';
}

/**
 * Painel de Grupos de Usuário e Pacotes de Skills.
 */
function renderSkillsAdmin(Db $db, string $dataDir, string $flash, int $editGroupId = 0, int $editPackId = 0): void
{
    $groups = $db->listUserGroups(false);
    $packs = $db->listSkillPacks(false);
    $packGroupMap = $db->getPackGroupMap();

    $editingGroup = $editGroupId > 0 ? $db->getUserGroup($editGroupId) : null;
    $editingPack = $editPackId > 0 ? $db->getSkillPack($editPackId) : null;
    $editingPackLinks = [];
    if ($editingPack !== null) {
        foreach ($packGroupMap[(int)$editingPack['id']] ?? [] as $link) {
            $editingPackLinks[(int)$link['group_id']] = (int)$link['required'];
        }
    }

    renderHead('Grupos & Skills');
    renderTopbar();

    echo '<div class="wrap"><h1>Grupos de Usuário &amp; Pacotes de Skills</h1>'
        . '<div class="sub">Crie perfis de trabalho (ex.: <code>pm</code>, <code>juridico</code>, <code>financeiro</code>) e suba pacotes <code>.zip</code> com as skills que o app desktop sincroniza automaticamente.</div>';

    if ($flash !== '') {
        $isErr = str_starts_with($flash, 'Erro') || str_starts_with($flash, 'Falha') || str_starts_with($flash, 'Já existe') || str_starts_with($flash, 'Informe') || str_starts_with($flash, 'Envie');
        echo '<div class="msg ' . ($isErr ? 'err' : 'ok') . '">' . e($flash) . '</div>';
    }

    echo '<div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(320px,1fr));gap:18px;margin-bottom:22px">';

    // Card: Criar/editar grupo
    echo '<div class="card"><strong>' . ($editingGroup ? 'Editar grupo' : 'Novo grupo de usuário') . '</strong>'
        . '<form method="post" action="/admin/skills/groups">'
        . '<input type="hidden" name="csrf" value="' . e((string)$_SESSION['csrf']) . '">'
        . ($editingGroup ? '<input type="hidden" name="id" value="' . (int)$editingGroup['id'] . '">' : '')
        . '<label for="g_slug">Slug (identificador)</label>'
        . '<input id="g_slug" type="text" name="slug" value="' . e((string)($editingGroup['slug'] ?? '')) . '" placeholder="ex.: pm, juridico, financeiro" required>'
        . '<label for="g_name">Nome exibido</label>'
        . '<input id="g_name" type="text" name="name" value="' . e((string)($editingGroup['name'] ?? '')) . '" placeholder="Ex.: Gestão de Produto (PM)" required>'
        . '<label for="g_desc">Descrição</label>'
        . '<input id="g_desc" type="text" name="description" value="' . e((string)($editingGroup['description'] ?? '')) . '" placeholder="Opcional">'
        . '<label style="display:flex;align-items:center;gap:8px;font-weight:500;margin-top:12px">'
        . '<input type="checkbox" name="active" value="1"' . (($editingGroup === null || (int)$editingGroup['active'] === 1) ? ' checked' : '') . ' style="width:auto;margin:0"> Grupo ativo</label>'
        . '<div class="row" style="margin-top:14px">'
        . '<button class="btn" type="submit">' . ($editingGroup ? 'Salvar grupo' : 'Criar grupo') . '</button>'
        . ($editingGroup ? '<a class="btn secondary" href="/admin/skills">Cancelar</a>' : '')
        . '</div></form></div>';

    // Card: Criar/atualizar pacote de skills
    echo '<div class="card"><strong>' . ($editingPack ? 'Editar pacote: ' . e((string)$editingPack['name']) : 'Novo pacote de skills (.zip)') . '</strong>'
        . '<form method="post" action="/admin/skills/packs" enctype="multipart/form-data">'
        . '<input type="hidden" name="csrf" value="' . e((string)$_SESSION['csrf']) . '">'
        . ($editingPack ? '<input type="hidden" name="id" value="' . (int)$editingPack['id'] . '">' : '')
        . '<label for="p_slug">Slug do pacote</label>'
        . '<input id="p_slug" type="text" name="slug" value="' . e((string)($editingPack['slug'] ?? '')) . '" placeholder="ex.: pm-core"' . ($editingPack ? ' readonly style="background:#f6f8fc"' : ' required') . '>'
        . '<label for="p_name">Nome do pacote</label>'
        . '<input id="p_name" type="text" name="name" value="' . e((string)($editingPack['name'] ?? '')) . '" placeholder="Ex.: PM Essencial" required>'
        . '<div class="row" style="gap:10px">'
        . '<div style="flex:1;min-width:120px"><label for="p_ver">Versão</label>'
        . '<input id="p_ver" type="text" name="version" value="' . e((string)($editingPack['version'] ?? '1.0.0')) . '" required></div>'
        . '<div style="flex:1;min-width:120px"><label for="p_plan">Plano mínimo</label>'
        . '<select id="p_plan" name="min_plan">';
    $curPlan = (string)($editingPack['min_plan'] ?? 'free');
    foreach (['free' => 'Grátis (free)', 'essencial' => 'Essencial (R$ 29)', 'pro' => 'Pro (R$ 49)'] as $pv => $pl) {
        echo '<option value="' . e($pv) . '"' . ($curPlan === $pv ? ' selected' : '') . '>' . e($pl) . '</option>';
    }
    echo '</select></div></div>'
        . '<label for="p_desc">Descrição</label>'
        . '<input id="p_desc" type="text" name="description" value="' . e((string)($editingPack['description'] ?? '')) . '" placeholder="Opcional">'
        . '<label for="p_zip">Arquivo .zip' . ($editingPack ? ' (opcional ao editar)' : ' *') . '</label>'
        . '<input id="p_zip" type="file" name="archive" accept=".zip"' . ($editingPack ? '' : ' required') . '>'
        . '<div class="muted" style="margin-top:4px">Estrutura dentro do .zip: <code>minha-skill/SKILL.md</code> (pode conter várias pastas de skills).</div>';

    if ($groups !== []) {
        echo '<label>Grupos que recebem este pacote</label>'
            . '<div style="display:flex;flex-direction:column;gap:6px;padding:10px 12px;background:#f6f8fc;border:1px solid var(--line);border-radius:10px">';
        foreach ($groups as $g) {
            $gid = (int)$g['id'];
            $linked = array_key_exists($gid, $editingPackLinks);
            $req = $linked ? ($editingPackLinks[$gid] === 1) : true;
            echo '<div class="row" style="justify-content:space-between;gap:8px">'
                . '<label style="display:inline-flex;align-items:center;gap:6px;margin:0;font-weight:500">'
                . '<input type="checkbox" name="pack_groups[]" value="' . $gid . '"' . ($linked ? ' checked' : '') . ' style="width:auto;margin:0"> '
                . e((string)$g['name']) . ' <code>' . e((string)$g['slug']) . '</code></label>'
                . '<label style="display:inline-flex;align-items:center;gap:4px;margin:0;font-weight:400;font-size:12px;color:var(--muted)">'
                . '<input type="checkbox" name="pack_required[]" value="' . $gid . '"' . ($req ? ' checked' : '') . ' style="width:auto;margin:0"> obrigatório</label>'
                . '</div>';
        }
        echo '</div>';
    }

    echo '<label style="display:flex;align-items:center;gap:8px;font-weight:500;margin-top:12px">'
        . '<input type="checkbox" name="active" value="1"' . (($editingPack === null || (int)$editingPack['active'] === 1) ? ' checked' : '') . ' style="width:auto;margin:0"> Pacote ativo</label>'
        . '<div class="row" style="margin-top:14px">'
        . '<button class="btn" type="submit">' . ($editingPack ? 'Salvar pacote' : 'Publicar pacote') . '</button>'
        . ($editingPack ? '<a class="btn secondary" href="/admin/skills">Cancelar</a>' : '')
        . '</div></form></div>';

    echo '</div>';

    // Lista de Grupos
    echo '<div class="card" style="padding:6px 6px;margin-bottom:20px"><div style="padding:12px 12px 4px"><strong>Grupos cadastrados (' . count($groups) . ')</strong></div>';
    if ($groups === []) {
        echo '<div class="empty">Nenhum grupo criado ainda.</div>';
    } else {
        echo '<table><thead><tr><th>Grupo</th><th>Descrição</th><th>Licenças</th><th>Pacotes</th><th>Status</th><th></th></tr></thead><tbody>';
        foreach ($groups as $g) {
            $gid = (int)$g['id'];
            $pill = ((int)$g['active'] === 1) ? '<span class="pill active">ativo</span>' : '<span class="pill suspended">inativo</span>';
            echo '<tr>'
                . '<td><strong>' . e((string)$g['name']) . '</strong><div><code>' . e((string)$g['slug']) . '</code></div></td>'
                . '<td class="muted">' . e((string)($g['description'] ?: '—')) . '</td>'
                . '<td>' . (int)$g['licenses_count'] . '</td>'
                . '<td>' . (int)$g['packs_count'] . '</td>'
                . '<td>' . $pill . '</td>'
                . '<td><div class="row" style="gap:6px;justify-content:flex-end">'
                . '<a class="btn secondary small" href="/admin/skills?edit_group=' . $gid . '">Editar</a>'
                . '<form class="inline" method="post" action="/admin/skills/groups/' . $gid . '/delete" onsubmit="return confirm(\'Excluir grupo ' . e((string)$g['name']) . '?\');">'
                . '<input type="hidden" name="csrf" value="' . e((string)$_SESSION['csrf']) . '">'
                . '<button class="btn danger small" type="submit">Excluir</button></form></div></td>'
                . '</tr>';
        }
        echo '</tbody></table>';
    }
    echo '</div>';

    // Lista de Pacotes
    echo '<div class="card" style="padding:6px 6px"><div style="padding:12px 12px 4px"><strong>Pacotes de Skills (' . count($packs) . ')</strong></div>';
    if ($packs === []) {
        echo '<div class="empty">Nenhum pacote publicado ainda.</div>';
    } else {
        echo '<table><thead><tr><th>Pacote</th><th>Skills no .zip</th><th>Plano mínimo</th><th>Grupos</th><th>Status</th><th></th></tr></thead><tbody>';
        foreach ($packs as $p) {
            $pid = (int)$p['id'];
            $skills = json_decode((string)($p['skills_manifest_json'] ?? '[]'), true);
            $skillLabels = [];
            if (is_array($skills)) {
                foreach ($skills as $sk) {
                    $skillLabels[] = '<code>' . e((string)($sk['slug'] ?? '')) . '</code>';
                }
            }
            $links = $packGroupMap[$pid] ?? [];
            $groupLabels = [];
            foreach ($links as $lk) {
                $tag = $lk['required'] ? '' : ' (opc.)';
                $groupLabels[] = '<span class="pill active" style="margin:2px 3px 2px 0">' . e((string)$lk['slug']) . e($tag) . '</span>';
            }
            $pill = ((int)$p['active'] === 1) ? '<span class="pill active">ativo</span>' : '<span class="pill suspended">inativo</span>';
            echo '<tr>'
                . '<td><strong>' . e((string)$p['name']) . '</strong> <code>v' . e((string)$p['version']) . '</code>'
                . '<div class="muted"><code>' . e((string)$p['slug']) . '</code> · ' . number_format(((int)$p['size']) / 1024, 1, ',', '.') . ' KB</div>'
                . '</td>'
                . '<td>' . ($skillLabels !== [] ? implode(' ', $skillLabels) : '<span class="muted">—</span>') . '</td>'
                . '<td><code>' . e((string)$p['min_plan']) . '</code></td>'
                . '<td>' . ($groupLabels !== [] ? implode('', $groupLabels) : '<span class="muted">nenhum</span>') . '</td>'
                . '<td>' . $pill . '</td>'
                . '<td><div class="row" style="gap:6px;justify-content:flex-end">'
                . '<a class="btn secondary small" href="/admin/skills?edit_pack=' . $pid . '">Editar</a>'
                . '<form class="inline" method="post" action="/admin/skills/packs/' . $pid . '/delete" onsubmit="return confirm(\'Excluir pacote ' . e((string)$p['name']) . '?\');">'
                . '<input type="hidden" name="csrf" value="' . e((string)$_SESSION['csrf']) . '">'
                . '<button class="btn danger small" type="submit">Excluir</button></form></div></td>'
                . '</tr>';
        }
        echo '</tbody></table>';
    }
    echo '</div></div></body></html>';
}

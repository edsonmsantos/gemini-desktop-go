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
    renderList($licenses, $q, flashTake());
    exit;
}

// GET /admin/licenses/new — formulário de criação
if ($method === 'GET' && $path === '/admin/licenses/new') {
    requireLogin();
    renderForm(null, []);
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

    if (!filter_var($email, FILTER_VALIDATE_EMAIL)) {
        renderForm(null, ['email' => $email, 'name' => $name, 'note' => $note, 'status' => $status, 'plan' => $plan, 'max_devices' => (string)$maxDevices, 'expires_at' => (string)($_POST['expires_at'] ?? '')], 'Informe um e-mail válido.');
        exit;
    }

    if ($db->findLicense($email) !== null) {
        renderForm(null, ['email' => $email, 'name' => $name, 'note' => $note, 'status' => $status, 'plan' => $plan, 'max_devices' => (string)$maxDevices, 'expires_at' => (string)($_POST['expires_at'] ?? '')], 'Já existe uma licença para este e-mail.');
        exit;
    }

    $db->createLicense($email, $name, $note, $status, $plan !== '' ? $plan : 'default', $expiresAt, $maxDevices);
    flashSet('Licença criada com sucesso.');
    adminRedirect('/admin/licenses');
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
        renderForm($license, [], '', $devices);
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

        if (!filter_var($email, FILTER_VALIDATE_EMAIL)) {
            $devices = $db->listLicenseDevices($id);
            renderForm($license, ['email' => $email, 'name' => $name, 'note' => $note, 'status' => $status, 'plan' => $plan, 'max_devices' => (string)$maxDevices, 'expires_at' => (string)($_POST['expires_at'] ?? '')], 'Informe um e-mail válido.', $devices);
            exit;
        }

        $existing = $db->findLicense($email);
        if ($existing !== null && (int)$existing['id'] !== $id) {
            $devices = $db->listLicenseDevices($id);
            renderForm($license, ['email' => $email, 'name' => $name, 'note' => $note, 'status' => $status, 'plan' => $plan, 'max_devices' => (string)$maxDevices, 'expires_at' => (string)($_POST['expires_at'] ?? '')], 'Já existe outra licença com este e-mail.', $devices);
            exit;
        }

        $db->updateLicense($id, $email, $name, $note, $status, $plan !== '' ? $plan : 'default', $expiresAt, $maxDevices);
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
        . '<form class="inline" method="post" action="/admin/logout">'
        . '<input type="hidden" name="csrf" value="' . e((string)$_SESSION['csrf']) . '">'
        . '<button class="btn secondary small" type="submit">Sair</button></form></div>';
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

function renderList(array $licenses, string $query, string $flash): void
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
        . '<th>E-mail</th><th>Status</th><th>Plano</th><th>Dispositivos</th><th>Expira</th><th>Último acesso</th><th></th>'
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

        echo '<tr>'
            . '<td><strong>' . e((string)$license['email']) . '</strong>'
            . (!empty($license['name']) ? '<div class="muted">' . e((string)$license['name']) . '</div>' : '')
            . (!empty($license['google_sub']) ? '<div class="muted">sub ' . e((string)$license['google_sub']) . '</div>' : '<div class="muted">sub não vinculado</div>')
            . '</td>'
            . '<td><span class="pill ' . $pillClass . '">' . e($pillLabel) . '</span></td>'
            . '<td>' . e((string)($license['plan'] ?? 'default')) . '</td>'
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

function renderForm(?array $license, array $old, string $error = '', array $devices = []): void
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
        . '<input id="plan" type="text" name="plan" value="' . e($value('plan', 'default')) . '" placeholder="default">'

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

    if ($isEdit && !empty($license['google_sub'])) {
        echo '<div class="muted" style="margin-top:14px">Google sub vinculado: ' . e((string)$license['google_sub']) . '</div>';
    }

    echo '<div class="row" style="margin-top:22px">'
        . '<button class="btn" type="submit">' . ($isEdit ? 'Salvar alterações' : 'Criar licença') . '</button>'
        . '<a class="btn secondary" href="/admin/licenses">Cancelar</a>'
        . '</div></form></div>';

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

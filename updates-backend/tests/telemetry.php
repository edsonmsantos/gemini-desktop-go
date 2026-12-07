<?php
// Teste unitário da anonimização e do pipeline de telemetria (sem HTTP).
declare(strict_types=1);

require_once __DIR__ . '/../src/Db.php';
require_once __DIR__ . '/../src/LicenseException.php';
require_once __DIR__ . '/../src/License.php';
require_once __DIR__ . '/../src/TelemetrySanitizer.php';
require_once __DIR__ . '/../src/Telemetry.php';

use GeminiUpdates\Db;
use GeminiUpdates\Telemetry;
use GeminiUpdates\TelemetrySanitizer;

$fail = 0;
function check(string $label, bool $cond, string $extra = ''): void
{
    global $fail;
    if ($cond) {
        echo "ok: $label\n";
    } else {
        $fail++;
        echo "FALHOU: $label" . ($extra !== '' ? " ($extra)" : '') . "\n";
    }
}

// --- Sanitização -----------------------------------------------------------
$home = TelemetrySanitizer::sanitize('erro ao ler /home/edson/Documentos/projeto/src/main.go: permission denied');
check('remove caminho /home', !str_contains($home, 'edson') && !str_contains($home, 'Documentos'), $home);
check('mantém mensagem útil', str_contains($home, 'permission denied'), $home);

$mail = TelemetrySanitizer::sanitize('login falhou para edsonlucianoms@gmail.com');
check('mascara e-mail', !str_contains($mail, 'edsonlucianoms') && str_contains($mail, '[EMAIL]'), $mail);

$key = TelemetrySanitizer::sanitize('request com Authorization: Bearer sk-abc123def456ghi789 e AIzaSyD1234567890abcdefghijklmnop');
check('mascara tokens', !str_contains($key, 'sk-abc123') && !str_contains($key, 'AIzaSy'), $key);

$win = TelemetrySanitizer::sanitize('C:\\Users\\edson\\AppData\\Local\\Gemini falhou');
check('mascara caminho Windows', !str_contains($win, 'edson'), $win);

$long = TelemetrySanitizer::sanitize(str_repeat('x', 900));
check('limita tamanho', mb_strlen($long) <= TelemetrySanitizer::MAX_LEN + 1, (string)mb_strlen($long));

$fp1 = TelemetrySanitizer::fingerprint('agent_error', 'falhou apos 1234 ms em /home/a/x.go');
$fp2 = TelemetrySanitizer::fingerprint('agent_error', 'falhou apos 9876 ms em /home/b/y.go');
check('fingerprint agrupa variações', $fp1 === $fp2, "$fp1 vs $fp2");
$fp3 = TelemetrySanitizer::fingerprint('llm_error', 'outra coisa');
check('fingerprint separa kinds', $fp1 !== $fp3);

check('kind whitelist', TelemetrySanitizer::kind('HACK') === 'other' && TelemetrySanitizer::kind('llm_error') === 'llm_error');

// --- Pipeline com banco real ----------------------------------------------
$tmp = sys_get_temp_dir() . '/gmd-tel-' . getmypid();
@mkdir($tmp, 0700, true);
$db = new Db($tmp . '/t.db');
$tel = new Telemetry($db, ['min_supported_version' => '0.5.14']);

$r1 = $tel->heartbeat([
    'deviceId' => 'device-test-0001',
    'deviceName' => 'pc-escritorio',
    'email' => 'edsonlucianoms@gmail.com',
    'platform' => 'linux',
    'arch' => 'amd64',
    'appVersion' => '0.5.14',
    'engine' => 'native',
    'provider' => 'deepseek',
    'usage' => ['turns' => 3, 'input_tokens' => 1000, 'cache_tokens' => 900, 'output_tokens' => 50, 'tool_calls' => 2],
]);
check('heartbeat aceito', ($r1['ok'] ?? false) === true && ($r1['firstSeen'] ?? false) === true, json_encode($r1));

$r2 = $tel->heartbeat(['deviceId' => 'device-test-0001', 'appVersion' => '0.5.15']);
check('heartbeat atualiza versão', ($r2['firstSeen'] ?? true) === false, json_encode($r2));

$dev = $db->listTelemetryDevices(30);
check('dispositivo listado', count($dev) === 1 && $dev[0]['app_version'] === '0.5.15', json_encode($dev[0] ?? []));
check('sessões contadas', (int)$dev[0]['total_sessions'] === 2, (string)$dev[0]['total_sessions']);
check('vínculo com licença ausente não quebra', $dev[0]['license_id'] === null);

$tel->event(['deviceId' => 'device-test-0001', 'kind' => 'llm_error', 'message' => 'HTTP 400: modelo invalido em /home/edson/x', 'appVersion' => '0.5.15']);
$tel->event(['deviceId' => 'device-test-0001', 'kind' => 'llm_error', 'message' => 'HTTP 400: modelo invalido em /home/edson/x', 'appVersion' => '0.5.15']);
$top = $db->telemetryTopEvents(30, 10);
check('evento agregado', count($top) === 1 && (int)$top[0]['total'] === 2, json_encode($top));

$stored = (string)$top[0]['message'];
check('evento persistido anonimizado', !str_contains($stored, 'edson') && !str_contains($stored, '/home'), $stored);

$sum = $tel->summary(30);
check('summary traz adoção', isset($sum['adoption'][0]['version']), json_encode($sum['adoption'] ?? []));
check('summary traz uso', (int)($sum['usage']['turns'] ?? 0) === 3, json_encode($sum['usage'] ?? []));

// deviceId inválido é rejeitado
$threw = false;
try {
    $tel->heartbeat(['deviceId' => 'ab']);
} catch (GeminiUpdates\LicenseException $e) {
    $threw = true;
}
check('deviceId curto rejeitado', $threw);

// event vazio rejeitado
$threw = false;
try {
    $tel->event(['deviceId' => 'device-test-0001', 'kind' => 'crash', 'message' => '   ']);
} catch (GeminiUpdates\LicenseException $e) {
    $threw = true;
}
check('evento vazio rejeitado', $threw);

@unlink($tmp . '/t.db');
@unlink($tmp . '/t.db-wal');
@unlink($tmp . '/t.db-shm');
@rmdir($tmp);

echo $fail === 0 ? "\nTELEMETRIA OK\n" : "\n$fail FALHA(S)\n";
exit($fail === 0 ? 0 : 1);

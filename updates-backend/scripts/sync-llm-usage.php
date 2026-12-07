<?php
declare(strict_types=1);

/**
 * Sincroniza o consumo das contas do modo "Tokens Stivetec".
 *
 * Executado por timer systemd a cada 15 minutos. Lê o custo do gateway por
 * chave e grava em llm_usage_cache. Os tokens NÃO vêm daqui: são reportados
 * pelo cliente (o gateway não os expõe por chave).
 *
 * Uso: php scripts/sync-llm-usage.php [--quiet]
 */

$quiet = in_array('--quiet', $argv ?? [], true);

$baseDir = dirname(__DIR__);
require_once $baseDir . '/src/Db.php';
require_once $baseDir . '/src/LicenseException.php';
require_once $baseDir . '/src/OmniRouteClient.php';
require_once $baseDir . '/src/LlmAccount.php';

use GeminiUpdates\Db;
use GeminiUpdates\LlmAccount;

$configFile = $baseDir . '/config.php';
if (!is_file($configFile)) {
    fwrite(STDERR, "config.php não encontrado em $baseDir\n");
    exit(1);
}
$config = require $configFile;

try {
    $db = new Db($config['db_path'] ?? ($baseDir . '/data/updates.db'));
} catch (Throwable $e) {
    fwrite(STDERR, 'falha ao abrir o banco: ' . $e->getMessage() . "\n");
    exit(1);
}

$accounts = new LlmAccount($db, $config);

try {
    $result = $accounts->refreshAllUsage();
} catch (Throwable $e) {
    fwrite(STDERR, 'falha na sincronização: ' . $e->getMessage() . "\n");
    exit(1);
}

if (!$quiet) {
    printf(
        "[%s] contas sincronizadas: %d | falhas: %d\n",
        gmdate('Y-m-d H:i:s'),
        (int)$result['updated'],
        (int)$result['failed']
    );
}

// Falha parcial não deve ser silenciosa num timer: sai com código != 0 para o
// systemd registrar no journal, mas só quando nada foi sincronizado.
if ((int)$result['updated'] === 0 && (int)$result['failed'] > 0) {
    exit(1);
}
exit(0);

<?php
declare(strict_types=1);

// Teste unitário do modo Tokens Stivetec, sem HTTP e sem gateway real.
// Executa: php tests/llm_account.php

require_once __DIR__ . '/../src/Db.php';
require_once __DIR__ . '/../src/LicenseException.php';
require_once __DIR__ . '/../src/OmniRouteClient.php';
require_once __DIR__ . '/../src/LlmAccount.php';

use GeminiUpdates\Db;
use GeminiUpdates\LicenseException;
use GeminiUpdates\LlmAccount;
use GeminiUpdates\OmniRouteClient;
use GeminiUpdates\OmniRouteGateway;

$fails = 0;
$checks = 0;

function check(string $label, bool $ok, string $detail = ''): void
{
    global $fails, $checks;
    $checks++;
    if (!$ok) {
        $fails++;
        echo "  FAIL  $label" . ($detail !== '' ? "  ($detail)" : '') . "\n";
    } else {
        echo "  ok    $label\n";
    }
}

/** Gateway falso: registra as chamadas e responde como o real. */
final class FakeGateway implements \GeminiUpdates\OmniRouteGateway
{
    public array $calls = [];
    public array $limits = [];
    public int $seq = 0;
    /** Resposta de keyUsage; cada teste pode trocar por um cenário próprio. */
    public array $usage = [
        'limits' => [],
        'counters' => [
            'monthlyAmountUsd' => 0.012, 'inputTokens' => 1200,
            'outputTokens' => 300, 'cacheReadTokens' => 400, 'requests' => 7,
        ],
    ];

    public function __construct()
    {
        // não chama parent: sem HTTP
    }

    public function isConfigured(): bool
    {
        return true;
    }

    public function createKey(string $name, array $limits = []): array
    {
        $this->seq++;
        $id = 'key-' . $this->seq;
        $this->calls[] = ['createKey', $name];
        return ['id' => $id, 'key' => 'sk-fake-' . $this->seq, 'name' => $name];
    }

    public function deleteKey(string $keyId): void
    {
        $this->calls[] = ['deleteKey', $keyId];
    }

    public function applyMonthlyCostLimit(string $keyId, float $monthlyUsd): void
    {
        $this->limits[$keyId] = $monthlyUsd;
        $this->calls[] = ['applyLimit', $keyId, $monthlyUsd];
    }

    public function keyUsage(string $keyId): array
    {
        return $this->usage;
    }

    public function listCombos(): array
    {
        return ['stv/eco', 'stv/pro'];
    }

    public function health(): bool
    {
        return true;
    }
}

$tmp = sys_get_temp_dir() . '/llm-test-' . bin2hex(random_bytes(4));
mkdir($tmp, 0700, true);
$db = new Db($tmp . '/test.db');

// Licença de teste
$licenseId = $db->createLicense(
    'teste@exemplo.com', 'Teste', '', 'active', 'pro', null, 3, 'GMD-TEST-TEST-TEST'
);
check('licença criada', $licenseId > 0, (string)$licenseId);

$gateway = new FakeGateway();
$config = [
    'data_dir' => $tmp,
    'llm_enabled' => true,
    'llm_public_base_url' => 'https://llm.exemplo.com/v1',
    'llm_plan_cost_limit_free' => 0.50,
    'llm_plan_cost_limit_essencial' => 2.50,
    'llm_plan_cost_limit_pro' => 5.0,
    'llm_combo_free' => 'stv/eco',
    'llm_combo_essencial' => 'stv/eco',
    'llm_combo_pro' => 'stv/pro',
    'llm_default_model_free' => 'deepseek/deepseek-flash',
    'llm_default_model_essencial' => 'deepseek/deepseek-flash',
    'llm_default_model_pro' => 'deepseek/deepseek-v4-pro',
];
$accounts = new LlmAccount($db, $config, $gateway);

// 1. Provisionamento
$p1 = $accounts->provision($licenseId, 'pro');
check('provisiona conta', $p1['accountId'] > 0);
check('cria chave no gateway', count(array_filter($gateway->calls, fn($c) => $c[0] === 'createKey')) === 1);

// 2. Idempotência: segundo provision não cria outra chave
$p2 = $accounts->provision($licenseId, 'pro');
$creates = count(array_filter($gateway->calls, fn($c) => $c[0] === 'createKey'));
check('provision é idempotente', $creates === 1 && $p2['accountId'] === $p1['accountId'], "criações=$creates");

// 3. Limite aplicado em USD (custo), não em tokens
$limitApplied = $gateway->limits[$p1['keyId']] ?? null;
check('limite é por custo (USD)', $limitApplied === 5.0, var_export($limitApplied, true));

// 4. Credenciais devolvem chave e combo
$creds = $accounts->credentials($licenseId, 'pro');
check('credencial tem baseURL', ($creds['baseURL'] ?? '') === 'https://llm.exemplo.com/v1');
check('credencial tem apiKey', str_starts_with((string)($creds['apiKey'] ?? ''), 'sk-fake-'));
check('combo do plano pro', ($creds['combo'] ?? '') === 'stv/pro');

// 4b. Modelo padrão por plano: config.php > hardcoded, painel > config.php
check(
    'credencial tem defaultModel do plano (config)',
    ($creds['defaultModel'] ?? '') === 'deepseek/deepseek-v4-pro',
    (string)($creds['defaultModel'] ?? 'null')
);

$noModelCfg = new LlmAccount($db, array_diff_key($config, ['llm_default_model_pro' => true]), $gateway);
check(
    'fallback hardcoded do plano pro',
    $noModelCfg->defaultModelForPlan('pro') === 'deepseek/deepseek-v4-pro',
    $noModelCfg->defaultModelForPlan('pro')
);
check(
    'fallback hardcoded do plano free',
    $noModelCfg->defaultModelForPlan('free') === 'deepseek/deepseek-flash',
    $noModelCfg->defaultModelForPlan('free')
);
check(
    'plano desconhecido cai no modelo de free',
    $noModelCfg->defaultModelForPlan('platina') === 'deepseek/deepseek-flash',
    $noModelCfg->defaultModelForPlan('platina')
);

// O painel (llm_plan_settings) vence a chave do config.php.
$db->setLlmPlanDefaultModel('pro', 'deepseek/deepseek-v4-pro-painel');
check(
    'modelo do painel tem prioridade sobre o config',
    $accounts->defaultModelForPlan('pro') === 'deepseek/deepseek-v4-pro-painel',
    $accounts->defaultModelForPlan('pro')
);
$db->setLlmPlanDefaultModel('pro', '');
check(
    'painel vazio volta para a chave do config',
    $accounts->defaultModelForPlan('pro') === 'deepseek/deepseek-v4-pro',
    $accounts->defaultModelForPlan('pro')
);

// 5. Tokens vêm do CLIENTE; custo vem do gateway.
// O gateway não expõe tokens por chave, então refreshUsage só grava custo e
// nunca deve zerar o que o cliente já reportou.
$accounts->recordClientUsage($licenseId, [
    'inputTokens' => 1200, 'cacheTokens' => 400, 'outputTokens' => 300, 'requests' => 7,
]);
$accounts->refreshUsage($p1['accountId']);
$usage = $accounts->usageSummary($licenseId);
$expectedTokens = 1200 + 400 + 300;
check('tokens do cliente preservados após refresh', ($usage['tokens'] ?? -1) === $expectedTokens, (string)($usage['tokens'] ?? 'null'));
check('custo do gateway aplicado', ($usage['costPercent'] ?? -1) >= 0);
check('percentual do limite calculado', ($usage['costPercent'] ?? -1) === 0, (string)($usage['costPercent'] ?? 'null'));
check('USD não vaza para a UI', !isset($usage['costUsd']) && !isset($usage['cost_micros']));

// 5b. Janelas da cota (tooltip): diário, semanal e mensal em percentual.
// O gateway é a fonte do gasto; o mensal usa o semanal como proxy porque o
// OmniRoute não expõe janela mensal própria.
$gateway->usage = [
    'limits' => [
        'dailyLimitUsd' => 0.5,
        'weeklyLimitUsd' => 1.6667,
        'enabled' => true,
        'dailyExceeded' => true,
        'weeklyExceeded' => false,
        'dailyResetAt' => '2026-12-12T03:00:00.000Z',
    ],
    'counters' => [
        'monthlyAmountUsd' => 0.810631,
        'dailyAmountUsd' => 0.562181,
        'weeklyAmountUsd' => 0.810631,
        'inputTokens' => 0, 'outputTokens' => 0, 'cacheReadTokens' => 0, 'requests' => 0,
    ],
];
$withWindows = $accounts->usageSummary($licenseId, true);
$w = $withWindows['windows'] ?? [];
check(
    'janela diária em percentual',
    ($w['daily']['percentTenths'] ?? -1) === 1124,
    (string)($w['daily']['percentTenths'] ?? 'null')
);
check('janela diária marcada como esgotada', ($w['daily']['limitReached'] ?? false) === true);
check(
    'janela diária traz o instante de renovação',
    ($w['daily']['resetAt'] ?? '') === '2026-12-12T03:00:00.000Z',
    (string)($w['daily']['resetAt'] ?? 'null')
);
check(
    'janela semanal calculada',
    ($w['weekly']['percentTenths'] ?? -1) === 486,
    (string)($w['weekly']['percentTenths'] ?? 'null')
);
check(
    'janela mensal usa o gasto real do gateway',
    ($w['monthly']['percentTenths'] ?? -1) === 162,
    (string)($w['monthly']['percentTenths'] ?? 'null')
);
check(
    'percentual mensal exibido acompanha a janela',
    ($withWindows['costPercent'] ?? -1) === 16 && ($withWindows['costPercentTenths'] ?? -1) === 162,
    (string)($withWindows['costPercent'] ?? 'null')
);
check(
    'janelas não vazam valores em USD',
    !isset($w['daily']['spentUsd']) && !isset($w['monthly']['limitUsd'])
);

// 6. Troca de plano reaplica limite (essencial e free)
$applied = $accounts->applyPlan($licenseId, 'essencial');
check('plano essencial aplica limite 2.50', ($gateway->limits[$p1['keyId']] ?? -1) === 2.50);
check('combo do plano essencial é stv/eco', $accounts->comboForPlan('essencial') === 'stv/eco');
check(
    'applyPlan devolve defaultModel do plano',
    ($applied['defaultModel'] ?? '') === 'deepseek/deepseek-flash',
    (string)($applied['defaultModel'] ?? 'null')
);

$accounts->applyPlan($licenseId, 'free');
check('plano free aplica limite 0.50', ($gateway->limits[$p1['keyId']] ?? -1) === 0.50);

// Licença com plano 'default' normaliza para 'free' (não vira 0/ilimitado)
check('plano default normaliza para limite free', $accounts->planCostLimitMicros('default') === 500000);

// 7. Conta suspensa é rejeitada
$db->updateLlmAccount($p1['accountId'], 'pro', 'suspended', 5000000);
try {
    $accounts->credentials($licenseId, 'pro');
    check('conta suspensa rejeitada', false);
} catch (LicenseException $e) {
    check('conta suspensa rejeitada', $e->errorCode() === 'llm_suspended', $e->errorCode());
}

// 8. Modo desligado é rejeitado
$off = new LlmAccount($db, array_merge($config, ['llm_enabled' => false]), $gateway);
try {
    $off->credentials($licenseId, 'pro');
    check('llm_enabled=false rejeita', false);
} catch (LicenseException $e) {
    check('llm_enabled=false rejeita', $e->errorCode() === 'llm_disabled', $e->errorCode());
}

// 9. Gateway sem configuração falha de forma clara (não 500 HTML)
$otherLicense = $db->createLicense('outro@exemplo.com', 'Outro', '', 'active', 'free', null, 3, null);
$noCfg = new LlmAccount($db, $config, new OmniRouteClient([]));
try {
    $noCfg->provision($otherLicense, 'free');
    check('gateway não configurado falha claro', false);
} catch (LicenseException $e) {
    check('gateway não configurado falha claro', $e->errorCode() === 'server_error' && $e->httpStatus() === 500);
}

// 10. Tabelas criadas
$cols = $db->getLlmAccountByLicense($licenseId);
check('llm_accounts persistida', is_array($cols) && (int)$cols['license_id'] === $licenseId);

// 11. Rateio diário/semanal do OmniRouteClient por faixa de plano
$pZero = OmniRouteClient::costLimitPayload(0.0);
check('teto 0 desativa limite', ($pZero['usageLimitEnabled'] ?? true) === false);

$pFree = OmniRouteClient::costLimitPayload(0.50);
check(
    'free (0.50) sem diário e semanal 0.25',
    ($pFree['usageLimitEnabled'] ?? false) === true
    && array_key_exists('dailyUsageLimitUsd', $pFree)
    && $pFree['dailyUsageLimitUsd'] === null
    && ($pFree['weeklyUsageLimitUsd'] ?? 0) === 0.25
);

$pEss = OmniRouteClient::costLimitPayload(2.50);
check(
    'essencial (2.50) diário 0.25 e semanal 0.8333',
    ($pEss['usageLimitEnabled'] ?? false) === true
    && ($pEss['dailyUsageLimitUsd'] ?? 0) === 0.25
    && ($pEss['weeklyUsageLimitUsd'] ?? 0) === 0.8333
);

$pPro = OmniRouteClient::costLimitPayload(5.00);
check(
    'pro (5.00) diário 0.50 e semanal 1.6667',
    ($pPro['usageLimitEnabled'] ?? false) === true
    && ($pPro['dailyUsageLimitUsd'] ?? 0) === 0.5
    && ($pPro['weeklyUsageLimitUsd'] ?? 0) === 1.6667
);

echo "\n" . str_repeat('-', 50) . "\n";
if ($fails === 0) {
    echo "TELEMETRIA OK — $checks verificações\n";
    exit(0);
}
echo "FALHAS: $fails de $checks\n";
exit(1);

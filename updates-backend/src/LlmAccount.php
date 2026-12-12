<?php

declare(strict_types=1);

namespace GeminiUpdates;

/**
 * Contas do modo "Tokens Stivetec".
 *
 * Responsabilidades: provisionar (idempotente) a conta da licença no gateway,
 * devolver a credencial ao cliente, aplicar o plano como limite de CUSTO e
 * sincronizar o uso observado.
 *
 * Regra de negócio central: o limite é sempre em CUSTO (USD), nunca em tokens.
 * Como modelos gratuitos têm preço zero, quem usa grátis aproveita o mesmo teto
 * por muito mais tempo — que é o incentivo desejado. Tokens são apenas a
 * unidade exibida ao usuário.
 */
final class LlmAccount
{
    private Db $db;
    private array $config;
    private OmniRouteGateway $client;

    public function __construct(Db $db, array $config = [], ?OmniRouteGateway $client = null)
    {
        $this->db = $db;
        $this->config = $config;
        $this->client = $client ?? new OmniRouteClient($config);
    }

    /** O recurso está ligado nas configurações? */
    public function isEnabled(): bool
    {
        return (bool)($this->config['llm_enabled'] ?? true);
    }

    /** Base URL pública que o cliente usa (o gateway /v1). */
    public function publicBaseUrl(): string
    {
        return rtrim((string)($this->config['llm_public_base_url'] ?? 'https://llm.stivetec.com/v1'), '/');
    }

    /** Padrões internos caso config.php não defina o plano. */
    private const DEFAULT_PLAN_LIMITS_USD = [
        'free' => 0.50,
        'essencial' => 2.50,
        'pro' => 5.00,
    ];

    /** Normaliza o nome do plano ('default' ou vazio cai em 'free'). */
    private function normalizePlan(?string $plan): string
    {
        $p = strtolower(trim((string)$plan));
        if ($p === '' || $p === 'default') {
            return 'free';
        }
        return $p;
    }

    /** Limite de custo do plano, em micros de USD. */
    public function planCostLimitMicros(string $plan): int
    {
        $plan = $this->normalizePlan($plan);
        $key = 'llm_plan_cost_limit_' . $plan;
        if (array_key_exists($key, $this->config)) {
            $usd = (float)$this->config[$key];
        } elseif (array_key_exists($plan, self::DEFAULT_PLAN_LIMITS_USD)) {
            $usd = self::DEFAULT_PLAN_LIMITS_USD[$plan];
        } else {
            $usd = (float)($this->config['llm_plan_cost_limit_free'] ?? self::DEFAULT_PLAN_LIMITS_USD['free']);
        }
        return max(0, (int)round($usd * 1_000_000));
    }

    /** Combo do gateway associado ao plano. */
    public function comboForPlan(string $plan): string
    {
        $plan = $this->normalizePlan($plan);
        return (string)($this->config['llm_combo_' . $plan] ?? $this->config['llm_combo_free'] ?? 'stv/eco');
    }

    /** Modelos usados quando nem o painel nem o config.php definem o plano. */
    private const DEFAULT_PLAN_MODELS = [
        'free' => 'deepseek/deepseek-flash',
        'essencial' => 'deepseek/deepseek-flash',
        'pro' => 'deepseek/deepseek-v4-pro',
    ];

    /**
     * Modelo padrão entregue ao cliente para o plano.
     *
     * Precedência: painel admin (llm_plan_settings) > chave
     * `llm_default_model_<plano>` do config.php > hardcoded. O valor do painel
     * vence porque é o ajuste operacional, sem precisar de deploy.
     */
    public function defaultModelForPlan(string $plan): string
    {
        $plan = $this->normalizePlan($plan);

        $fromDb = trim((string)($this->db->llmPlanSettings()[$plan] ?? ''));
        if ($fromDb !== '') {
            return $fromDb;
        }

        $fromConfig = trim((string)($this->config['llm_default_model_' . $plan] ?? ''));
        if ($fromConfig !== '') {
            return $fromConfig;
        }

        return self::DEFAULT_PLAN_MODELS[$plan] ?? self::DEFAULT_PLAN_MODELS['free'];
    }

    /**
     * Garante que a licença tem conta e chave válidas. Idempotente.
     *
     * @return array{accountId:int,plan:string,status:string,keyId:string}
     */
    public function provision(int $licenseId, ?string $licensePlan = null): array
    {
        $account = $this->db->getLlmAccountByLicense($licenseId);
        $plan = $this->normalizePlan($licensePlan);
        $limit = $this->planCostLimitMicros($plan);

        if ($account === null) {
            try {
                $accountId = $this->db->createLlmAccount($licenseId, $plan, $limit);
            } catch (\PDOException $e) {
                // Licença inexistente viola a FK. Sem este catch vira fatal PHP
                // (500 HTML) em vez de erro JSON tratado.
                throw new LicenseException('account_not_found', 'Licença inválida para criar conta de tokens');
            }
            if ($accountId === 0) {
                // Corrida: outra requisição criou. Relê.
                $account = $this->db->getLlmAccountByLicense($licenseId);
                if ($account === null) {
                    throw new LicenseException('server_error', 'Não foi possível criar a conta de tokens');
                }
                $accountId = (int)$account['id'];
            } else {
                $account = $this->db->getLlmAccount($accountId);
            }
        }

        $accountId = (int)$account['id'];
        $keyId = (string)($account['omni_key_id'] ?? '');

        // Chave ausente: cria no gateway. Nome estável facilita auditoria.
        if ($keyId === '') {
            $name = sprintf('gmd-license-%d', $licenseId);
            $created = $this->client->createKey($name);
            $this->db->setLlmAccountKey($accountId, $created['id'], $created['name']);
            $this->client->applyMonthlyCostLimit($created['id'], $limit / 1_000_000);
            $this->storePlainKey($accountId, $created['key']);
            $keyId = $created['id'];
            $account = $this->db->getLlmAccount($accountId);
        }

        return [
            'accountId' => $accountId,
            'plan' => (string)($account['plan'] ?? $plan),
            'status' => (string)($account['status'] ?? 'active'),
            'keyId' => $keyId,
        ];
    }

    /**
     * Credencial pronta para o cliente: provisiona se preciso e devolve o que o
     * desktop precisa (base URL, chave, plano e consumo).
     *
     * @return array<string,mixed>
     */
    public function credentials(int $licenseId, ?string $licensePlan = null): array
    {
        if (!$this->isEnabled()) {
            throw new LicenseException('llm_disabled', 'O modo Tokens Stivetec está desativado neste servidor');
        }

        $prov = $this->provision($licenseId, $licensePlan);
        $account = $this->db->getLlmAccount($prov['accountId']);
        if ($account === null) {
            throw new LicenseException('server_error', 'Conta de tokens não encontrada');
        }
        if ((string)$account['status'] !== 'active') {
            throw new LicenseException('llm_suspended', 'Sua conta de tokens está suspensa');
        }

        // A chave em claro não fica no banco: é recriada no gateway só quando
        // necessário. Para devolver ao cliente, é preciso ter guardado o valor.
        $key = (string)($account['omni_key_id'] ?? '');
        if ($key === '') {
            throw new LicenseException('server_error', 'Credencial ausente para a conta');
        }

        $plain = $this->plainKeyFor($account);
        if ($plain === '') {
            // Sem a chave em claro não há como autenticar no gateway. Recria.
            $this->client->deleteKey((string)$account['omni_key_id']);
            $created = $this->client->createKey(sprintf('gmd-license-%d', $licenseId));
            $this->db->setLlmAccountKey((int)$account['id'], $created['id'], $created['name']);
            $this->client->applyMonthlyCostLimit(
                $created['id'],
                (int)$account['monthly_cost_limit_micros'] / 1_000_000
            );
            $plain = $created['key'];
            $this->storePlainKey((int)$account['id'], $plain);
        }

        return [
            'baseURL' => $this->publicBaseUrl(),
            'apiKey' => $plain,
            'plan' => (string)$account['plan'],
            'combo' => $this->comboForPlan((string)$account['plan']),
            'defaultModel' => $this->defaultModelForPlan((string)$account['plan']),
            'usage' => $this->usageSummary($licenseId),
        ];
    }

    /** Aplica plano e limite de custo na conta e na chave do gateway. */
    public function applyPlan(int $licenseId, string $plan): array
    {
        $plan = $this->normalizePlan($plan);
        if ($plan === '') {
            throw new LicenseException('invalid_plan', 'Plano inválido');
        }
        $account = $this->db->getLlmAccountByLicense($licenseId);
        if ($account === null) {
            throw new LicenseException('account_not_found', 'Conta de tokens não encontrada para a licença');
        }

        $limit = $this->planCostLimitMicros($plan);
        $this->db->updateLlmAccount((int)$account['id'], $plan, (string)$account['status'], $limit);

        $keyId = (string)($account['omni_key_id'] ?? '');
        if ($keyId !== '') {
            $this->client->applyMonthlyCostLimit($keyId, $limit / 1_000_000);
        }

        return [
            'plan' => $plan,
            'monthlyCostLimitUsd' => $limit / 1_000_000,
            'combo' => $this->comboForPlan($plan),
            'defaultModel' => $this->defaultModelForPlan($plan),
        ];
    }

    /**
     * Consumo do mês corrente para a UI.
     *
     * Expõe TOKENS (o usuário nunca vê o teto em USD) e o percentual do limite
     * já consumido, para o aviso de proximidade do teto.
     *
     * @param bool $includeWindows inclui as janelas diária/semanal/mensal lidas
     *        do gateway. Usado em /api/llm/usage (tooltip da UI); fica fora do
     *        credentials() para não acoplar a entrega da chave a uma chamada de
     *        leitura do gateway.
     * @return array<string,mixed>
     */
    public function usageSummary(int $licenseId, bool $includeWindows = false): array
    {
        $account = $this->db->getLlmAccountByLicense($licenseId);
        if ($account === null) {
            return ['plan' => 'free', 'tokens' => 0, 'costPercent' => 0];
        }
        $month = $this->db->llmUsageMonth((int)$account['id']);
        $tokens = (int)$month['input_tokens'] + (int)$month['cache_tokens'] + (int)$month['output_tokens'];
        $limit = (int)$account['monthly_cost_limit_micros'];
        $cost = (int)$month['cost_micros'];
        $percent = $limit > 0 ? min(100, (int)round($cost * 100 / $limit)) : 0;
        // Em décimos de por cento: com custo baixo o inteiro arredonda para 0 e a
        // UI dizia "100% disponível", o que é enganoso. Os décimos permitem
        // mostrar "0,3% usado" desde o primeiro turno.
        $percentTenths = $limit > 0 ? min(1000, (int)round($cost * 1000 / $limit)) : 0;

        $summary = [
            'plan' => (string)$account['plan'],
            'tokens' => $tokens,
            'inputTokens' => (int)$month['input_tokens'],
            'cacheTokens' => (int)$month['cache_tokens'],
            'outputTokens' => (int)$month['output_tokens'],
            'requests' => (int)$month['requests'],
            // Percentual do limite de custo. O valor em USD é visão interna.
            'costPercent' => $percent,
            'costPercentTenths' => $percentTenths,
            'limitReached' => $limit > 0 && $cost >= $limit,
        ];

        if ($includeWindows) {
            $windows = $this->usageWindows($account);
            if ($windows !== []) {
                $summary['windows'] = $windows;
                // O percentual mensal exibido passa a vir da leitura real do
                // gateway (soma de snapshots diários inflava o número).
                $monthly = $windows['monthly'];
                $summary['costPercent'] = min(100, intdiv($monthly['percentTenths'], 10));
                $summary['costPercentTenths'] = min(1000, $monthly['percentTenths']);
                $summary['limitReached'] = $monthly['limitReached'];
            }
        }

        return $summary;
    }

    /**
     * Janelas de cota lidas do gateway, em percentual consumido.
     *
     * O OmniRoute não expõe uma janela mensal; o gasto semanal já inclui o
     * diário, então `max(semanal, diário)` é o melhor proxy do acumulado do mês.
     * Nenhum valor em USD vai para o cliente — só percentuais e o instante de
     * renovação da janela diária.
     *
     * @return array<string,mixed> vazio quando o gateway não responde
     */
    private function usageWindows(array $account): array
    {
        $keyId = (string)($account['omni_key_id'] ?? '');
        if ($keyId === '') {
            return [];
        }
        try {
            $usage = $this->client->keyUsage($keyId);
        } catch (\Throwable) {
            return [];
        }

        $dailyLimit = (float)($usage['limits']['dailyLimitUsd'] ?? 0);
        $weeklyLimit = (float)($usage['limits']['weeklyLimitUsd'] ?? 0);
        $dailySpent = (float)($usage['counters']['dailyAmountUsd'] ?? 0);
        $weeklySpent = (float)($usage['counters']['weeklyAmountUsd'] ?? 0);
        $monthlyLimit = (int)($account['monthly_cost_limit_micros'] ?? 0) / 1_000_000;
        $monthlySpent = max($dailySpent, $weeklySpent);

        $window = static function (float $spent, float $limit, bool $exceeded, ?string $resetAt): array {
            $tenths = $limit > 0 ? (int)round($spent * 1000 / $limit) : 0;
            $out = [
                'percentTenths' => $tenths,
                'limitReached' => $exceeded || ($limit > 0 && $spent >= $limit),
            ];
            if (is_string($resetAt) && $resetAt !== '') {
                $out['resetAt'] = $resetAt;
            }
            return $out;
        };

        return [
            'monthly' => $window($monthlySpent, $monthlyLimit, false, null),
            'weekly' => $window(
                $weeklySpent,
                $weeklyLimit,
                (bool)($usage['limits']['weeklyExceeded'] ?? false),
                $usage['limits']['weeklyResetAt'] ?? null
            ),
            'daily' => $window(
                $dailySpent,
                $dailyLimit,
                (bool)($usage['limits']['dailyExceeded'] ?? false),
                $usage['limits']['dailyResetAt'] ?? null
            ),
        ];
    }

    /** Sincronização em lote (cron/timer): lê o uso do gateway por conta. */
    public function refreshAllUsage(): array
    {
        $accounts = $this->db->listActiveLlmAccounts();
        $updated = 0;
        $failed = 0;
        foreach ($accounts as $account) {
            try {
                $this->refreshUsage((int)$account['id']);
                $updated++;
            } catch (\Throwable) {
                $failed++;
            }
        }
        return ['updated' => $updated, 'failed' => $failed];
    }

    /**
     * Registra o consumo em TOKENS reportado pelo cliente.
     *
     * Por que o cliente reporta: o gateway não expõe tokens por chave (ver
     * refreshUsage). O desktop já conta tokens com precisão no tokenmeter, então
     * ele envia o DELTA do turno. Somamos ao dia.
     *
     * O custo continua vindo do gateway — tokens aqui são para EXIBIÇÃO; o
     * limite é aplicado sobre o custo. Isso evita que um cliente adulterado
     * consiga alterar seu próprio teto.
     *
     * @param array{inputTokens:int,cacheTokens:int,outputTokens:int,requests:int} $delta
     * @return array<string,mixed>
     */
    public function recordClientUsage(int $licenseId, array $delta): array
    {
        $account = $this->db->getLlmAccountByLicense($licenseId);
        if ($account === null) {
            // Provisiona para não perder o primeiro relatório.
            $this->provision($licenseId, 'free');
            $account = $this->db->getLlmAccountByLicense($licenseId);
        }
        if ($account === null) {
            throw new LicenseException('account_not_found', 'Conta de tokens não encontrada');
        }

        // Sanidade: valores negativos ou absurdos são descartados. Um turno real
        // não passa de ~2M tokens de entrada; acima disso é payload adulterado.
        $clamp = static function (int $v): int {
            if ($v < 0) {
                return 0;
            }
            return min($v, 2_000_000);
        };
        $in = $clamp((int)($delta['inputTokens'] ?? 0));
        $cache = $clamp((int)($delta['cacheTokens'] ?? 0));
        $out = $clamp((int)($delta['outputTokens'] ?? 0));
        $req = min(max(0, (int)($delta['requests'] ?? 0)), 1000);

        if ($in === 0 && $cache === 0 && $out === 0) {
            return ['ok' => true, 'recorded' => false];
        }

        $this->db->addLlmUsageTokens((int)$account['id'], gmdate('Y-m-d'), $in, $cache, $out, $req);

        return [
            'ok' => true,
            'recorded' => true,
            'tokens' => $in + $cache + $out,
        ];
    }

    /**
     * Lê o uso do gateway para uma conta e grava o acumulado do dia.
     *
     * LIMITAÇÃO CONHECIDA: o OmniRoute expõe **custo** por chave
     * (`/api/keys/{id}/usage-limits` → `dailySpentUsd`), mas **não expõe tokens
     * por chave**:
     *   - `/api/usage/analytics` agrega todas as chaves e ignora `apiKeyId`;
     *   - `/api/usage/logs` devolve texto sem chave, sem tokens e sem filtro.
     *
     * Gravar tokens como 0 seria mentir para o usuário. Enquanto o gateway não
     * expuser isso, apenas o custo é sincronizado — e a UI mostra o percentual
     * do plano (derivado do custo), que é o número que importa para o limite.
     */
    public function refreshUsage(int $accountId): array
    {
        $account = $this->db->getLlmAccount($accountId);
        if ($account === null) {
            throw new LicenseException('account_not_found', 'Conta não encontrada');
        }
        $keyId = (string)($account['omni_key_id'] ?? '');
        if ($keyId === '') {
            return ['updated' => false];
        }

        $usage = $this->client->keyUsage($keyId);
        $counters = $usage['counters'];
        $costUsd = (float)($counters['monthlyAmountUsd'] ?? 0);

        // ATENÇÃO: só o CUSTO vem do gateway. Os tokens são reportados pelo
        // cliente (recordClientUsage) porque o gateway não os expõe por chave.
        // Sobrescrever a linha inteira zeraria os tokens já contabilizados —
        // por isso o update abaixo toca apenas cost_micros e requests.
        $this->db->setLlmUsageCost(
            $accountId,
            gmdate('Y-m-d'),
            (int)round($costUsd * 1_000_000),
            (int)($counters['requests'] ?? 0)
        );
        return [
            'updated' => true,
            'costUsd' => $costUsd,
            'tokensAvailable' => (int)($counters['inputTokens'] ?? 0) > 0,
            'unpricedModels' => $usage['limits']['unpricedModels'] ?? [],
        ];
    }

    /** Visão administrativa: contas com consumo. */
    public function adminOverview(): array
    {
        $accounts = $this->db->listLlmAccounts();
        $out = [];
        foreach ($accounts as $a) {
            $month = $this->db->llmUsageMonth((int)$a['id']);
            $limit = (int)$a['monthly_cost_limit_micros'];
            $cost = (int)$month['cost_micros'];
            $out[] = [
                'id' => (int)$a['id'],
                'email' => (string)($a['email'] ?? ''),
                'plan' => (string)$a['plan'],
                'status' => (string)$a['status'],
                'licenseStatus' => (string)($a['license_status'] ?? ''),
                'tokens' => (int)$month['input_tokens'] + (int)$month['cache_tokens'] + (int)$month['output_tokens'],
                'costUsd' => round($cost / 1_000_000, 4),
                'limitUsd' => round($limit / 1_000_000, 4),
                'percent' => $limit > 0 ? min(100, (int)round($cost * 100 / $limit)) : 0,
                'hasKey' => trim((string)$a['omni_key_id']) !== '',
            ];
        }
        return $out;
    }

    /**
     * A chave em claro é necessária para entregar ao cliente. Fica num arquivo
     * separado, fora do banco, com permissão 0600 — o banco é copiado em backup
     * com mais frequência.
     */
    private function plainKeyPath(int $accountId): string
    {
        $dir = (string)($this->config['data_dir'] ?? sys_get_temp_dir());
        return rtrim($dir, '/') . '/llm-keys/account-' . $accountId . '.key';
    }

    private function plainKeyFor(array $account): string
    {
        $path = $this->plainKeyPath((int)$account['id']);
        if (!is_file($path)) {
            return '';
        }
        return trim((string)@file_get_contents($path));
    }

    private function storePlainKey(int $accountId, string $plain): void
    {
        $path = $this->plainKeyPath($accountId);
        $dir = dirname($path);
        if (!is_dir($dir) && !@mkdir($dir, 0700, true) && !is_dir($dir)) {
            return;
        }
        @file_put_contents($path, $plain, LOCK_EX);
        @chmod($path, 0600);
    }
}

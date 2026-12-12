<?php

declare(strict_types=1);

namespace GeminiUpdates;

/**
 * Contrato de gestão do gateway. Existe para permitir substituição em testes
 * sem HTTP, e para deixar explícito o pouco que o backend usa do gateway.
 */
interface OmniRouteGateway
{
    public function isConfigured(): bool;
    /** @return array{id:string,key:string,name:string} */
    public function createKey(string $name, array $limits = []): array;
    public function deleteKey(string $keyId): void;
    public function applyMonthlyCostLimit(string $keyId, float $monthlyUsd): void;
    /** @return array{limits:array<string,mixed>,counters:array<string,mixed>} */
    public function keyUsage(string $keyId): array;
    /** @return string[] */
    public function listCombos(): array;
    public function health(): bool;
}

/**
 * Cliente da API de gestão do OmniRoute.
 *
 * A gestão (/api/*) é acessível SOMENTE em loopback: o gateway exige
 * `isTrustedLoopbackInternalServiceRequest` (peer locality == loopback) além do
 * token de serviço. Por isso este cliente nunca é usado para servir tráfego de
 * inferência — só para provisionar chaves, aplicar limites e ler uso.
 *
 * Tráfego de inferência vai do cliente direto ao gateway (/v1/*), nunca por aqui.
 */
final class OmniRouteClient implements OmniRouteGateway
{
    private string $baseUrl;
    private string $serviceToken;
    private int $timeout;

    public function __construct(array $config = [])
    {
        $this->baseUrl = rtrim((string)($config['omniroute_base_url'] ?? 'http://127.0.0.1:20128'), '/');
        $this->serviceToken = trim((string)($config['omniroute_service_token'] ?? ''));
        if ($this->serviceToken === '') {
            $file = trim((string)($config['omniroute_service_token_file'] ?? ''));
            if ($file !== '' && is_file($file)) {
                $this->serviceToken = trim((string)@file_get_contents($file));
            }
        }
        $this->timeout = max(3, min(30, (int)($config['omniroute_timeout'] ?? 8)));
    }

    /** true quando há URL e token configurados. */
    public function isConfigured(): bool
    {
        return $this->baseUrl !== '' && $this->serviceToken !== '';
    }

    /**
     * Cria uma chave de API no gateway.
     *
     * @param array<string,mixed> $limits limites opcionais (quotaLimits etc.)
     * @return array{id:string,key:string,name:string}
     */
    public function createKey(string $name, array $limits = []): array
    {
        $body = ['name' => $name];
        if ($limits !== []) {
            $body = array_merge($body, $limits);
        }
        $resp = $this->request('POST', '/api/keys', $body);
        $key = (string)($resp['key'] ?? '');
        $id = (string)($resp['id'] ?? '');
        if ($key === '' || $id === '') {
            throw new LicenseException('server_error', 'OmniRoute não devolveu id/chave ao criar a credencial');
        }
        return ['id' => $id, 'key' => $key, 'name' => (string)($resp['name'] ?? $name)];
    }

    /** Revoga (remove) uma chave. Ausência da chave não é erro. */
    public function deleteKey(string $keyId): void
    {
        if ($keyId === '') {
            return;
        }
        $this->request('DELETE', '/api/keys/' . rawurlencode($keyId), null, true);
    }

    /**
     * Aplica o limite de custo na chave.
     *
     * Usa `PATCH /api/keys/{id}` — a rota `/usage-limits` é SOMENTE LEITURA
     * (405 em qualquer escrita). O limite é de CUSTO: usar modelo gratuito
     * (custo zero) não consome a cota, que é o incentivo desejado.
     *
     * O OmniRoute expõe limites diário/semanal/cinco-horas por chave. Para um
     * teto mensal, aplicamos:
     * - planos gratuitos (< US$ 1,00): sem limite diário (evita travar na 1ª
     *   tarefa por fração de centavos) e semanal = mensal / 2 (US$ 0,25/sem);
     * - planos pagos (>= US$ 1,00): diário = mensal / 10 e semanal = mensal / 3
     *   — permite picos de trabalho em dias corridos sem estourar o mês de uma vez.
     *
     * @param float $monthlyUsd <= 0 desativa o limite
     */
    public static function costLimitPayload(float $monthlyUsd): array
    {
        if ($monthlyUsd <= 0) {
            return [
                'usageLimitEnabled' => false,
                'dailyUsageLimitUsd' => null,
                'weeklyUsageLimitUsd' => null,
            ];
        }

        if ($monthlyUsd < 1.0) {
            $weekly = round($monthlyUsd / 2, 4);
            return [
                'usageLimitEnabled' => true,
                'dailyUsageLimitUsd' => null,
                'weeklyUsageLimitUsd' => max(0.01, $weekly),
            ];
        }

        $daily = round($monthlyUsd / 10, 4);
        $weekly = round($monthlyUsd / 3, 4);
        return [
            'usageLimitEnabled' => true,
            'dailyUsageLimitUsd' => max(0.01, $daily),
            'weeklyUsageLimitUsd' => max(0.01, $weekly),
        ];
    }

    public function applyMonthlyCostLimit(string $keyId, float $monthlyUsd): void
    {
        if ($keyId === '') {
            return;
        }
        $this->request('PATCH', '/api/keys/' . rawurlencode($keyId), self::costLimitPayload($monthlyUsd));
    }

    /**
     * Consumo da chave.
     *
     * `GET /api/keys/{id}/usage-limits` devolve `{key, status}`. O status traz
     * o custo por janela em `dailySpentUsd`/`weeklySpentUsd`/`fiveHourSpentUsd`.
     * Tokens NÃO estão nesse payload — vêm de `/api/usage/*`, quando disponível.
     *
     * @return array{limits:array<string,mixed>,counters:array<string,mixed>}
     */
    public function keyUsage(string $keyId): array
    {
        if ($keyId === '') {
            return ['limits' => [], 'counters' => []];
        }
        $resp = $this->request('GET', '/api/keys/' . rawurlencode($keyId) . '/usage-limits');
        $status = (array)($resp['status'] ?? []);
        $key = (array)($resp['key'] ?? []);

        $daily = (float)($status['dailySpentUsd'] ?? 0);
        $weekly = (float)($status['weeklySpentUsd'] ?? 0);

        return [
            'limits' => [
                'dailyLimitUsd' => $key['dailyUsageLimitUsd'] ?? $status['dailyLimitUsd'] ?? null,
                'weeklyLimitUsd' => $key['weeklyUsageLimitUsd'] ?? $status['weeklyLimitUsd'] ?? null,
                'enabled' => (bool)($status['enabled'] ?? false),
                // Estado das janelas: a UI mostra quanta cota resta em cada uma,
                // sem expor valores em dólar.
                'dailyExceeded' => (bool)($status['dailyExceeded'] ?? false),
                'weeklyExceeded' => (bool)($status['weeklyExceeded'] ?? false),
                'dailyResetAt' => $status['dailyResetAtIso'] ?? null,
                'weeklyResetAt' => $status['weeklyResetAtIso'] ?? null,
                // Diagnóstico: modelos usados sem preço no catálogo. Com a
                // política fail_closed, o limite é bloqueado até o fim da janela.
                'unpricedModels' => (array)($status['dailyUnpricedModels'] ?? []),
            ],
            'counters' => [
                // O gasto semanal JÁ INCLUI o diário (não são janelas disjuntas):
                // somá-los duplicava o custo. O semanal é o acumulado mais amplo
                // que o gateway expõe, então é o melhor proxy para "no mês".
                'monthlyAmountUsd' => round(max($weekly, $daily), 6),
                'dailyAmountUsd' => $daily,
                'weeklyAmountUsd' => $weekly,
                'inputTokens' => (int)($status['inputTokens'] ?? 0),
                'outputTokens' => (int)($status['outputTokens'] ?? 0),
                'cacheReadTokens' => (int)($status['cacheReadTokens'] ?? 0),
                'requests' => (int)($status['requests'] ?? 0),
            ],
        ];
    }

    /** Lista os combos disponíveis (nomes). */
    public function listCombos(): array
    {
        $resp = $this->request('GET', '/api/combos');
        $items = $resp['combos'] ?? $resp['data'] ?? $resp;
        $names = [];
        if (is_array($items)) {
            foreach ($items as $item) {
                if (is_array($item) && isset($item['name'])) {
                    $names[] = (string)$item['name'];
                }
            }
        }
        return $names;
    }

    /** Verificação simples de saúde do gateway. */
    public function health(): bool
    {
        if (!$this->isConfigured()) {
            return false;
        }
        try {
            $this->request('GET', '/healthz');
            return true;
        } catch (\Throwable) {
            return false;
        }
    }

    /**
     * Executa a requisição. Usa curl quando disponível e file_get_contents como
     * alternativa — mesmo padrão de License::fetchUrl, sem dependência nova.
     *
     * @return array<string,mixed>
     */
    private function request(string $method, string $path, ?array $body = null, bool $allow404 = false): array
    {
        if (!$this->isConfigured()) {
            throw new LicenseException('server_error', 'Gateway de IA não configurado (omniroute_base_url/omniroute_service_token)');
        }

        $url = $this->baseUrl . $path;
        $headers = [
            'x-omniroute-internal-service-token: ' . $this->serviceToken,
            'Accept: application/json',
        ];
        $payload = null;
        if ($body !== null) {
            $payload = json_encode($body, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
            $headers[] = 'Content-Type: application/json';
        }

        [$status, $raw] = $this->send($method, $url, $headers, $payload);

        if ($status === 404 && $allow404) {
            return [];
        }
        if ($status < 200 || $status >= 300) {
            $message = 'Gateway respondeu HTTP ' . $status;
            $decoded = json_decode($raw, true);
            if (is_array($decoded) && isset($decoded['error'])) {
                $err = $decoded['error'];
                $message .= ': ' . (is_array($err) ? (string)($err['message'] ?? '') : (string)$err);
            }
            throw new LicenseException('server_error', $message);
        }

        $decoded = json_decode($raw, true);
        return is_array($decoded) ? $decoded : [];
    }

    /**
     * @return array{0:int,1:string}
     */
    private function send(string $method, string $url, array $headers, ?string $payload): array
    {
        if (function_exists('curl_init')) {
            $ch = curl_init($url);
            curl_setopt_array($ch, [
                CURLOPT_CUSTOMREQUEST => $method,
                CURLOPT_RETURNTRANSFER => true,
                CURLOPT_HTTPHEADER => $headers,
                CURLOPT_TIMEOUT => $this->timeout,
                CURLOPT_CONNECTTIMEOUT => $this->timeout,
            ]);
            if ($payload !== null) {
                curl_setopt($ch, CURLOPT_POSTFIELDS, $payload);
            }
            $raw = curl_exec($ch);
            $status = (int)curl_getinfo($ch, CURLINFO_HTTP_CODE);
            $err = curl_error($ch);
            curl_close($ch);
            if ($raw === false) {
                throw new LicenseException('server_error', 'Falha ao contatar o gateway: ' . $err);
            }
            return [$status, (string)$raw];
        }

        $ctx = stream_context_create([
            'http' => [
                'method' => $method,
                'header' => implode("\r\n", $headers),
                'content' => $payload ?? '',
                'timeout' => $this->timeout,
                'ignore_errors' => true,
            ],
        ]);
        $raw = @file_get_contents($url, false, $ctx);
        $status = 0;
        if (isset($http_response_header[0]) && preg_match('/\s(\d{3})\s/', $http_response_header[0], $m)) {
            $status = (int)$m[1];
        }
        if ($raw === false && $status === 0) {
            throw new LicenseException('server_error', 'Falha ao contatar o gateway');
        }
        return [$status, (string)$raw];
    }
}

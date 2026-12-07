<?php

namespace GeminiUpdates;

/**
 * Monta as respostas de telemetria a partir do Db, aplicando validação e
 * vínculo com a licença do dispositivo.
 */
class Telemetry
{
    public function __construct(private Db $db, private array $config = [])
    {
    }

    private function setting(string $key, $default = null)
    {
        return $this->config[$key] ?? $default;
    }

    /**
     * Processa um heartbeat. Retorna o estado do dispositivo e, quando o
     * cliente informa a versão, se há atualização disponível.
     */
    public function heartbeat(array $payload): array
    {
        $deviceId = trim((string)($payload['deviceId'] ?? ''));
        if ($deviceId === '' || !preg_match('/^[A-Za-z0-9._:-]{8,128}$/', $deviceId)) {
            throw new LicenseException('invalid_device', 'Identificador de dispositivo inválido ou ausente');
        }

        // E-mail é opcional no heartbeat: dispositivo sem licença também reporta.
        $email = '';
        $rawEmail = trim((string)($payload['email'] ?? ''));
        if ($rawEmail !== '') {
            try {
                $email = License::normalizeEmail($rawEmail);
            } catch (LicenseException $e) {
                $email = '';
            }
        }
        $licenseId = null;
        if ($email !== '') {
            $license = $this->db->findLicense($email, null);
            if ($license) {
                $licenseId = (int)$license['id'];
            }
        }

        $result = $this->db->upsertTelemetryDevice([
            'device_id' => $deviceId,
            'license_id' => $licenseId,
            'device_name' => substr(trim((string)($payload['deviceName'] ?? '')), 0, 120),
            'email' => $email,
            'platform' => substr(trim((string)($payload['platform'] ?? '')), 0, 20),
            'arch' => substr(trim((string)($payload['arch'] ?? '')), 0, 20),
            'app_version' => substr(trim((string)($payload['appVersion'] ?? '')), 0, 40),
            'app_channel' => substr(trim((string)($payload['channel'] ?? '')), 0, 20),
            'engine' => substr(trim((string)($payload['engine'] ?? '')), 0, 40),
            'provider' => substr(trim((string)($payload['provider'] ?? '')), 0, 40),
            'os_version' => substr(trim((string)($payload['osVersion'] ?? '')), 0, 80),
        ]);

        // Uso agregado do dia (opcional no heartbeat).
        $usage = $payload['usage'] ?? null;
        if (is_array($usage)) {
            $day = preg_match('/^\d{4}-\d{2}-\d{2}$/', (string)($usage['day'] ?? '')) === 1
                ? (string)$usage['day']
                : gmdate('Y-m-d');
            $this->db->addTelemetryUsage($deviceId, $day, $usage);
        }

        $response = [
            'ok' => true,
            'deviceId' => $deviceId,
            'firstSeen' => (bool)($result['created'] ?? false),
        ];

        // Versão mínima/alvo opcional: informa o cliente que há atualização.
        $minVersion = trim((string)$this->setting('min_supported_version', ''));
        if ($minVersion !== '') {
            $response['minSupportedVersion'] = $minVersion;
        }

        return $response;
    }

    /** Registra um evento de erro anonimizado. */
    public function event(array $payload): array
    {
        $deviceId = trim((string)($payload['deviceId'] ?? ''));
        if ($deviceId === '' || !preg_match('/^[A-Za-z0-9._:-]{8,128}$/', $deviceId)) {
            throw new LicenseException('invalid_device', 'Identificador de dispositivo inválido ou ausente');
        }

        $kind = TelemetrySanitizer::kind((string)($payload['kind'] ?? 'other'));
        $message = TelemetrySanitizer::sanitize((string)($payload['message'] ?? ''));
        if ($message === '') {
            throw new LicenseException('invalid_payload', 'Mensagem do evento vazia');
        }
        $version = substr(trim((string)($payload['appVersion'] ?? '')), 0, 40);
        $fingerprint = TelemetrySanitizer::fingerprint($kind, $message);

        $this->db->recordTelemetryEvent($deviceId, $version, $kind, $fingerprint, $message);

        return ['ok' => true, 'fingerprint' => $fingerprint];
    }

    /**
     * Resumo para o painel/endpoint: adoção de versões, dispositivos,
     * eventos mais frequentes e totais de uso.
     */
    public function summary(int $days = 30): array
    {
        return [
            'windowDays' => $days,
            'adoption' => $this->db->telemetryVersionAdoption($days),
            'devices' => $this->db->listTelemetryDevices($days),
            'topEvents' => $this->db->telemetryTopEvents($days, 30),
            'usage' => $this->db->telemetryUsageTotals($days),
        ];
    }
}

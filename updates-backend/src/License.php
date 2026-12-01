<?php

declare(strict_types=1);

namespace GeminiUpdates;

/**
 * Avalia licenças e emite recibos assinados com Ed25519.
 *
 * A identidade é o e-mail da conta Google logada no agy — o mesmo exibido no
 * rodapé da barra lateral do aplicativo. O recibo assinado permite que o
 * cliente funcione por uma janela offline (offline_grace_hours) sem guardar
 * segredo no cliente: a chave privada existe apenas no servidor e a pública
 * fica embutida no binário.
 */
class License
{
    private array $config;

    public function __construct(array $config)
    {
        $this->config = $config;
    }

    /**
     * Normaliza e valida o e-mail informado pelo cliente.
     *
     * @throws LicenseException quando o e-mail é inválido.
     */
    public static function normalizeEmail(string $email): string
    {
        $email = Db::normalizeEmail($email);
        if ($email === '' || !filter_var($email, FILTER_VALIDATE_EMAIL)) {
            throw new LicenseException('invalid_email', 'E-mail inválido');
        }
        return $email;
    }

    /** Monta o recibo assinado devolvido ao cliente. */
    public function issueReceipt(array $license): array
    {
        $graceHours = (int)($this->config['offline_grace_hours'] ?? 72);
        $validUntil = time() + max(0, $graceHours) * 3600;

        $payload = [
            'licensed' => true,
            'email' => (string)$license['email'],
            'plan' => (string)($license['plan'] ?? 'default'),
            'expiresAt' => $license['expires_at'] !== null ? (string)$license['expires_at'] : null,
            'validUntil' => gmdate('Y-m-d\TH:i:s\Z', $validUntil),
        ];

        $json = json_encode($payload, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
        if ($json === false) {
            throw new LicenseException('server_error', 'Falha ao serializar o recibo');
        }

        return [
            'licensed' => true,
            'payload' => self::encodeSegment($json),
            'signature' => base64_encode($this->sign($json)),
        ];
    }

    /** Verifica a situação da licença (status + expiração). */
    public static function evaluate(array $license): array
    {
        if (($license['status'] ?? 'active') === 'suspended') {
            return ['licensed' => false, 'reason' => 'suspended'];
        }

        $expiresAt = $license['expires_at'] ?? null;
        if (is_string($expiresAt) && $expiresAt !== '') {
            $ts = strtotime($expiresAt);
            if ($ts !== false && $ts < time()) {
                return ['licensed' => false, 'reason' => 'expired'];
            }
        }

        return ['licensed' => true];
    }

    // ------------------------------------------------------------- assinatura

    private function sign(string $payload): string
    {
        return sodium_crypto_sign_detached($payload, $this->secretKey());
    }

    private function secretKey(): string
    {
        $encoded = trim((string)($this->config['license_signing_key'] ?? ''));
        if ($encoded === '') {
            throw new LicenseException('server_error', 'Chave de assinatura de licença não configurada');
        }

        $raw = base64_decode($encoded, true);
        if ($raw === false || strlen($raw) !== SODIUM_CRYPTO_SIGN_SECRETKEYBYTES) {
            throw new LicenseException('server_error', 'Chave de assinatura de licença inválida');
        }
        return $raw;
    }

    public static function encodeSegment(string $value): string
    {
        return rtrim(strtr(base64_encode($value), '+/', '-_'), '=');
    }
}

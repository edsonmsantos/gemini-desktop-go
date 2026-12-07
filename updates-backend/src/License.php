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

    /**
     * Valida o identificador de hardware enviado pelo cliente.
     *
     * @param bool $required quando false (janela de compatibilidade), um id
     *   ausente devolve '' em vez de falhar. Clientes antigos continuam
     *   licenciados, porém sem controle de dispositivos até atualizarem.
     * @throws LicenseException quando o identificador está malformado ou, se
     *   obrigatório, ausente.
     */
    public static function normalizeDeviceId(string $deviceId, bool $required = true): string
    {
        $deviceId = trim($deviceId);
        if ($deviceId === '') {
            if ($required) {
                throw new LicenseException('invalid_device', 'Identificador de dispositivo inválido ou ausente');
            }
            return '';
        }
        if (!preg_match('/^[A-Za-z0-9._:-]{8,128}$/', $deviceId)) {
            throw new LicenseException('invalid_device', 'Identificador de dispositivo inválido ou ausente');
        }
        return $deviceId;
    }

    /** Normaliza o código de ativação informado pelo cliente. */
    public static function normalizeActivationCode(string $code): string
    {
        $code = strtoupper(trim($code));
        if ($code === '' || !preg_match('/^[A-Z0-9-]{6,64}$/', $code)) {
            throw new LicenseException('invalid_activation_code', 'Código de ativação inválido');
        }
        return $code;
    }

    /** Monta o recibo assinado devolvido ao cliente. */
    public function issueReceipt(array $license, string $deviceId = '', int $devicesUsed = 0): array
    {
        $graceHours = (int)($this->config['offline_grace_hours'] ?? 72);
        $validUntil = time() + max(0, $graceHours) * 3600;
        $maxDevices = (int)($license['max_devices'] ?? 3);

        $payload = [
            'licensed' => true,
            'email' => (string)$license['email'],
            'plan' => (string)($license['plan'] ?? 'default'),
            'expiresAt' => $license['expires_at'] !== null ? (string)$license['expires_at'] : null,
            'validUntil' => gmdate('Y-m-d\TH:i:s\Z', $validUntil),
            'deviceId' => $deviceId,
            'maxDevices' => $maxDevices,
            'devicesUsed' => $devicesUsed,
        ];

        $json = json_encode($payload, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
        if ($json === false) {
            throw new LicenseException('server_error', 'Falha ao serializar o recibo');
        }

        return [
            'licensed' => true,
            'maxDevices' => $maxDevices,
            'devicesUsed' => $devicesUsed,
            'payload' => self::encodeSegment($json),
            'signature' => base64_encode($this->sign($json)),
        ];
    }

    /**
     * Valida a assinatura RS256 e as claims do Google ID token (JWT OIDC).
     *
     * @return array{sub:string,email:string,exp:int}
     * @throws LicenseException quando o token é inválido ou expirado.
     */
    public function verifyGoogleIdToken(string $idToken, string $dataDir = ''): array
    {
        $parts = explode('.', trim($idToken));
        if (count($parts) !== 3) {
            throw new LicenseException('invalid_token', 'Token Google malformado');
        }
        [$headerB64, $payloadB64, $sigB64] = $parts;

        $headerRaw = self::base64UrlDecode($headerB64);
        $payloadRaw = self::base64UrlDecode($payloadB64);
        $sig = self::base64UrlDecode($sigB64);
        if ($headerRaw === false || $payloadRaw === false || $sig === false || $sig === '') {
            throw new LicenseException('invalid_token', 'Segmentos do token Google inválidos');
        }

        $header = json_decode($headerRaw, true);
        $claims = json_decode($payloadRaw, true);
        if (!is_array($header) || !is_array($claims)) {
            throw new LicenseException('invalid_token', 'JSON do token Google inválido');
        }

        if (($header['alg'] ?? '') !== 'RS256') {
            throw new LicenseException('invalid_token', 'Algoritmo do token Google não suportado');
        }
        $kid = trim((string)($header['kid'] ?? ''));
        if ($kid === '') {
            throw new LicenseException('invalid_token', 'Token Google sem identificador de chave (kid)');
        }

        $jwk = $this->resolveGoogleJwk($kid, $dataDir);
        if ($jwk === null) {
            throw new LicenseException('invalid_token', 'Chave pública do token Google não encontrada');
        }

        $pem = self::rsaJwkToPem($jwk);
        $verified = openssl_verify($headerB64 . '.' . $payloadB64, $sig, $pem, OPENSSL_ALGO_SHA256);
        if ($verified !== 1) {
            throw new LicenseException('invalid_token', 'Assinatura do token Google inválida');
        }

        $iss = trim((string)($claims['iss'] ?? ''));
        if ($iss !== 'https://accounts.google.com' && $iss !== 'accounts.google.com') {
            throw new LicenseException('invalid_token', 'Emissor do token Google inválido');
        }

        $sub = trim((string)($claims['sub'] ?? ''));
        if ($sub === '') {
            throw new LicenseException('invalid_token', 'Token Google sem identificador de usuário (sub)');
        }

        $emailVerified = $claims['email_verified'] ?? false;
        if ($emailVerified !== true && $emailVerified !== 1 && $emailVerified !== 'true' && $emailVerified !== '1') {
            throw new LicenseException('invalid_token', 'E-mail da conta Google não verificado');
        }

        $email = self::normalizeEmail((string)($claims['email'] ?? ''));

        $allowedAudiences = $this->config['google_audiences'] ?? [];
        if (is_array($allowedAudiences) && !empty($allowedAudiences)) {
            $aud = (string)($claims['aud'] ?? '');
            if (!in_array($aud, $allowedAudiences, true)) {
                throw new LicenseException('invalid_token', 'Audiência (aud) do token Google não autorizada');
            }
        }

        $exp = isset($claims['exp']) && is_numeric($claims['exp']) ? (int)$claims['exp'] : 0;
        if (!empty($this->config['strict_token_exp'])) {
            if ($exp <= 0 || $exp < time() - 60) {
                throw new LicenseException('expired_token', 'Sessão Google expirada; faça login novamente');
            }
        }

        return [
            'sub' => $sub,
            'email' => $email,
            'exp' => $exp,
        ];
    }

    private function resolveGoogleJwk(string $kid, string $dataDir): ?array
    {
        $configured = $this->config['google_jwks'] ?? null;
        if (is_array($configured)) {
            return self::findJwkByKid($configured, $kid);
        }

        $jwksFile = trim((string)($this->config['google_jwks_file'] ?? ''));
        if ($jwksFile !== '' && is_file($jwksFile)) {
            $decoded = json_decode((string)@file_get_contents($jwksFile), true);
            if (is_array($decoded)) {
                return self::findJwkByKid($decoded, $kid);
            }
            return null;
        }

        $cacheFile = $dataDir !== '' ? rtrim($dataDir, DIRECTORY_SEPARATOR) . DIRECTORY_SEPARATOR . 'google-jwks.json' : '';
        $cachedFresh = false;
        if ($cacheFile !== '' && is_file($cacheFile)) {
            $mtime = (int)@filemtime($cacheFile);
            $decoded = json_decode((string)@file_get_contents($cacheFile), true);
            if (is_array($decoded)) {
                $found = self::findJwkByKid($decoded, $kid);
                if ($found !== null && (time() - $mtime) < 21600) {
                    return $found;
                }
                if ((time() - $mtime) < 60) {
                    // Evita rajadas à URL da Google quando um kid desconhecido é enviado.
                    return $found;
                }
                $cachedFresh = ($found !== null);
            }
        }

        if (!$cachedFresh) {
            $url = (string)($this->config['google_jwks_url'] ?? 'https://www.googleapis.com/oauth2/v3/certs');
            $raw = self::fetchUrl($url);
            if ($raw !== '') {
                $decoded = json_decode($raw, true);
                if (is_array($decoded) && !empty($decoded['keys'])) {
                    if ($cacheFile !== '') {
                        @file_put_contents($cacheFile, $raw, LOCK_EX);
                    }
                    return self::findJwkByKid($decoded, $kid);
                }
            }
        }

        if ($cacheFile !== '' && is_file($cacheFile)) {
            $decoded = json_decode((string)@file_get_contents($cacheFile), true);
            if (is_array($decoded)) {
                return self::findJwkByKid($decoded, $kid);
            }
        }

        return null;
    }

    private static function findJwkByKid(array $jwks, string $kid): ?array
    {
        $keys = $jwks['keys'] ?? [];
        if (!is_array($keys)) {
            return null;
        }
        foreach ($keys as $key) {
            if (is_array($key) && (string)($key['kid'] ?? '') === $kid && ($key['kty'] ?? '') === 'RSA') {
                return $key;
            }
        }
        return null;
    }

    private static function fetchUrl(string $url): string
    {
        if (function_exists('curl_init')) {
            $ch = curl_init($url);
            if ($ch !== false) {
                curl_setopt_array($ch, [
                    CURLOPT_RETURNTRANSFER => true,
                    CURLOPT_TIMEOUT => 5,
                    CURLOPT_CONNECTTIMEOUT => 3,
                    CURLOPT_FOLLOWLOCATION => false,
                ]);
                $res = curl_exec($ch);
                $code = (int)curl_getinfo($ch, CURLINFO_HTTP_CODE);
                curl_close($ch);
                if (is_string($res) && $code >= 200 && $code < 300) {
                    return $res;
                }
            }
        }
        $ctx = stream_context_create(['http' => ['timeout' => 5]]);
        $res = @file_get_contents($url, false, $ctx);
        return is_string($res) ? $res : '';
    }

    private static function rsaJwkToPem(array $jwk): string
    {
        $n = self::base64UrlDecode((string)($jwk['n'] ?? ''));
        $e = self::base64UrlDecode((string)($jwk['e'] ?? ''));
        if ($n === false || $e === false || $n === '' || $e === '') {
            throw new LicenseException('invalid_token', 'Chave RSA JWK incompleta');
        }

        $rsaPubKey = self::asn1Sequence(self::asn1Integer($n) . self::asn1Integer($e));
        $algId = "\x30\x0d\x06\x09\x2a\x86\x48\x86\xf7\x0d\x01\x01\x01\x05\x00";
        $bitString = "\x03" . self::asn1Length(strlen($rsaPubKey) + 1) . "\x00" . $rsaPubKey;
        $spki = self::asn1Sequence($algId . $bitString);

        return "-----BEGIN PUBLIC KEY-----\n" . chunk_split(base64_encode($spki), 64, "\n") . "-----END PUBLIC KEY-----\n";
    }

    private static function asn1Sequence(string $content): string
    {
        return "\x30" . self::asn1Length(strlen($content)) . $content;
    }

    private static function asn1Integer(string $bytes): string
    {
        $bytes = ltrim($bytes, "\x00");
        if ($bytes === '') {
            $bytes = "\x00";
        } elseif (ord($bytes[0]) >= 0x80) {
            $bytes = "\x00" . $bytes;
        }
        return "\x02" . self::asn1Length(strlen($bytes)) . $bytes;
    }

    private static function asn1Length(int $len): string
    {
        if ($len < 0x80) {
            return chr($len);
        }
        $out = '';
        while ($len > 0) {
            $out = chr($len & 0xff) . $out;
            $len >>= 8;
        }
        return chr(0x80 | strlen($out)) . $out;
    }

    private static function base64UrlDecode(string $value): string|false
    {
        $normalized = strtr($value, '-_', '+/');
        $pad = strlen($normalized) % 4;
        if ($pad !== 0) {
            $normalized .= str_repeat('=', 4 - $pad);
        }
        return base64_decode($normalized, true);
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

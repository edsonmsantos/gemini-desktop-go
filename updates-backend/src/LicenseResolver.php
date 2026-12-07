<?php

declare(strict_types=1);

namespace GeminiUpdates;

/**
 * Resolve a licença a partir da requisição, reutilizando o mesmo contrato de
 * identidade de /api/license/verify:
 *
 *   1. `idToken` (Google) — verificado por assinatura; manda sobre o e-mail;
 *   2. `activationCode` + `email`;
 *   3. apenas `email`, quando require_id_token = false.
 *
 * Lança LicenseException nos casos de identidade inválida e devolve null quando
 * a licença simplesmente não existe.
 */
final class LicenseResolver
{
    /**
     * @param array<string,mixed> $payload corpo já decodificado
     * @return array{license:?array,email:string,sub:?string,activationCode:?string}
     */
    public static function resolve(
        array $payload,
        array $config,
        License $licenseService,
        Db $db,
        string $dataDir
    ): array {
        $rawEmail = trim((string)($payload['email'] ?? ''));
        $rawIdToken = trim((string)($payload['idToken'] ?? $payload['id_token'] ?? ''));
        $rawActivationCode = trim((string)($payload['activationCode'] ?? $payload['activation_code'] ?? ''));

        $requireIdToken = (bool)($config['require_id_token'] ?? true);
        $sub = null;
        $activationCode = null;

        if ($rawIdToken !== '') {
            $verified = $licenseService->verifyGoogleIdToken($rawIdToken, $dataDir);
            $sub = $verified['sub'];
            $email = $verified['email'];
            if ($rawEmail !== '' && License::normalizeEmail($rawEmail) !== $email) {
                throw new LicenseException('invalid_token', 'E-mail informado não confere com a conta do token Google');
            }
        } elseif ($rawActivationCode !== '') {
            if ($rawEmail === '') {
                throw new LicenseException('invalid_email', 'Campo email é obrigatório com código de ativação');
            }
            $email = License::normalizeEmail($rawEmail);
            $activationCode = License::normalizeActivationCode($rawActivationCode);
        } elseif ($requireIdToken) {
            throw new LicenseException('invalid_token', 'Informe o código de ativação ou entre com uma conta Google');
        } else {
            if ($rawEmail === '') {
                throw new LicenseException('invalid_email', 'Campo email é obrigatório');
            }
            $email = License::normalizeEmail($rawEmail);
        }

        $license = $db->findLicense($email, $sub);
        if ($license === null) {
            return ['license' => null, 'email' => $email, 'sub' => $sub, 'activationCode' => $activationCode];
        }

        if ($sub !== null && !empty($license['google_sub']) && (string)$license['google_sub'] !== $sub) {
            return ['license' => null, 'email' => $email, 'sub' => $sub, 'activationCode' => $activationCode];
        }

        if ($activationCode !== null) {
            $expected = strtoupper(trim((string)($license['activation_code'] ?? '')));
            if ($expected === '' || !hash_equals($expected, $activationCode)) {
                throw new LicenseException('invalid_activation_code', 'E-mail ou código de ativação inválido');
            }
        }

        return ['license' => $license, 'email' => $email, 'sub' => $sub, 'activationCode' => $activationCode];
    }

    /**
     * Resolve e exige uma licença utilizável (existente e ativa).
     *
     * @param array<string,mixed> $payload
     * @return array<string,mixed> linha da licença
     */
    public static function requireLicensed(
        array $payload,
        array $config,
        License $licenseService,
        Db $db,
        string $dataDir
    ): array {
        $resolved = self::resolve($payload, $config, $licenseService, $db, $dataDir);
        $license = $resolved['license'];
        if ($license === null) {
            throw new LicenseException('not_licensed', 'Licença não encontrada para esta conta');
        }
        $evaluation = License::evaluate($license);
        if (!$evaluation['licensed']) {
            throw new LicenseException($evaluation['reason'], 'Licença não está ativa (' . $evaluation['reason'] . ')');
        }
        return $license;
    }
}

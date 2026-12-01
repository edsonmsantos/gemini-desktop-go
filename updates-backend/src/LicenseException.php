<?php

declare(strict_types=1);

namespace GeminiUpdates;

/** Erro de negócio da validação de licença, com código apropriado para JSON. */
class LicenseException extends \RuntimeException
{
    private string $errorCode;

    public function __construct(string $errorCode, string $message)
    {
        parent::__construct($message);
        $this->errorCode = $errorCode;
    }

    public function errorCode(): string
    {
        return $this->errorCode;
    }

    /** Status HTTP correspondente ao erro. */
    public function httpStatus(): int
    {
        return match ($this->errorCode) {
            'invalid_token', 'expired_token' => 401,
            'server_error' => 500,
            default => 400,
        };
    }
}

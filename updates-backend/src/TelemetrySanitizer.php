<?php

namespace GeminiUpdates;

/**
 * Anonimiza texto antes de ser persistido/exibido na telemetria.
 *
 * Nunca deve chegar ao banco: caminho absoluto do usuário, e-mail, token,
 * chave de API ou trecho longo de conversa. O objetivo é manter o valor de
 * diagnóstico (tipo de erro, mensagem do provedor) sem dado pessoal.
 */
class TelemetrySanitizer
{
    /** Limite de caracteres guardados por mensagem. */
    public const MAX_LEN = 500;

    /** Substitui caminhos absolutos por ~, e-mails, chaves e tokens. */
    public static function sanitize(string $text): string
    {
        $t = trim($text);
        if ($t === '') {
            return '';
        }

        // Remove caracteres de controle (exceto \t e \n) que poluem o banco.
        $t = preg_replace('/[\x00-\x08\x0B\x0C\x0E-\x1F\x7F]/u', '', $t) ?? $t;

        // Chaves/tokens comuns antes de qualquer outra regra.
        $t = preg_replace(
            '/(sk-[A-Za-z0-9_\-]{8,}|AIza[0-9A-Za-z_\-]{20,}|gh[pousr]_[A-Za-z0-9]{10,}|xox[baprs]-[A-Za-z0-9\-]{10,}|Bearer\s+[A-Za-z0-9._\-]{8,})/i',
            '[REDACTED]',
            $t
        ) ?? $t;

        // E-mails.
        $t = preg_replace('/[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}/', '[EMAIL]', $t) ?? $t;

        // Hosts locais antes dos caminhos: http://127.0.0.1:8399/api contém "/api".
        $t = preg_replace('/\b(?:127\.0\.0\.1|localhost|\[::1\])(:\d+)?\b/i', 'local', $t) ?? $t;

        // URLs: preserva o esquema e reduz o resto (o "//" não é caminho).
        $t = preg_replace('#\b((?:https?|wss?|ftp|file):)//\S*#i', '$1<path>', $t) ?? $t;

        // Caminhos absolutos: /home/<user>/... , /Users/<user>/... , C:\Users\<user>\...
        $t = preg_replace('#(/home|/Users)/[^/\s"\']+#', '~', $t) ?? $t;
        $t = preg_replace('#/root(?=/|\s|$)#', '~', $t) ?? $t;
        $t = preg_replace('#[A-Za-z]:\\\\Users\\\\[^\\\\\s"\']+#', '~', $t) ?? $t;

        // Demais caminhos absolutos (incluindo os já reduzidos a ~) viram
        // <path>: preserva o erro, esconde nomes de projeto e arquivos.
        $t = preg_replace('#(?:~|<path>)?/(?:[^\s"\']+/)*[^\s"\']*#', '<path>', $t) ?? $t;

        // Nomes de arquivo com extensão conhecida (reduz variação entre hosts).
        $t = preg_replace('/\b[\w.\-]+\.(go|ts|tsx|js|jsx|py|php|json|md|css|html|sql|ya?ml|sh)\b/', '<file>', $t) ?? $t;

        // Colapsa espaços e corta.
        $t = preg_replace('/\s+/u', ' ', $t) ?? $t;
        if (mb_strlen($t) > self::MAX_LEN) {
            $t = mb_substr($t, 0, self::MAX_LEN) . '…';
        }
        return $t;
    }

    /**
     * Fingerprint estável para agrupar o mesmo erro entre dispositivos.
     * Normaliza partes que variam entre ocorrências (números, IDs, caminhos,
     * nomes de arquivo) para que variações caiam no mesmo grupo.
     */
    public static function fingerprint(string $kind, string $sanitized): string
    {
        $base = strtolower(trim($kind)) . '|' . strtolower(trim($sanitized));
        // UUIDs e hashes longos.
        $base = preg_replace('/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/i', '<uuid>', $base) ?? $base;
        $base = preg_replace('/\b[0-9a-f]{16,}\b/i', '<hex>', $base) ?? $base;
        // Nomes de arquivo com extensão e caminhos (~/a/b.go, <path>/x.ts).
        $base = preg_replace('#(?:~|<path>)?(?:/[^\s"\'`:]+)+#', '<path>', $base) ?? $base;
        $base = preg_replace('/\b[\w.\-]+\.(go|ts|tsx|js|jsx|py|php|json|md|css|html|sql|ya?ml|sh)\b/', '<file>', $base) ?? $base;
        // Números e sequências alfanuméricas longas.
        $base = preg_replace('/\d+/', 'N', $base) ?? $base;
        $base = preg_replace('/\s+/', ' ', $base) ?? $base;
        return substr(hash('sha256', $base), 0, 32);
    }

    /** Normaliza o tipo de evento para um conjunto fechado de valores. */
    public static function kind(string $kind): string
    {
        $k = strtolower(trim($kind));
        $allowed = [
            'agent_error', 'llm_error', 'update_error', 'license_error',
            'mcp_error', 'tool_error', 'crash', 'startup', 'other',
        ];
        return in_array($k, $allowed, true) ? $k : 'other';
    }
}

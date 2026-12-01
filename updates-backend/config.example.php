<?php
// Configurações do servidor de atualização do Gemini Desktop
return [
    // Token secreto para publicação e desativação de releases (Header X-Update-Token)
    // Gere com: openssl rand -hex 32
    'token' => 'CHANGE_ME_SECRET_TOKEN',

    // Diretório de dados (banco SQLite e binários baixáveis)
    'data_dir' => __DIR__ . '/data',

    // Caminho do banco SQLite
    'db_path' => __DIR__ . '/data/updates.db',

    // Chave privada Ed25519 (base64, 64 bytes) usada para assinar recibos de
    // licença. Gere com: php -r 'echo base64_encode(sodium_crypto_sign_keypair());'
    // (a segunda metade do par é a chave privada). O deploy-backend.sh gera
    // automaticamente e imprime a chave pública para embutir no app.
    'license_signing_key' => '',

    // Janela de funcionamento offline aceita pelo aplicativo, em horas.
    // 0 = exige validação online em toda abertura.
    'offline_grace_hours' => 72,

    // Hash da senha do painel (/admin). Gere com:
    // php -r 'echo password_hash("sua-senha", PASSWORD_DEFAULT), PHP_EOL;'
    'admin_password_hash' => '',
];

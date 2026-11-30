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
];

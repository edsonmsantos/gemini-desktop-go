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

    // Exige e valida o ID token Google (RS256/JWKS) em /api/license/verify.
    'require_id_token' => true,

    // Exige o deviceId no /api/license/verify. Coloque false APENAS durante a
    // migração: clientes antigos não enviam o campo e continuam licenciados,
    // porém sem controle de dispositivos. Volte para true quando todos
    // estiverem atualizados.
    'require_device_id' => true,

    // Telemetria de saúde dos clientes (heartbeat + erros anonimizados).
    // O cliente pode desativar em Configurações → Diagnóstico anônimo.
    'telemetry_enabled' => true,

    // Versão mínima recomendada (opcional). O heartbeat informa o cliente.
    'min_supported_version' => '',

    // Se true, rejeita ID tokens cujo campo exp já tenha vencido.
    // Mantido false por padrão pois o keyring do agy pode manter o id_token
    // inicial enquanto renova apenas o access_token em segundo plano.
    'strict_token_exp' => false,

    // Hash da senha do painel (/admin). Gere com:
    // php -r 'echo password_hash("sua-senha", PASSWORD_DEFAULT), PHP_EOL;'
    'admin_password_hash' => '',

    // ---------------------------------------------------------------- Tokens Stivetec
    // Modo opcional: o cliente recebe uma chave própria do gateway de IA e fala
    // direto com ele. NÃO substitui os motores existentes (ACP, chave própria).

    // Habilita a emissão de credenciais em /api/llm/credentials.
    'llm_enabled' => true,

    // Base URL do gateway, vista pelo BACKEND (gestão, sempre loopback).
    'omniroute_base_url' => 'http://127.0.0.1:20128',

    // Token de serviço interno do OmniRoute. A gestão (/api/*) só é aceita em
    // loopback; este token é a segunda barreira. Prefira o arquivo (0600).
    'omniroute_service_token' => '',
    'omniroute_service_token_file' => '',

    // Base URL pública que o CLIENTE usa (inferência direta, /v1).
    'llm_public_base_url' => 'https://llm.stivetec.com/v1',

    // Limite INTERNO por plano, em DÓLAR por mês (0 = sem limite).
    // O usuário nunca vê estes valores — a UI mostra apenas tokens. Como
    // modelos gratuitos custam zero, o mesmo teto rende muito mais quando o
    // roteamento escolhe bem.
    'llm_plan_cost_limit_free' => 0.50,
    'llm_plan_cost_limit_essencial' => 2.50,
    'llm_plan_cost_limit_pro' => 5.00,

    // Combo do gateway usado por plano.
    'llm_combo_free' => 'stv/eco',
    'llm_combo_essencial' => 'stv/eco',
    'llm_combo_pro' => 'stv/pro',

    // Modelo padrão entregue ao cliente por plano. O app usa esse ID quando o
    // usuário ainda não escolheu um modelo. Precedência do valor efetivo:
    // painel admin (tabela llm_plan_settings) > estas chaves > hardcoded.
    'llm_default_model_free' => 'deepseek/deepseek-flash',
    'llm_default_model_essencial' => 'deepseek/deepseek-flash',
    'llm_default_model_pro' => 'deepseek/deepseek-v4-pro',
];

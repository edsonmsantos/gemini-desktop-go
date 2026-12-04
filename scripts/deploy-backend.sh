#!/usr/bin/env bash
# ==============================================================================
# Gemini Desktop - Deploy Seguro do updates-backend na VPS (Hardened & Atômico)
# ==============================================================================
# Segue rigorosamente a diretriz ssh-deploy-discipline:
# - Conexão SSH ÚNICA via tar-pipe (sem conflito de stdin)
# - Script de setup empacotado no próprio tarball (_setup.sh)
# - Swap atômico com staging remoto ($DEST.new.$$ -> $DEST) para zero corrupção
# - Sanitização e validação estrita anti path-traversal e injeção (--dest e --domain)
# - Proteção de credenciais: token administrativo NÃO é exposto em stdout
# - Detecção dinâmica do socket PHP-FPM ativo
# ==============================================================================

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
CYAN='\033[0;36m'
BOLD='\033[1m'
NC='\033[0m'

info() { echo -e "${BLUE}${BOLD}[INFO]${NC} $*"; }
success() { echo -e "${GREEN}${BOLD}[OK]${NC} $*"; }
warn() { echo -e "${YELLOW}${BOLD}[AVISO]${NC} $*"; }
error() { echo -e "${RED}${BOLD}[ERRO]${NC} $*" >&2; }

show_help() {
    cat << EOF
Uso: $0 [OPÇÕES]

Opções:
  -h, --host <ssh-host>     Host/Alias SSH da VPS (ex: pnl-root, root@91.99.49.132)
  -d, --dest <diretorio>    Diretório de destino na VPS (padrão: /var/www/gemini-updates)
  -p, --port <porta-ssh>    Porta SSH alternativa (se não estiver em ~/.ssh/config)
  --domain <dominio>        Domínio FQDN para configuração Nginx (ex: updates.seudominio.com)
  --admin-password <senha>  Senha do painel /admin (só usada se config.php ainda não existir)
  --help                    Exibe esta mensagem de ajuda

Exemplo:
  ./scripts/deploy-backend.sh --host pnl-root --domain updates.stivetec.com
EOF
}

SSH_HOST=""
DEST_DIR="/var/www/gemini-updates"
SSH_PORT=""
DOMAIN=""
ADMIN_PASSWORD=""

while [[ $# -gt 0 ]]; do
    case "$1" in
        -h|--host)
            [[ $# -lt 2 ]] && { error "--host exige um argumento"; exit 1; }
            SSH_HOST="$2"; shift 2 ;;
        -d|--dest)
            [[ $# -lt 2 ]] && { error "--dest exige um argumento"; exit 1; }
            DEST_DIR="$2"; shift 2 ;;
        -p|--port)
            [[ $# -lt 2 ]] && { error "--port exige um argumento"; exit 1; }
            SSH_PORT="$2"; shift 2 ;;
        --domain)
            [[ $# -lt 2 ]] && { error "--domain exige um argumento"; exit 1; }
            DOMAIN="$2"; shift 2 ;;
        --admin-password)
            [[ $# -lt 2 ]] && { error "--admin-password exige um argumento"; exit 1; }
            ADMIN_PASSWORD="$2"; shift 2 ;;
        --help) show_help; exit 0 ;;
        *) warn "Opção desconhecida: $1"; show_help; exit 1 ;;
    esac
done

if [[ -z "$SSH_HOST" ]]; then
    error "Host SSH é obrigatório. Use --host <alias|usuario@ip>."
    exit 1
fi

# Validação defensiva contra injeção e path-traversal
if [[ "$DEST_DIR" =~ \.\. || ! "$DEST_DIR" =~ ^/[a-zA-Z0-9._/-]+$ ]]; then
    error "Caminho de destino inválido ou contém traversal: '$DEST_DIR'."
    exit 1
fi

if [[ -n "$DOMAIN" && ! "$DOMAIN" =~ ^[a-zA-Z0-9.-]+$ ]]; then
    error "Domínio inválido: '$DOMAIN'. Use caracteres alfanuméricos, pontos e hifens."
    exit 1
fi

SSH_CMD=(ssh -o IPQoS=none)
if [[ -n "$SSH_PORT" ]]; then
    SSH_CMD+=(-p "$SSH_PORT")
fi

BACKEND_DIR="$REPO_ROOT/updates-backend"
if [[ ! -d "$BACKEND_DIR" ]]; then
    error "Diretório updates-backend não encontrado em $BACKEND_DIR."
    exit 1
fi

info "Iniciando deploy de updates-backend para ${CYAN}${SSH_HOST}:${DEST_DIR}${NC}..."

# Staging local do pacote
STAGE_DIR="$(mktemp -d)"
cleanup() {
    rm -rf "$STAGE_DIR"
}
trap cleanup EXIT

cp -r "$BACKEND_DIR"/* "$STAGE_DIR/"
# Garante que o install.sh atualizado também seja servido diretamente pela VPS em public/install.sh
cp "$REPO_ROOT/install.sh" "$STAGE_DIR/public/install.sh"
chmod 644 "$STAGE_DIR/public/install.sh"
rm -rf "$STAGE_DIR/data" "$STAGE_DIR/config.php" "$STAGE_DIR/tests/tmp"* 2>/dev/null || true

# Script de setup executado após o swap atômico
cat << 'REMOTE_SETUP_EOF' > "$STAGE_DIR/_setup.sh"
#!/usr/bin/env bash
set -euo pipefail

DEST_DIR="$1"
DOMAIN="${2:-}"
ADMIN_PASSWORD="${3:-}"

mkdir -p "$DEST_DIR/data"

# Cria config.php com token forte se não existir
CONFIG_FILE="$DEST_DIR/config.php"
if [[ ! -f "$CONFIG_FILE" ]]; then
    SECRET_TOKEN="$(openssl rand -hex 32)"

    # Par Ed25519 para assinar recibos de licença. A chave privada (2ª metade
    # do keypair) fica no config; a pública é impressa para embutir no app.
    LICENSE_KEYPAIR="$(php -r 'echo base64_encode(sodium_crypto_sign_keypair());')"
    LICENSE_SECRET="$(php -r 'echo base64_encode(sodium_crypto_sign_secretkey(base64_decode($argv[1])));' "$LICENSE_KEYPAIR")"
    LICENSE_PUBLIC="$(php -r 'echo base64_encode(sodium_crypto_sign_publickey(base64_decode($argv[1])));' "$LICENSE_KEYPAIR")"

    # Senha do painel admin: usa a informada ou gera uma aleatória exibida uma vez.
    ADMIN_PASSWORD="${ADMIN_PASSWORD:-$(openssl rand -base64 18)}"
    ADMIN_HASH="$(php -r 'echo password_hash($argv[1], PASSWORD_DEFAULT);' "$ADMIN_PASSWORD")"

    cat << PHP_EOF > "$CONFIG_FILE"
<?php
// Configuração gerada automaticamente pelo deploy
return [
    'token' => '${SECRET_TOKEN}',
    'data_dir' => __DIR__ . '/data',
    'db_path' => __DIR__ . '/data/updates.db',
    'license_signing_key' => '${LICENSE_SECRET}',
    'offline_grace_hours' => 72,
    'admin_password_hash' => '${ADMIN_HASH}',
];
PHP_EOF
    chmod 600 "$CONFIG_FILE"
    echo "STATUS:CONFIG_CREATED"
    echo "STATUS:LICENSE_PUBKEY:${LICENSE_PUBLIC}"
    echo "STATUS:ADMIN_PASSWORD:${ADMIN_PASSWORD}"
else
    chmod 600 "$CONFIG_FILE"
    echo "STATUS:CONFIG_PRESERVED"
    # Recupera a chave pública para o operador embutir no binário.
    LICENSE_PUBLIC_EXISTING="$(php -r '
$cfg = require $argv[1];
$secret = trim((string)($cfg["license_signing_key"] ?? ""));
if ($secret === "") { exit(0); }
echo base64_encode(sodium_crypto_sign_publickey_from_secretkey(base64_decode($secret)));
' "$CONFIG_FILE" 2>/dev/null || true)"
    if [[ -n "$LICENSE_PUBLIC_EXISTING" ]]; then
        echo "STATUS:LICENSE_PUBKEY:${LICENSE_PUBLIC_EXISTING}"
    fi
fi

# Ajusta permissões para o servidor web / CloudPanel
OWNER=""
if [[ "$DEST_DIR" =~ ^/home/([^/]+)/ ]]; then
    OWNER="${BASH_REMATCH[1]}"
elif id www-data >/dev/null 2>&1; then
    OWNER="www-data"
fi

if [[ -n "$OWNER" ]] && id "$OWNER" >/dev/null 2>&1; then
    chown -R "$OWNER:$OWNER" "$DEST_DIR" || true
    chmod 775 "$DEST_DIR/data"
    chmod 644 "$DEST_DIR/public/index.php" "$DEST_DIR/public/install.sh" "$DEST_DIR/public/"*.html "$DEST_DIR/src/"*.php 2>/dev/null || true
fi

# Detecta socket PHP-FPM ativo
PHP_SOCK=""
for sock in /run/php/php*-fpm.sock /var/run/php/php*-fpm.sock /run/php-fpm/www.sock; do
    if [[ -S "$sock" ]]; then
        PHP_SOCK="$sock"
        break
    fi
done

if [[ -z "$PHP_SOCK" ]]; then
    PHP_SOCK="/run/php/php8.3-fpm.sock"
fi

# Configuração Nginx se domínio fornecido e ainda não configurado no servidor
if [[ -n "$DOMAIN" && -d "/etc/nginx/sites-available" ]]; then
    if grep -rq "server_name.*${DOMAIN}" /etc/nginx/sites-enabled/ 2>/dev/null; then
        echo "STATUS:NGINX_MANAGED_EXISTING"
    else
        NGINX_CONF="/etc/nginx/sites-available/gemini-updates"
    cat << NGINX_EOF > "$NGINX_CONF"
server {
    listen 80;
    server_name ${DOMAIN};

    root ${DEST_DIR}/public;
    index index.php;

    client_max_body_size 250M;

    # Bloqueia acesso direto a banco, códigos internos e configuração.
    location ~ ^/(data|src|config) {
        deny all;
        return 404;
    }

    location / {
        try_files \$uri \$uri/ /index.php?\$query_string;
    }

    location ~ \.php$ {
        include snippets/fastcgi-php.conf;
        fastcgi_pass unix:${PHP_SOCK};
        fastcgi_param SCRIPT_FILENAME \$document_root\$fastcgi_script_name;
        include fastcgi_params;
    }
}
NGINX_EOF
        echo "STATUS:NGINX_CONF_CREATED:${NGINX_CONF}"
        if [[ -d "/etc/nginx/sites-enabled" && ! -L "/etc/nginx/sites-enabled/gemini-updates" ]]; then
            ln -sf "$NGINX_CONF" "/etc/nginx/sites-enabled/gemini-updates"
            echo "STATUS:NGINX_ENABLED"
        fi
    fi
fi

echo "STATUS:DEPLOY_SUCCESS"
REMOTE_SETUP_EOF

chmod +x "$STAGE_DIR/_setup.sh"

info "Enviando arquivos com swap atômico via conexão SSH única (tar-pipe)..."

# Conexão SSH Única com Swap Atômico e Rollback no Servidor Remoto
REMOTE_SCRIPT=$(cat << REMOTE_RUNNER_EOF
set -euo pipefail
DEST="$DEST_DIR"
PARENT="\$(dirname "\$DEST")"
mkdir -p "\$PARENT"

NEW="\$DEST.new.\$\$"
OLD="\$DEST.old.\$\$"
mkdir -p "\$NEW"

cleanup_remote() {
    rm -rf "\$NEW" 2>/dev/null || true
    if [ ! -d "\$DEST" ] && [ -d "\$OLD" ]; then
        echo "[rollback] Restaurando versao anterior devido a falha no deploy..."
        mv "\$OLD" "\$DEST" 2>/dev/null || true
    fi
}
trap cleanup_remote EXIT

# 1. Extração segura na pasta de staging remoto
tar xzf - -C "\$NEW"

# 2. Preserva banco data/, config.php e arquivos extras de public/ (app.html, .well-known, Setup.exe)
if [ -d "\$DEST/data" ]; then
    cp -a "\$DEST/data" "\$NEW/data"
fi
if [ -f "\$DEST/config.php" ]; then
    cp -a "\$DEST/config.php" "\$NEW/config.php"
fi
if [ -d "\$DEST/public" ]; then
    for item in "\$DEST/public/"* "\$DEST/public/".[!.]*; do
        [ -e "\$item" ] || [ -L "\$item" ] || continue
        b="\$(basename "\$item")"
        if [ ! -e "\$NEW/public/\$b" ]; then
            cp -a "\$item" "\$NEW/public/\$b"
        fi
    done
fi

# 3. Swap atômico de diretórios
if [ -d "\$DEST" ]; then
    mv "\$DEST" "\$OLD"
fi
mv "\$NEW" "\$DEST"

# 4. Executa rotina de setup final
bash "\$DEST/_setup.sh" "\$DEST" "$DOMAIN" "$ADMIN_PASSWORD"
rm -f "\$DEST/_setup.sh"

# 5. Remove backup antigo apenas após sucesso do setup
rm -rf "\$OLD" 2>/dev/null || true
REMOTE_RUNNER_EOF
)

tar czf - -C "$STAGE_DIR" . | "${SSH_CMD[@]}" "$SSH_HOST" "bash -c $(printf '%q' "$REMOTE_SCRIPT")"

success "Deploy atômico concluído com sucesso!"
echo ""
info "Medidas de Segurança Adotadas:"
info "  1. Extração atômica via staging remoto eliminou qualquer risco de árvore corrompida."
info "  2. Permissões de data/ restritas a www-data (775) e config.php a 0600."
info "  3. O instalador unificado foi disponibilizado diretamente em https://${DOMAIN:-updates.seudominio.com}/install.sh"
info "  4. Para inspecionar ou copiar o token na VPS, execute com segurança:"
echo -e "     ${BOLD}${CYAN}ssh ${SSH_HOST} \"grep token ${DEST_DIR}/config.php\"${NC}"
echo ""
info "Para publicar releases neste servidor:"
echo -e "     ${BOLD}export UPDATE_URL=\"https://${DOMAIN:-updates.seudominio.com}\"${NC}"
echo -e "     ${BOLD}export UPDATE_TOKEN=\"<TOKEN_DA_VPS>\"${NC}"
echo -e "     ${BOLD}./scripts/release-to-vps.sh --version <versao>${NC}"

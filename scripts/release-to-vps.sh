#!/usr/bin/env bash
# ==============================================================================
# Gemini Desktop - Script de Build & Publicação Direta na VPS (Hardened)
# ==============================================================================
# 1. Compila o frontend (tsc + vite)
# 2. Compila os binários nativos (Linux e Windows x86-64)
# 3. Calcula hashes SHA-256 e gera o manifesto
# 4. Publica os binários com --form-string (proteção contra @-upload) e captura de erros HTTP
# 5. Valida a disponibilidade da versão recém-publicada via /api/latest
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
  -v, --version <semver>   Versão da release (ex: 0.5.1). Padrão: lê de wails.json
  -u, --url <endpoint>     URL base do servidor de updates (ex: https://updates.seudominio.com)
                           (Padrão: lê GEMINI_DESKTOP_UPDATE_URL ou UPDATE_URL)
  -t, --token <token>      Token secreto de publicação (Header X-Update-Token)
                           (Padrão: lê UPDATE_TOKEN)
  -n, --notes <texto>      Notas da versão
  -c, --channel <canal>    Canal de distribuição: 'stable', 'dev' ou 'auto' (padrão: auto)
  --skip-build             Pula compilação e publica binários existentes em build/bin/
  --skip-public            Não envia instalador/landing via SSH para public/ na VPS
  --ssh-host <host>        Host SSH da VPS para atualizar public/ (padrão: VPS_SSH_HOST ou pnl-root)
  --dest <diretorio>       Diretório do backend na VPS (padrão: /home/stivetec-gemini/htdocs/gemini.stivetec.com)
  --linux-only             Compila e publica apenas a versão Linux
  --windows-only           Compila e publica apenas a versão Windows
  -h, --help               Exibe esta mensagem de ajuda

Exemplo:
  export UPDATE_URL="https://updates.meuservidor.com"
  export UPDATE_TOKEN="meu_token_secreto_64_chars"
  ./scripts/release-to-vps.sh --version 0.5.1 --notes "Correções de estabilidade"
EOF
}

VERSION=""
ENDPOINT="${GEMINI_DESKTOP_UPDATE_URL:-${UPDATE_URL:-}}"
TOKEN="${UPDATE_TOKEN:-}"
NOTES="Release de produção"
CHANNEL="auto"
RESOLVE_IP="${GEMINI_DESKTOP_RESOLVE_IP:-}"
SKIP_BUILD=0
SKIP_PUBLIC=0
SSH_HOST="${VPS_SSH_HOST:-pnl-root}"
DEST_DIR="${VPS_DEST_DIR:-/home/stivetec-gemini/htdocs/gemini.stivetec.com}"
TARGET_LINUX=1
TARGET_WINDOWS=1

while [[ $# -gt 0 ]]; do
    case "$1" in
        -v|--version)
            [[ $# -lt 2 ]] && { error "--version exige um argumento"; exit 1; }
            VERSION="$2"; shift 2 ;;
        -u|--url)
            [[ $# -lt 2 ]] && { error "--url exige um argumento"; exit 1; }
            ENDPOINT="$2"; shift 2 ;;
        -t|--token)
            [[ $# -lt 2 ]] && { error "--token exige um argumento"; exit 1; }
            TOKEN="$2"; shift 2 ;;
        -n|--notes)
            [[ $# -lt 2 ]] && { error "--notes exige um argumento"; exit 1; }
            NOTES="$2"; shift 2 ;;
        -c|--channel)
            [[ $# -lt 2 ]] && { error "--channel exige um argumento"; exit 1; }
            CHANNEL="$2"; shift 2 ;;
        --resolve-ip)
            [[ $# -lt 2 ]] && { error "--resolve-ip exige um IP (ex: 91.99.49.132)"; exit 1; }
            RESOLVE_IP="$2"; shift 2 ;;
        --skip-build) SKIP_BUILD=1; shift ;;
        --skip-public) SKIP_PUBLIC=1; shift ;;
        --ssh-host)
            [[ $# -lt 2 ]] && { error "--ssh-host exige um argumento"; exit 1; }
            SSH_HOST="$2"; shift 2 ;;
        --dest)
            [[ $# -lt 2 ]] && { error "--dest exige um argumento"; exit 1; }
            DEST_DIR="$2"; shift 2 ;;
        --linux-only)
            TARGET_LINUX=1
            TARGET_WINDOWS=0
            shift ;;
        --windows-only)
            TARGET_WINDOWS=1
            TARGET_LINUX=0
            shift ;;
        -h|--help) show_help; exit 0 ;;
        *) warn "Opção desconhecida: $1"; show_help; exit 1 ;;
    esac
done

if [[ "$TARGET_LINUX" -eq 0 && "$TARGET_WINDOWS" -eq 0 ]]; then
    error "Nenhum alvo de compilação selecionado. Não combine --linux-only com --windows-only."
    exit 1
fi

cd "$REPO_ROOT"

# 1. Resolve Versão
if [[ -z "$VERSION" ]]; then
    if [[ -f "$REPO_ROOT/wails.json" ]]; then
        VERSION="$(grep -o '"productVersion": *"[^"]*"' "$REPO_ROOT/wails.json" | cut -d'"' -f4)"
    fi
fi

if [[ -z "$VERSION" ]]; then
    error "Versão não informada e não pôde ser detectada em wails.json. Use --version x.y.z."
    exit 1
fi

# Validação estrita do semver
if [[ ! "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.-]+)?$ ]]; then
    error "Formato de versão semver inválido: '$VERSION'. Ex: 0.5.1 ou 0.5.1-dev.1"
    exit 1
fi

# 2. Validações prévias de conexão
if [[ -z "$ENDPOINT" ]]; then
    error "URL do servidor de atualização não informada. Passe via --url ou exporte UPDATE_URL."
    exit 1
fi

if [[ -z "$TOKEN" ]]; then
    error "Token de publicação não informado. Passe via --token ou exporte UPDATE_TOKEN."
    exit 1
fi

ENDPOINT="${ENDPOINT%/}"

CURL_EXTRA_ARGS=()
if [[ -n "$RESOLVE_IP" ]]; then
    HOST_NAME="$(echo "$ENDPOINT" | sed -E 's#^https?://([^:/]+).*#\1#')"
    CURL_EXTRA_ARGS+=(--resolve "${HOST_NAME}:443:${RESOLVE_IP}" -k)
fi

# 3. Determina Canal
if [[ "$CHANNEL" == "auto" ]]; then
    if [[ "$VERSION" =~ - ]]; then
        CHANNEL="dev"
    else
        CHANNEL="stable"
    fi
fi

info "Iniciando processo de release para Gemini Desktop ${BOLD}v${VERSION}${NC} [Canal: ${BOLD}${CHANNEL}${NC}]"
info "Servidor de destino: ${CYAN}${ENDPOINT}${NC}"

mkdir -p "$REPO_ROOT/build/bin"

# 3.5. Validação fail-closed da chave pública Ed25519 embutida
PUBKEY_FILE="$REPO_ROOT/internal/license/pubkey.txt"
if [[ ! -f "$PUBKEY_FILE" ]]; then
    error "Chave pública de licença ausente: $PUBKEY_FILE"
    exit 1
fi
PUBKEY_VAL="$(tr -d '[:space:]' < "$PUBKEY_FILE")"
if [[ -z "$PUBKEY_VAL" || "$PUBKEY_VAL" == "PLACEHOLDER_NAO_CONFIGURADA" ]]; then
    error "internal/license/pubkey.txt contém placeholder ou está vazio. Preencha a chave pública Ed25519 da VPS antes do build."
    exit 1
fi
if ! command -v base64 >/dev/null 2>&1 || [[ "$(printf '%s' "$PUBKEY_VAL" | base64 -d 2>/dev/null | wc -c)" -ne 32 ]]; then
    error "internal/license/pubkey.txt inválido: deve decodificar para exatamente 32 bytes (Ed25519)."
    exit 1
fi
success "Chave pública Ed25519 validada (${PUBKEY_VAL:0:12}...)"

# 4. Compilação (se não for pulada)
if [[ "$SKIP_BUILD" -eq 0 ]]; then
    info "Compilando frontend Vite + React..."
    (cd "$REPO_ROOT/frontend" && npm run build)

    WAILS_BIN="$(command -v wails || echo "$HOME/go/bin/wails")"
    if [[ ! -x "$WAILS_BIN" ]]; then
        error "Wails CLI não encontrado em $WAILS_BIN."
        exit 1
    fi

    if [[ "$TARGET_LINUX" -eq 1 ]]; then
        info "Compilando executável nativo Linux (x86-64)..."
        "$WAILS_BIN" build -ldflags "-X geminidesktop-go/internal/updater.AppVersion=$VERSION"
        cp "$REPO_ROOT/build/bin/geminidesktop-go" "$REPO_ROOT/build/bin/geminidesktop-go-linux-amd64"
        success "Linux binário compilado: build/bin/geminidesktop-go-linux-amd64"
    fi

    if [[ "$TARGET_WINDOWS" -eq 1 ]]; then
        info "Compilando executável nativo Windows (x86-64 com WebView2)..."
        if command -v x86_64-w64-mingw32-gcc >/dev/null 2>&1; then
            CC=x86_64-w64-mingw32-gcc "$WAILS_BIN" build -platform windows/amd64 -ldflags "-X geminidesktop-go/internal/updater.AppVersion=$VERSION"
        else
            info "MinGW ausente; compilando Windows via Go WebView2Loader (pure-Go)..."
            "$WAILS_BIN" build -platform windows/amd64 -ldflags "-X geminidesktop-go/internal/updater.AppVersion=$VERSION"
        fi
        success "Windows binário compilado: build/bin/geminidesktop-go.exe"
        if command -v makensis >/dev/null 2>&1 && [[ -x "$SCRIPT_DIR/build-windows-installer.sh" ]]; then
            info "Gerando instalador NSIS (v$VERSION)..."
            "$SCRIPT_DIR/build-windows-installer.sh" --version "$VERSION" --skip-build
        else
            warn "makensis não encontrado; instalador Windows (.exe Setup) não foi regerado."
        fi
    fi
else
    # Valida presença dos binários existentes
    if [[ "$TARGET_LINUX" -eq 1 && ! -f "$REPO_ROOT/build/bin/geminidesktop-go-linux-amd64" ]]; then
        error "Modo --skip-build ativo mas build/bin/geminidesktop-go-linux-amd64 não existe."
        exit 1
    fi
    if [[ "$TARGET_WINDOWS" -eq 1 && ! -f "$REPO_ROOT/build/bin/geminidesktop-go.exe" ]]; then
        error "Modo --skip-build ativo mas build/bin/geminidesktop-go.exe não existe."
        exit 1
    fi
fi

# 5. Geração e Verificação de Checksums
info "Gerando hashes SHA-256 dos binários..."
cd "$REPO_ROOT/build/bin"
rm -f SHA256SUMS
if [[ "$TARGET_LINUX" -eq 1 && -f "geminidesktop-go-linux-amd64" ]]; then
    sha256sum geminidesktop-go-linux-amd64 >> SHA256SUMS
fi
if [[ "$TARGET_WINDOWS" -eq 1 && -f "geminidesktop-go.exe" ]]; then
    sha256sum geminidesktop-go.exe >> SHA256SUMS
fi
cat SHA256SUMS
cd "$REPO_ROOT"

# 6. Publicação no updates-backend com tratamento seguro de erros HTTP
publish_binary() {
    local os="$1"
    local arch="$2"
    local file="$3"

    if [[ ! -f "$file" ]]; then
        error "Arquivo binário não encontrado: $file"
        exit 1
    fi

    local size
    size="$(wc -c < "$file" | tr -d ' ')"
    local sha
    sha="$(sha256sum "$file" | cut -d' ' -f1)"

    info "Enviando $os/$arch ($size bytes, sha: ${sha:0:12}...) para $ENDPOINT/api/publish..."

    local tmp_resp
    tmp_resp="$(mktemp)"
    local http_code
    http_code="$(curl -s ${CURL_EXTRA_ARGS[@]+"${CURL_EXTRA_ARGS[@]}"} -w "%{http_code}" -o "$tmp_resp" -X POST "$ENDPOINT/api/publish" \
        -H "X-Update-Token: $TOKEN" \
        --form-string "app=geminidesktop" \
        --form-string "os=$os" \
        --form-string "arch=$arch" \
        --form-string "version=$VERSION" \
        --form-string "notes=$NOTES" \
        -F "file=@$file")"

    local resp_body
    resp_body="$(cat "$tmp_resp")"
    rm -f "$tmp_resp"

    if [[ "$http_code" -lt 200 || "$http_code" -ge 300 ]]; then
        error "Falha na publicação ($os/$arch) [HTTP $http_code]: $resp_body"
        exit 1
    fi

    success "Publicado com sucesso ($os/$arch): $resp_body"
}

if [[ "$TARGET_LINUX" -eq 1 ]]; then
    publish_binary "linux" "amd64" "$REPO_ROOT/build/bin/geminidesktop-go-linux-amd64"
fi

if [[ "$TARGET_WINDOWS" -eq 1 ]]; then
    publish_binary "windows" "amd64" "$REPO_ROOT/build/bin/geminidesktop-go.exe"
fi

# 6.5. Sincroniza arquivos públicos (install.sh, Setup NSIS e landing app.html) em 1 conexão SSH
SETUP_NAME="GeminiDesktop-Setup-${VERSION}.exe"
SETUP_FILE="$REPO_ROOT/build/bin/${SETUP_NAME}"
LANDING_LOCAL="$REPO_ROOT/../site-geminidesktop/index.html"
if [[ ! -f "$LANDING_LOCAL" ]]; then
    LANDING_LOCAL="$REPO_ROOT/updates-backend/public/app.html"
fi

if [[ "$TARGET_WINDOWS" -eq 1 && -f "$SETUP_FILE" ]]; then
    for lf in "$REPO_ROOT/../site-geminidesktop/index.html" "$REPO_ROOT/updates-backend/public/app.html"; do
        if [[ -f "$lf" ]]; then
            sed -i -E "s/GeminiDesktop-Setup(-[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?)?\.exe/${SETUP_NAME}/g" "$lf"
        fi
    done
fi

if [[ "$SKIP_PUBLIC" -eq 0 && -n "$SSH_HOST" ]]; then
    if [[ "$DEST_DIR" =~ \.\. || ! "$DEST_DIR" =~ ^/[a-zA-Z0-9._/-]+$ ]]; then
        error "Caminho --dest inválido: '$DEST_DIR'"
        exit 1
    fi

    PUB_STAGE="$(mktemp -d)"
    chmod 755 "$PUB_STAGE"
    trap 'rm -rf "$PUB_STAGE"' EXIT

    STAGE_FILES=("install.sh")
    cp "$REPO_ROOT/install.sh" "$PUB_STAGE/install.sh"
    chmod 644 "$PUB_STAGE/install.sh"

    HAS_SETUP=0
    if [[ "$TARGET_WINDOWS" -eq 1 && -f "$SETUP_FILE" ]]; then
        cp "$SETUP_FILE" "$PUB_STAGE/$SETUP_NAME"
        chmod 644 "$PUB_STAGE/$SETUP_NAME"
        STAGE_FILES+=("$SETUP_NAME")
        HAS_SETUP=1
    elif [[ "$TARGET_WINDOWS" -eq 1 ]]; then
        warn "Instalador $SETUP_FILE não encontrado; mantendo o Setup atual na VPS."
    fi

    if [[ -f "$LANDING_LOCAL" ]]; then
        cp "$LANDING_LOCAL" "$PUB_STAGE/app.html"
        chmod 644 "$PUB_STAGE/app.html"
        STAGE_FILES+=("app.html")
    fi

    REMOTE_PUB_SCRIPT=$(cat << REMOTE_PUB_EOF
set -euo pipefail
PUB="${DEST_DIR}/public"
mkdir -p "\$PUB"
tar xzf - --no-same-owner --no-same-permissions -C "\$PUB"
chmod 755 "\$PUB"
if [ "$HAS_SETUP" -eq 1 ]; then
    ln -sfn "${SETUP_NAME}" "\$PUB/GeminiDesktop-Setup.exe"
fi
if [ "$HAS_SETUP" -eq 1 ] && [ -f "\$PUB/app.html" ]; then
    sed -i -E "s/GeminiDesktop-Setup(-[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?)?\.exe/${SETUP_NAME}/g" "\$PUB/app.html"
fi
OWNER=""
if [[ "$DEST_DIR" =~ ^/home/([^/]+)/ ]]; then
    OWNER="\${BASH_REMATCH[1]}"
fi
if [ -n "\$OWNER" ] && id "\$OWNER" >/dev/null 2>&1; then
    chown "\$OWNER:\$OWNER" "\$PUB"
    chown -h "\$OWNER:\$OWNER" "\$PUB/install.sh" 2>/dev/null || true
    [ -f "\$PUB/app.html" ] && chown "\$OWNER:\$OWNER" "\$PUB/app.html" || true
    if [ "$HAS_SETUP" -eq 1 ]; then
        chown "\$OWNER:\$OWNER" "\$PUB/${SETUP_NAME}"
        chown -h "\$OWNER:\$OWNER" "\$PUB/GeminiDesktop-Setup.exe"
    fi
fi
REMOTE_PUB_EOF
)
    info "Atualizando public/ na VPS (${SSH_HOST}:${DEST_DIR}/public) em conexão única..."
    tar czf - -C "$PUB_STAGE" "${STAGE_FILES[@]}" | ssh -o IPQoS=none "$SSH_HOST" "bash -c $(printf '%q' "$REMOTE_PUB_SCRIPT")"
    rm -rf "$PUB_STAGE"
    trap - EXIT
    success "public/ atualizado (install.sh, landing app.html e instalador Windows)."
fi

# 7. Validação no Servidor (/api/latest)
VALIDATE_OS="linux"
if [[ "$TARGET_LINUX" -eq 0 && "$TARGET_WINDOWS" -eq 1 ]]; then
    VALIDATE_OS="windows"
fi

info "Validando disponibilidade no servidor ($ENDPOINT/api/latest para $VALIDATE_OS/amd64)..."
CHECK_URL="$ENDPOINT/api/latest?app=geminidesktop&os=$VALIDATE_OS&arch=amd64&channel=$CHANNEL"
CHECK_RESP="$(curl -s ${CURL_EXTRA_ARGS[@]+"${CURL_EXTRA_ARGS[@]}"} -f "$CHECK_URL" || echo "")"

if [[ -z "$CHECK_RESP" ]]; then
    error "Servidor não respondeu à consulta de verificação em $CHECK_URL."
    exit 1
fi

if ! echo "$CHECK_RESP" | grep -q "\"version\": *\"$VERSION\""; then
    error "A versão retornada por /api/latest diverge da publicada! Resposta: $CHECK_RESP"
    exit 1
fi

success "Consulta /api/latest validou com sucesso a versão ativa: $CHECK_RESP"
echo ""
success "====================================================================="
success " Release v${VERSION} (${CHANNEL}) publicada e validada na VPS!"
success "====================================================================="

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
            success "Windows binário compilado: build/bin/geminidesktop-go.exe"
        else
            error "Compilador MinGW (x86_64-w64-mingw32-gcc) ausente no host para compilação Windows."
            exit 1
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

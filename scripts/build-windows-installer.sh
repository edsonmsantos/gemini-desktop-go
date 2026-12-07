#!/usr/bin/env bash
# ==============================================================================
# Gemini Desktop - Gerador do Instalador Windows no Linux (NSIS / makensis)
# ==============================================================================
# Fluxo:
#   1. Lê a versão de wails.json (ou usa --version).
#   2. Compila o frontend + binário Windows amd64 via MinGW (a menos que --skip-build).
#   3. Opcionalmente assina o .exe (via --sign-cmd).
#   4. Gera build/bin/GeminiDesktop-Setup-<versão>.exe com makensis (NSIS 3.x).
#   5. Opcionalmente assina o instalador gerado e exibe tamanho + SHA-256.
# ==============================================================================

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

WAILS_JSON="$REPO_ROOT/wails.json"
NSI_PATH="$REPO_ROOT/build/windows/installer/geminidesktop.nsi"
ICON_PATH="$REPO_ROOT/build/windows/icon.ico"
EXE_PATH="$REPO_ROOT/build/bin/geminidesktop-go.exe"

VERSION=""
SKIP_BUILD=0
SIGN=0
SIGN_CMD=""

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
CYAN='\033[0;36m'
BOLD='\033[1m'
NC='\033[0m'

step() { echo -e "\n${CYAN}${BOLD}==> $*${NC}"; }
ok()   { echo -e "    ${GREEN}$*${NC}"; }
warn() { echo -e "    ${YELLOW}$*${NC}"; }
fail() { echo -e "${RED}${BOLD}[ERRO]${NC} $*" >&2; exit 1; }

show_help() {
    cat << EOF
Uso: $0 [OPÇÕES]

Opções:
  -v, --version <semver>   Versão semver (padrão: info.productVersion de wails.json)
  --skip-build             Não recompila o binário; usa build/bin/geminidesktop-go.exe existente
  --sign                   Assina o .exe e o instalador usando --sign-cmd
  --sign-cmd <template>    Comando de assinatura contendo o placeholder \$f
                           Ex.: 'osslsigncode sign -pkcs12 cert.p12 -pass SENHA -t http://timestamp.digicert.com -in \$f -out \$f.signed && mv \$f.signed \$f'
  -h, --help               Exibe esta ajuda
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        -v|--version)
            [[ $# -lt 2 ]] && fail "--version exige um argumento"
            VERSION="$2"; shift 2 ;;
        --skip-build)
            SKIP_BUILD=1; shift ;;
        --sign)
            SIGN=1; shift ;;
        --sign-cmd)
            [[ $# -lt 2 ]] && fail "--sign-cmd exige um argumento"
            SIGN_CMD="$2"; shift 2 ;;
        -h|--help)
            show_help; exit 0 ;;
        *)
            fail "Opção desconhecida: $1 (use --help)" ;;
    esac
done

# ------------------------------------------------------------------------------
# Pré-requisitos e versão
# ------------------------------------------------------------------------------
if [[ -z "$VERSION" ]]; then
    [[ -f "$WAILS_JSON" ]] || fail "wails.json não encontrado em $WAILS_JSON"
    VERSION="$(grep -o '"productVersion": *"[^"]*"' "$WAILS_JSON" | cut -d'"' -f4)"
fi

[[ -n "$VERSION" ]] || fail "Versão não informada e ausente em wails.json. Use --version x.y.z."
[[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || \
    fail "Versão inválida: '$VERSION'. Use semver, ex.: 0.5.5 ou 0.5.5-dev.1"

[[ -f "$NSI_PATH" ]] || fail "Script NSIS não encontrado: $NSI_PATH"
[[ -f "$ICON_PATH" ]] || fail "Ícone não encontrado: $ICON_PATH"

command -v makensis >/dev/null 2>&1 || \
    fail "makensis (NSIS) não encontrado. Instale no Ubuntu/Debian com: sudo apt install -y nsis"

PUBKEY_FILE="$REPO_ROOT/internal/license/pubkey.txt"
[[ -f "$PUBKEY_FILE" ]] || fail "Chave pública de licença ausente: $PUBKEY_FILE"
PUBKEY_VAL="$(tr -d '[:space:]' < "$PUBKEY_FILE")"
[[ -n "$PUBKEY_VAL" && "$PUBKEY_VAL" != "PLACEHOLDER_NAO_CONFIGURADA" ]] || \
    fail "internal/license/pubkey.txt contém placeholder ou está vazio."
[[ "$(printf '%s' "$PUBKEY_VAL" | base64 -d 2>/dev/null | wc -c)" -eq 32 ]] || \
    fail "internal/license/pubkey.txt inválido: deve decodificar para 32 bytes (Ed25519)."

cd "$REPO_ROOT"

# ------------------------------------------------------------------------------
# Compilação do binário Windows (cross-compile MinGW)
# ------------------------------------------------------------------------------
if [[ "$SKIP_BUILD" -eq 0 ]]; then
    WAILS_BIN="$(command -v wails || echo "$HOME/go/bin/wails")"
    [[ -x "$WAILS_BIN" ]] || fail "Wails CLI não encontrado em $WAILS_BIN"

    if [[ ! -d "$REPO_ROOT/frontend/node_modules" ]]; then
        step "Instalando dependências do frontend (npm ci)"
        (cd "$REPO_ROOT/frontend" && npm ci)
    fi

    mkdir -p "$REPO_ROOT/frontend/dist"
    if [[ -z "$(ls -A "$REPO_ROOT/frontend/dist" 2>/dev/null)" ]]; then
        touch "$REPO_ROOT/frontend/dist/.gitkeep"
    fi

    step "Compilando frontend Vite + React"
    (cd "$REPO_ROOT/frontend" && npm run build)

    step "Compilando binário Windows amd64 (v$VERSION)"
    if command -v x86_64-w64-mingw32-gcc >/dev/null 2>&1; then
        CC=x86_64-w64-mingw32-gcc "$WAILS_BIN" build -platform windows/amd64 \
            -ldflags "-X geminidesktop-go/internal/updater.AppVersion=$VERSION"
    else
        warn "MinGW ausente; usando Go WebView2Loader (pure-Go)."
        "$WAILS_BIN" build -platform windows/amd64 \
            -ldflags "-X geminidesktop-go/internal/updater.AppVersion=$VERSION"
    fi
else
    warn "Build do binário pulado (--skip-build)."
fi

[[ -f "$EXE_PATH" ]] || fail "Binário Windows não encontrado: $EXE_PATH (rode sem --skip-build)"
ok "Binário: $EXE_PATH"

sign_file() {
    local target="$1"
    [[ -n "$SIGN_CMD" ]] || fail "Use --sign-cmd com um template contendo \$f."
    [[ "$SIGN_CMD" == *'$f'* ]] || fail "O --sign-cmd precisa conter o placeholder \$f."
    local cmd="${SIGN_CMD//\$f/\"$target\"}"
    bash -c "$cmd"
}

if [[ "$SIGN" -eq 1 ]]; then
    step "Assinando executável"
    sign_file "$EXE_PATH"
    ok "Executável assinado."
fi

# ------------------------------------------------------------------------------
# Geração do instalador via NSIS (makensis)
# ------------------------------------------------------------------------------
NUMERIC_BASE="${VERSION%%-*}"
if [[ "$NUMERIC_BASE" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    NUMERIC_VERSION="${NUMERIC_BASE}.0"
else
    NUMERIC_VERSION="0.0.0.0"
fi

step "Gerando instalador NSIS (v$VERSION)"
makensis -V3 \
    "-DAPP_VERSION=$VERSION" \
    "-DAPP_VERSION_NUMERIC=$NUMERIC_VERSION" \
    "$NSI_PATH"

SETUP_PATH="$REPO_ROOT/build/bin/GeminiDesktop-Setup-${VERSION}.exe"
[[ -f "$SETUP_PATH" ]] || fail "Instalador não encontrado após o build: $SETUP_PATH"

if [[ "$SIGN" -eq 1 ]]; then
    step "Assinando instalador"
    sign_file "$SETUP_PATH"
    ok "Instalador assinado."
fi

SHA256="$(sha256sum "$SETUP_PATH" | cut -d' ' -f1)"
SIZE_BYTES="$(wc -c < "$SETUP_PATH" | tr -d ' ')"
SIZE_MB="$(awk "BEGIN {printf \"%.1f\", $SIZE_BYTES / (1024*1024)}")"

step "Instalador gerado com sucesso"
ok "$SETUP_PATH"
ok "${SIZE_MB} MB | SHA-256: $SHA256"
ok "App: Gemini Desktop $VERSION (per-user, sem UAC)"

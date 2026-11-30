#!/usr/bin/env bash
# ==============================================================================
# Gemini Desktop - Instalador e Atualizador para Linux (VPS-Native, Hardened)
# ==============================================================================
# Distribui o Gemini Desktop a partir do servidor de atualizações dedicado (VPS)
# ou de compilações locais, com checagem criptográfica fail-closed (SHA-256).
# ==============================================================================

set -euo pipefail

APP_NAME="Gemini Desktop"
APP_ID="geminidesktop-go"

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
  -u, --update         Atualiza a instalação existente (padrão se já instalado)
  -d, --download       Força o download da versão mais recente do servidor VPS de atualização
  --url <endpoint>     URL base do servidor VPS de atualização (ex: https://updates.seudominio.com)
                       (Padrão: lê GEMINI_DESKTOP_UPDATE_URL ou config.json)
  -c, --channel <nome> Canal de atualização: 'stable' ou 'dev' (padrão: stable)
  --uninstall          Remove o Gemini Desktop, ícones e atalhos do sistema
  -h, --help           Exibe esta mensagem de ajuda

Exemplos:
  ./install.sh                               # Instala ou atualiza usando o build local
  ./install.sh --download --url https://updates.meuservidor.com
  ./install.sh --uninstall                   # Remove a aplicação do sistema
EOF
}

# Identifica usuário e diretórios reais de destino (suporte a sudo)
TARGET_USER="${SUDO_USER:-$USER}"
TARGET_HOME="$(getent passwd "$TARGET_USER" 2>/dev/null | cut -d: -f6 || echo "${HOME:-}")"

if [ "$(id -u)" -eq 0 ]; then
    IS_ROOT=1
    INSTALL_DIR="/opt/geminidesktop"
    BIN_DIR="/usr/local/bin"
    APPS_DIR="/usr/share/applications"
    ICONS_BASE="/usr/share/icons/hicolor"
else
    IS_ROOT=0
    INSTALL_DIR="${XDG_DATA_HOME:-$TARGET_HOME/.local/share}/geminidesktop"
    BIN_DIR="${XDG_BIN_HOME:-$TARGET_HOME/.local/bin}"
    APPS_DIR="${XDG_DATA_HOME:-$TARGET_HOME/.local/share}/applications"
    ICONS_BASE="${XDG_DATA_HOME:-$TARGET_HOME/.local/share}/icons/hicolor"
fi

BIN_TARGET="$INSTALL_DIR/geminidesktop-go"
DESKTOP_TARGET="$APPS_DIR/geminidesktop-go.desktop"

# Diretório base deste script
if [ -n "${BASH_SOURCE[0]:-}" ] && [ -f "${BASH_SOURCE[0]}" ]; then
    SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" >/dev/null 2>&1 && pwd)"
else
    SCRIPT_DIR=""
fi

DO_DOWNLOAD=0
DO_UNINSTALL=0
UPDATE_ENDPOINT="${GEMINI_DESKTOP_UPDATE_URL:-${UPDATE_URL:-}}"
UPDATE_CHANNEL="${UPDATE_CHANNEL:-stable}"
RESOLVE_IP="${GEMINI_DESKTOP_RESOLVE_IP:-}"

# Se endpoint não foi passado por env, tenta ler do config.json do usuário alvo
if [ -z "$UPDATE_ENDPOINT" ] && [ -f "$TARGET_HOME/.geminidesktop/config.json" ]; then
    UPDATE_ENDPOINT="$(grep -o '"updateBaseURL": *"[^"]*"' "$TARGET_HOME/.geminidesktop/config.json" | cut -d'"' -f4 || true)"
fi

while [[ $# -gt 0 ]]; do
    case "$1" in
        -d|--download)
            DO_DOWNLOAD=1
            shift
            ;;
        --url)
            [[ $# -lt 2 ]] && { error "--url exige um argumento (ex: https://updates.seudominio.com)"; exit 1; }
            UPDATE_ENDPOINT="$2"
            shift 2
            ;;
        -c|--channel)
            [[ $# -lt 2 ]] && { error "--channel exige um argumento ('stable' ou 'dev')"; exit 1; }
            UPDATE_CHANNEL="$2"
            shift 2
            ;;
        --resolve-ip)
            [[ $# -lt 2 ]] && { error "--resolve-ip exige um IP"; exit 1; }
            RESOLVE_IP="$2"
            shift 2
            ;;
        --uninstall)
            DO_UNINSTALL=1
            shift
            ;;
        -u|--update)
            shift
            ;;
        -h|--help)
            show_help
            exit 0
            ;;
        *)
            warn "Opção desconhecida: $1"
            show_help
            exit 1
            ;;
    esac
done

# ==============================================================================
# MODO DESINSTALAÇÃO
# ==============================================================================
if [ "$DO_UNINSTALL" -eq 1 ]; then
    echo -e "${BOLD}Desinstalando $APP_NAME...${NC}"

    if pgrep -x "$APP_ID" >/dev/null 2>&1; then
        info "Encerrando processo $APP_ID em execução..."
        pkill -TERM -x "$APP_ID" || true
        sleep 1
    fi

    rm -f "$BIN_DIR/geminidesktop-go" "$BIN_DIR/gemini-desktop"
    rm -f "$DESKTOP_TARGET"
    rm -rf "$INSTALL_DIR"

    for size in 16x16 24x24 32x32 48x48 64x64 128x128 256x256 512x512; do
        rm -f "$ICONS_BASE/$size/apps/geminidesktop-go.png"
    done

    update-desktop-database "$APPS_DIR" 2>/dev/null || true
    gtk-update-icon-cache -f -t "$ICONS_BASE" 2>/dev/null || true

    success "$APP_NAME foi completamente removido do sistema."
    exit 0
fi

# ==============================================================================
# MODO INSTALAÇÃO / ATUALIZAÇÃO
# ==============================================================================

echo -e "${CYAN}${BOLD}=== Instalador / Atualizador do $APP_NAME (Linux) ===${NC}"

if pgrep -x "$APP_ID" >/dev/null 2>&1; then
    info "Uma instância do $APP_NAME está em execução. Encerrando para atualização..."
    pkill -TERM -x "$APP_ID" || true
    for i in {1..5}; do
        if ! pgrep -x "$APP_ID" >/dev/null 2>&1; then
            break
        fi
        sleep 1
    done
    if pgrep -x "$APP_ID" >/dev/null 2>&1; then
        warn "Processo não encerrou graciosamente. Forçando encerramento..."
        pkill -9 -x "$APP_ID" || true
        sleep 1
    fi
fi

BIN_SOURCE=""
TEMP_DIR=""

cleanup() {
    if [ -n "$TEMP_DIR" ] && [ -d "$TEMP_DIR" ]; then
        rm -rf "$TEMP_DIR"
    fi
}
trap cleanup EXIT

if [ "$DO_DOWNLOAD" -eq 1 ] || [ -z "$SCRIPT_DIR" ] || ( [ ! -f "$SCRIPT_DIR/build/bin/geminidesktop-go" ] && [ ! -f "$SCRIPT_DIR/geminidesktop-go" ] ); then
    TEMP_DIR="$(mktemp -d)"
    DOWNLOADED_BIN=""

    if [ -n "$UPDATE_ENDPOINT" ]; then
        UPDATE_ENDPOINT="${UPDATE_ENDPOINT%/}"
        CURL_EXTRA=()
        if [ -n "$RESOLVE_IP" ]; then
            HOST_PART="$(echo "$UPDATE_ENDPOINT" | sed -E 's#^https?://([^:/]+).*#\1#')"
            CURL_EXTRA=(--resolve "${HOST_PART}:443:${RESOLVE_IP}" -k)
        fi

        info "Consultando versão ativa ($UPDATE_CHANNEL) no servidor VPS ($UPDATE_ENDPOINT)..."
        LATEST_API="$UPDATE_ENDPOINT/api/latest?app=geminidesktop&os=linux&arch=amd64&channel=$UPDATE_CHANNEL"
        
        MANIFEST="$(curl -s ${CURL_EXTRA[@]+"${CURL_EXTRA[@]}"} -f "$LATEST_API" 2>/dev/null || echo "")"
        if [ -n "$MANIFEST" ]; then
            if echo "$MANIFEST" | grep -q '"upToDate": *true'; then
                error "O servidor VPS ($UPDATE_ENDPOINT) não possui nenhuma release ativa cadastrada no canal '$UPDATE_CHANNEL'."
                exit 1
            fi

            DL_PATH="$(echo "$MANIFEST" | grep -o '"url": *"[^"]*"' | head -n 1 | cut -d'"' -f4 || true)"
            EXPECTED_SHA="$(echo "$MANIFEST" | grep -o '"sha256": *"[^"]*"' | head -n 1 | cut -d'"' -f4 || true)"
            VERSION_NAME="$(echo "$MANIFEST" | grep -o '"version": *"[^"]*"' | head -n 1 | cut -d'"' -f4 || true)"

            if [ -z "$EXPECTED_SHA" ]; then
                error "Manifesto do servidor VPS não contém hash SHA-256 obrigatório. Download abortado (fail-closed)."
                exit 1
            fi

            if [ -z "$DL_PATH" ]; then
                error "Manifesto do servidor VPS não contém a URL do binário de download ('url'). Download abortado (fail-closed)."
                exit 1
            fi

            if [[ "$DL_PATH" =~ ^https?:// ]]; then
                FULL_DL_URL="$DL_PATH"
            else
                FULL_DL_URL="${UPDATE_ENDPOINT}${DL_PATH}"
            fi

            info "Baixando versão v${VERSION_NAME:-latest} da VPS ($FULL_DL_URL)..."
            if curl -fsSL ${CURL_EXTRA[@]+"${CURL_EXTRA[@]}"} "$FULL_DL_URL" -o "$TEMP_DIR/geminidesktop-go"; then
                CALC_SHA="$(sha256sum "$TEMP_DIR/geminidesktop-go" | cut -d' ' -f1)"
                if [ "$CALC_SHA" != "$EXPECTED_SHA" ]; then
                    error "Divergência crítica de integridade! SHA esperado: $EXPECTED_SHA | obtido: $CALC_SHA"
                    rm -f "$TEMP_DIR/geminidesktop-go"
                    exit 1
                fi
                success "Integridade SHA-256 verificada com sucesso (${CALC_SHA:0:16}...)"
                DOWNLOADED_BIN="$TEMP_DIR/geminidesktop-go"
            else
                error "Falha ao baixar o arquivo binário da URL $FULL_DL_URL"
                exit 1
            fi
        else
            error "O servidor VPS ($UPDATE_ENDPOINT) não respondeu ou não possui releases ativas no canal '$UPDATE_CHANNEL'."
            exit 1
        fi
    fi

    # Se não foi feito download da VPS, verifica se há build local
    if [ -z "$DOWNLOADED_BIN" ]; then
        if [ -n "$SCRIPT_DIR" ] && [ -f "$SCRIPT_DIR/build/bin/geminidesktop-go" ]; then
            info "Usando binário compilado localmente em $SCRIPT_DIR/build/bin/geminidesktop-go"
            DOWNLOADED_BIN="$SCRIPT_DIR/build/bin/geminidesktop-go"
        elif [ -n "$SCRIPT_DIR" ] && [ -f "$SCRIPT_DIR/geminidesktop-go" ]; then
            DOWNLOADED_BIN="$SCRIPT_DIR/geminidesktop-go"
        else
            error "Servidor de atualizações VPS não configurado (--url) e nenhum binário local encontrado."
            error "Informe a URL da VPS: ./install.sh --download --url https://updates.seudominio.com"
            error "Ou execute o instalador na raiz do repositório onde o app foi compilado."
            exit 1
        fi
    fi

    BIN_SOURCE="$DOWNLOADED_BIN"
elif [ -n "$SCRIPT_DIR" ] && [ -f "$SCRIPT_DIR/build/bin/geminidesktop-go" ]; then
    BIN_SOURCE="$SCRIPT_DIR/build/bin/geminidesktop-go"
elif [ -n "$SCRIPT_DIR" ] && [ -f "$SCRIPT_DIR/geminidesktop-go" ]; then
    BIN_SOURCE="$SCRIPT_DIR/geminidesktop-go"
fi

if [ -z "$BIN_SOURCE" ] || [ ! -f "$BIN_SOURCE" ]; then
    error "Não foi possível localizar o binário executável para instalação."
    exit 1
fi

chmod +x "$BIN_SOURCE"

# 3. Cria diretórios de destino
mkdir -p "$INSTALL_DIR" "$BIN_DIR" "$APPS_DIR" "$ICONS_BASE"

# 4. Copia o binário atomicamente
info "Instalando executável em $INSTALL_DIR/geminidesktop-go..."
cp "$BIN_SOURCE" "$INSTALL_DIR/geminidesktop-go.tmp"
chmod 755 "$INSTALL_DIR/geminidesktop-go.tmp"
mv -f "$INSTALL_DIR/geminidesktop-go.tmp" "$BIN_TARGET"

# 5. Links simbólicos
ln -sf "$BIN_TARGET" "$BIN_DIR/geminidesktop-go"
ln -sf "$BIN_TARGET" "$BIN_DIR/gemini-desktop"
success "Links simbólicos criados em $BIN_DIR/geminidesktop-go e gemini-desktop"

# 6. Instalação dos ícones
info "Configurando ícones do sistema..."
if [ -n "$SCRIPT_DIR" ] && [ -d "$SCRIPT_DIR/build/linux/icons" ]; then
    for dir in "$SCRIPT_DIR/build/linux/icons"/*x*/; do
        if [ -d "$dir" ]; then
            size="$(basename "$dir")"
            mkdir -p "$ICONS_BASE/$size/apps"
            if [ -f "$dir/apps/$APP_ID.png" ]; then
                cp "$dir/apps/$APP_ID.png" "$ICONS_BASE/$size/apps/$APP_ID.png"
            fi
        fi
    done
fi

if [ -n "$SCRIPT_DIR" ] && [ -f "$SCRIPT_DIR/build/appicon.png" ]; then
    mkdir -p "$ICONS_BASE/512x512/apps"
    cp "$SCRIPT_DIR/build/appicon.png" "$ICONS_BASE/512x512/apps/$APP_ID.png"
fi

# 7. Atalho .desktop
cat << EOF > "$DESKTOP_TARGET"
[Desktop Entry]
Version=1.0
Type=Application
Name=$APP_NAME
GenericName=Cliente ACP de IA
Comment=Cliente Gemini ACP nativo com streaming e ferramentas
Exec=$BIN_TARGET %u
Icon=$APP_ID
Terminal=false
StartupNotify=true
StartupWMClass=geminidesktop-go
Categories=Development;Network;Utility;
Keywords=gemini;antigravity;acp;agent;chat;browser-bridge;
MimeType=x-scheme-handler/geminidesktop;
EOF

chmod 644 "$DESKTOP_TARGET"
success "Atalho criado em $DESKTOP_TARGET"

# 8. Atualização dos caches do sistema
info "Atualizando caches do ambiente desktop..."
update-desktop-database "$APPS_DIR" 2>/dev/null || true
gtk-update-icon-cache -f -t "$ICONS_BASE" 2>/dev/null || true
xdg-desktop-menu forceupdate 2>/dev/null || true

# 9. Configuração segura de updateBaseURL em ~/.geminidesktop/config.json do usuário
if [ -n "$UPDATE_ENDPOINT" ]; then
    CONFIG_DIR="$TARGET_HOME/.geminidesktop"
    CONFIG_FILE="$CONFIG_DIR/config.json"
    mkdir -p "$CONFIG_DIR"
    
    # Atualiza de forma segura via python3 se disponível
    if command -v python3 >/dev/null 2>&1; then
        python3 -c '
import json, sys, os
path, endpoint = sys.argv[1], sys.argv[2]
data = {}
if os.path.exists(path):
    try:
        with open(path, "r", encoding="utf-8") as f:
            data = json.load(f)
    except Exception:
        data = {}
data["updateBaseURL"] = endpoint
with open(path, "w", encoding="utf-8") as f:
    json.dump(data, f, indent=2)
' "$CONFIG_FILE" "$UPDATE_ENDPOINT" 2>/dev/null || true
        info "Configurado servidor de atualizações VPS em $CONFIG_FILE"
    elif [ ! -f "$CONFIG_FILE" ]; then
        echo -e "{\n  \"updateBaseURL\": \"$UPDATE_ENDPOINT\"\n}" > "$CONFIG_FILE"
        info "Criado $CONFIG_FILE com updateBaseURL"
    fi

    # Se executado via sudo, corrige a propriedade da pasta e arquivo para o usuário real
    if [ "$IS_ROOT" -eq 1 ] && [ -n "${SUDO_USER:-}" ] && [ "$TARGET_USER" != "root" ]; then
        chown -R "$TARGET_USER:" "$CONFIG_DIR" 2>/dev/null || true
    fi
fi

# 10. Verificação do PATH
echo ""
success "${BOLD}$APP_NAME instalado/atualizado com sucesso!${NC}"
echo -e "  - Executável: ${CYAN}$BIN_TARGET${NC}"
echo -e "  - Atalho:     ${CYAN}$DESKTOP_TARGET${NC}"

if [[ ":$PATH:" != *":$BIN_DIR:"* ]]; then
    echo ""
    warn "O diretório $BIN_DIR não parece estar no seu PATH atual."
    echo -e "  Para executar direto do terminal, adicione ao seu ~/.bashrc:"
    echo -e "  ${BOLD}export PATH=\"\$PATH:$BIN_DIR\"${NC}"
fi

echo ""
echo -e "Para iniciar o app agora, execute: ${BOLD}geminidesktop-go${NC} ou abra pelo menu Iniciar."

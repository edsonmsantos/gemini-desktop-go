#!/usr/bin/env bash
set -euo pipefail

# Script auxiliar para publicar novas versões no updates-backend
# Uso:
#   ./publish.sh --version 0.5.0 --os linux --arch amd64 --binary /path/to/binary [--notes "Notas da versão"] [--url http://vps:8099] [--token SEU_TOKEN]

VERSION=""
OS="${GOOS:-linux}"
ARCH="${GOARCH:-amd64}"
BINARY=""
NOTES=""
ENDPOINT="${GEMINI_DESKTOP_UPDATE_URL:-${UPDATE_URL:-}}"
TOKEN="${UPDATE_TOKEN:-}"

while [[ $# -gt 0 ]]; do
    case "$1" in
        --version) VERSION="$2"; shift 2 ;;
        --os) OS="$2"; shift 2 ;;
        --arch) ARCH="$2"; shift 2 ;;
        --binary) BINARY="$2"; shift 2 ;;
        --notes) NOTES="$2"; shift 2 ;;
        --url) ENDPOINT="$2"; shift 2 ;;
        --token) TOKEN="$2"; shift 2 ;;
        *) echo "Opção desconhecida: $1"; exit 1 ;;
    esac
done

if [[ -z "$VERSION" ]]; then
    echo "Erro: --version é obrigatório (ex: 0.5.0)"
    exit 1
fi

if [[ -z "$ENDPOINT" ]]; then
    echo "Erro: --url ou variável GEMINI_DESKTOP_UPDATE_URL/UPDATE_URL é obrigatória"
    exit 1
fi

if [[ -z "$TOKEN" ]]; then
    echo "Erro: --token ou variável UPDATE_TOKEN é obrigatória"
    exit 1
fi

# Se binário não foi informado, tenta localizar em build/bin ou compilar via wails build
if [[ -z "$BINARY" ]]; then
    REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
    DEFAULT_BUILD="$REPO_ROOT/build/bin/geminidesktop-go"
    if [[ "$OS" == "windows" ]]; then
        DEFAULT_BUILD="$DEFAULT_BUILD.exe"
    fi

    if [[ -f "$DEFAULT_BUILD" ]]; then
        BINARY="$DEFAULT_BUILD"
        echo "[publish] Usando binário existente em $BINARY"
    elif command -v wails >/dev/null 2>&1; then
        echo "[publish] Compilando desktop via wails build com AppVersion=$VERSION..."
        (cd "$REPO_ROOT" && wails build -ldflags "-X geminidesktop-go/internal/updater.AppVersion=$VERSION")
        BINARY="$DEFAULT_BUILD"
    else
        echo "Erro: --binary não foi informado e wails CLI não está disponível para compilação automática."
        echo "Por favor, passe o executável compilado explicitamente via --binary /caminho/para/binario"
        exit 1
    fi
fi

if [[ ! -f "$BINARY" ]]; then
    echo "Erro: Binário não encontrado em $BINARY"
    exit 1
fi

ENDPOINT="${ENDPOINT%/}"
echo "[publish] Publicando versão $VERSION ($OS/$ARCH) em $ENDPOINT/api/publish..."

RESP=$(curl -s -f -X POST "$ENDPOINT/api/publish" \
    -H "X-Update-Token: $TOKEN" \
    -F "app=geminidesktop" \
    -F "os=$OS" \
    -F "arch=$ARCH" \
    -F "version=$VERSION" \
    -F "notes=$NOTES" \
    -F "file=@$BINARY")

echo "[publish] Resposta do servidor:"
echo "$RESP"

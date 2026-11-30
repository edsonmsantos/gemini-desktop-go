#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BACKEND_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

if ! command -v php >/dev/null 2>&1; then
    echo "[smoke] php não encontrado no sistema; pulando smoke test graciosamente."
    exit 0
fi

if ! command -v curl >/dev/null 2>&1; then
    echo "[smoke] curl não encontrado no sistema; pulando smoke test graciosamente."
    exit 0
fi

PORT="${SMOKE_PORT:-8199}"
TOKEN="smoke-test-token-$(date +%s)"
TMP_DIR="$(mktemp -d -t gmd-smoke-XXXXXX)"

cleanup() {
    if [[ -n "${PHP_PID:-}" ]] && kill -0 "$PHP_PID" 2>/dev/null; then
        kill "$PHP_PID" 2>/dev/null || true
        wait "$PHP_PID" 2>/dev/null || true
    fi
    rm -rf "$TMP_DIR"
    rm -f "$BACKEND_DIR/config.php"
}
trap cleanup EXIT

# Cria config de teste no backend
cat <<EOF > "$BACKEND_DIR/config.php"
<?php
return [
    'token' => '$TOKEN',
    'data_dir' => '$TMP_DIR/data',
    'db_path' => '$TMP_DIR/data/updates.db',
];
EOF

echo "[smoke] Iniciando php -S 127.0.0.1:$PORT..."
php -S "127.0.0.1:$PORT" -t "$BACKEND_DIR/public" >/dev/null 2>&1 &
PHP_PID=$!

# Aguarda inicialização do servidor
SERVER_UP=0
for i in {1..20}; do
    if curl -s "http://127.0.0.1:$PORT/api/latest?app=geminidesktop&os=linux&arch=amd64" >/dev/null 2>&1; then
        SERVER_UP=1
        break
    fi
    sleep 0.1
done

if [[ $SERVER_UP -ne 1 ]]; then
    echo "[smoke] ERRO: Servidor PHP embutido falhou ao iniciar na porta $PORT"
    exit 1
fi

echo "[smoke] 1. Verificando /api/latest em banco vazio..."
LATEST_EMPTY=$(curl -s "http://127.0.0.1:$PORT/api/latest?app=geminidesktop&os=linux&arch=amd64")
if [[ "$LATEST_EMPTY" != *"upToDate\":true"* ]]; then
    echo "[smoke] ERRO: Esperava upToDate:true, obteve: $LATEST_EMPTY"
    exit 1
fi

echo "[smoke] 2. Testando publicação sem token (deve falhar 401)..."
HTTP_CODE=$(curl -s -o /dev/null -w "%{http_code}" -X POST "http://127.0.0.1:$PORT/api/publish" -F "app=geminidesktop")
if [[ "$HTTP_CODE" != "401" ]]; then
    echo "[smoke] ERRO: Esperava HTTP 401 sem token, obteve $HTTP_CODE"
    exit 1
fi

echo "[smoke] 3. Publicando binário de teste..."
# Cabeçalho ELF para Linux (\x7fELF)
printf "\x7fELFfake-binary-content-for-smoke-test-v0.5.0\n" > "$TMP_DIR/fake-binary"
EXPECTED_SHA=$(sha256sum "$TMP_DIR/fake-binary" | awk '{print $1}')
EXPECTED_SIZE=$(stat -c%s "$TMP_DIR/fake-binary")

PUB_RESP=$(curl -s -X POST "http://127.0.0.1:$PORT/api/publish" \
    -H "X-Update-Token: $TOKEN" \
    -F "app=geminidesktop" \
    -F "os=linux" \
    -F "arch=amd64" \
    -F "version=0.5.0" \
    -F "notes=Release de teste smoke automatizado" \
    -F "file=@$TMP_DIR/fake-binary")

if [[ "$PUB_RESP" != *"\"ok\":true"* ]]; then
    echo "[smoke] ERRO na publicação: $PUB_RESP"
    exit 1
fi

RELEASE_ID=$(echo "$PUB_RESP" | grep -o '"id":[0-9]*' | cut -d: -f2)
if [[ -z "$RELEASE_ID" ]]; then
    echo "[smoke] ERRO: Não obteve id na resposta de publicação: $PUB_RESP"
    exit 1
fi

echo "[smoke] 4. Consultando /api/latest para versão publicada..."
LATEST_RESP=$(curl -s "http://127.0.0.1:$PORT/api/latest?app=geminidesktop&os=linux&arch=amd64")
if [[ "$LATEST_RESP" != *"\"version\":\"0.5.0\""* ]]; then
    echo "[smoke] ERRO: Versão não encontrada no latest: $LATEST_RESP"
    exit 1
fi
if [[ "$LATEST_RESP" != *"$EXPECTED_SHA"* ]]; then
    echo "[smoke] ERRO: Hash retornado não bate com o gerado: $LATEST_RESP vs $EXPECTED_SHA"
    exit 1
fi

echo "[smoke] 5. Baixando binário via /api/download/$RELEASE_ID..."
curl -s -f "http://127.0.0.1:$PORT/api/download/$RELEASE_ID" -o "$TMP_DIR/downloaded-binary"
DOWNLOADED_SHA=$(sha256sum "$TMP_DIR/downloaded-binary" | awk '{print $1}')
if [[ "$EXPECTED_SHA" != "$DOWNLOADED_SHA" ]]; then
    echo "[smoke] ERRO: Hash do arquivo baixado ($DOWNLOADED_SHA) não confere ($EXPECTED_SHA)"
    exit 1
fi

echo "[smoke] 6. Testando desativação (/api/deactivate)..."
DEACT_RESP=$(curl -s -X POST "http://127.0.0.1:$PORT/api/deactivate" \
    -H "X-Update-Token: $TOKEN" \
    -H "Content-Type: application/json" \
    -d "{\"id\": $RELEASE_ID}")

if [[ "$DEACT_RESP" != *"\"ok\":true"* ]]; then
    echo "[smoke] ERRO na desativação: $DEACT_RESP"
    exit 1
fi

echo "[smoke] 7. Verificando que /api/latest voltou a upToDate:true..."
LATEST_AFTER=$(curl -s "http://127.0.0.1:$PORT/api/latest?app=geminidesktop&os=linux&arch=amd64")
if [[ "$LATEST_AFTER" != *"upToDate\":true"* ]]; then
    echo "[smoke] ERRO: Após desativação release ainda está ativo: $LATEST_AFTER"
    exit 1
fi

echo "[smoke] 8. Testando canais stable vs dev (pré-releases)..."
# Publica versão pré-release
PUB_DEV_RESP=$(curl -s -X POST "http://127.0.0.1:$PORT/api/publish" \
    -H "X-Update-Token: $TOKEN" \
    -F "app=geminidesktop" \
    -F "os=linux" \
    -F "arch=amd64" \
    -F "version=0.6.0-dev.1" \
    -F "notes=Release experimental dev" \
    -F "file=@$TMP_DIR/fake-binary")

if [[ "$PUB_DEV_RESP" != *"\"ok\":true"* ]]; then
    echo "[smoke] ERRO na publicação de pré-release: $PUB_DEV_RESP"
    exit 1
fi

# Canal stable: com apenas pré-release ativa, NUNCA deve servir pré-release
LATEST_STABLE_PRE=$(curl -s "http://127.0.0.1:$PORT/api/latest?app=geminidesktop&os=linux&arch=amd64&channel=stable")
if [[ "$LATEST_STABLE_PRE" != *"upToDate\":true"* ]]; then
    echo "[smoke] ERRO: Canal stable serviu pré-release indevidamente: $LATEST_STABLE_PRE"
    exit 1
fi

# Canal dev: deve retornar a versão pré-release
LATEST_DEV_PRE=$(curl -s "http://127.0.0.1:$PORT/api/latest?app=geminidesktop&os=linux&arch=amd64&channel=dev")
if [[ "$LATEST_DEV_PRE" != *"\"version\":\"0.6.0-dev.1\""* ]]; then
    echo "[smoke] ERRO: Canal dev não retornou a versão pré-release: $LATEST_DEV_PRE"
    exit 1
fi

# Agora publica versão estável 0.6.0
PUB_STABLE_RESP=$(curl -s -X POST "http://127.0.0.1:$PORT/api/publish" \
    -H "X-Update-Token: $TOKEN" \
    -F "app=geminidesktop" \
    -F "os=linux" \
    -F "arch=amd64" \
    -F "version=0.6.0" \
    -F "notes=Release estável oficial" \
    -F "file=@$TMP_DIR/fake-binary")

if [[ "$PUB_STABLE_RESP" != *"\"ok\":true"* ]]; then
    echo "[smoke] ERRO na publicação estável: $PUB_STABLE_RESP"
    exit 1
fi

# Canal stable agora deve retornar 0.6.0
LATEST_STABLE_OK=$(curl -s "http://127.0.0.1:$PORT/api/latest?app=geminidesktop&os=linux&arch=amd64&channel=stable")
if [[ "$LATEST_STABLE_OK" != *"\"version\":\"0.6.0\""* ]]; then
    echo "[smoke] ERRO: Canal stable não retornou versão estável 0.6.0: $LATEST_STABLE_OK"
    exit 1
fi

echo "[smoke] SUCESSO: Ciclo completo publicar -> consultar -> baixar -> conferir sha256 -> desativar -> canais stable/dev validado com êxito!"

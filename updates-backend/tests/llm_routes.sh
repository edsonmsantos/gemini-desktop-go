#!/usr/bin/env bash
# Rotas /api/llm/* — verificação HTTP com gateway falso e servidor PHP embutido.
# Nada aqui toca o OmniRoute real.
set -uo pipefail

DIR="$(cd "$(dirname "$0")" && pwd)"
BACKEND="$(cd "$DIR/.." && pwd)"
TMP="$(mktemp -d)"
PORT=18093
GW_PORT=18092
SRV_PID=""
GW_PID=""
FAILS=0
CHECKS=0

cleanup() {
  [ -n "$SRV_PID" ] && kill -9 "$SRV_PID" 2>/dev/null
  [ -n "$GW_PID" ] && kill -9 "$GW_PID" 2>/dev/null
  rm -rf "$TMP"
}
trap cleanup EXIT

check() {
  CHECKS=$((CHECKS+1))
  if [ "$2" = "$3" ]; then
    echo "  ok    $1"
  else
    FAILS=$((FAILS+1))
    echo "  FAIL  $1  (esperado='$3' obtido='$2')"
  fi
}

start_server() {
  ( cd "$TMP" && exec php -S 127.0.0.1:"$PORT" -t "$TMP/webroot" >"$TMP/server.log" 2>&1 ) &
  SRV_PID=$!
  for _ in $(seq 1 60); do
    CODE=$(curl -s -m 1 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/api/latest?app=x&os=linux&arch=amd64")
    [ "$CODE" = "200" ] && return 0
    sleep 0.25
  done
  return 1
}

stop_server() {
  [ -n "$SRV_PID" ] && kill -9 "$SRV_PID" 2>/dev/null
  SRV_PID=""
  sleep 0.5
}

# --- gateway falso, mesmo formato do OmniRoute -------------------------------
cat > "$TMP/gateway.py" <<'PY'
import json, sys
from http.server import BaseHTTPRequestHandler, HTTPServer

SEQ = {"n": 0}
KEYS = {}
LIMITS = {}

class H(BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.1'
    def log_message(self, *a): pass

    def _send(self, code, obj):
        body = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path == '/healthz':
            return self._send(200, {'status': 'ok'})
        if self.path == '/api/combos':
            return self._send(200, {'combos': [{'name': 'stv/eco'}, {'name': 'stv/pro'}]})
        if 'usage-limits' in self.path:
            kid = self.path.split('/')[3]
            return self._send(200, {
                'key': {'id': kid, 'usageLimitEnabled': True,
                        'dailyUsageLimitUsd': 0.5, 'weeklyUsageLimitUsd': 1.6667},
                'status': {'enabled': True, 'dailyLimitUsd': 0.5, 'weeklyLimitUsd': 1.6667,
                           'dailySpentUsd': 0.562181, 'weeklySpentUsd': 0.810631,
                           'dailyExceeded': True, 'weeklyExceeded': False,
                           'dailyResetAtIso': '2026-12-12T03:00:00.000Z',
                           'weeklyResetAtIso': None},
            })
        return self._send(404, {'error': 'not found'})

    def do_POST(self):
        if self.path == '/api/keys':
            SEQ['n'] += 1
            kid = 'key-%d' % SEQ['n']
            KEYS[kid] = 'sk-fake-%d' % SEQ['n']
            return self._send(200, {'id': kid, 'key': KEYS[kid], 'name': 'gmd'})
        return self._send(404, {'error': 'not found'})

    def do_PATCH(self):
        n = int(self.headers.get('Content-Length') or 0)
        body = json.loads(self.rfile.read(n) or b'{}')
        kid = self.path.split('/')[3]
        LIMITS[kid] = (body.get('quotaLimits') or {}).get('monthlyAmountUsd')
        return self._send(200, {'ok': True})

    def do_DELETE(self):
        return self._send(200, {'ok': True})

HTTPServer(('127.0.0.1', int(sys.argv[1])), H).serve_forever()
PY

python3 "$TMP/gateway.py" "$GW_PORT" &
GW_PID=$!
sleep 1

mkdir -p "$TMP/data"

php -r '
require "'"$BACKEND"'/src/Db.php";
$db = new GeminiUpdates\Db("'"$TMP"'/data/test.db");
$db->createLicense("llmt@exemplo.com", "LLM Test", "", "active", "pro", null, 3, "GMD-LLM0-TEST-TEST");
' || { echo "falha ao semear banco"; exit 1; }

# Layout que o index.php espera: webroot/ (docroot) + ../src + ../config.php
mkdir -p "$TMP/webroot"
cp -r "$BACKEND/public/." "$TMP/webroot/"
cp -r "$BACKEND/src" "$TMP/src"

write_config() {
  local require_token="$1"
  cat > "$TMP/config.php" <<PHP
<?php
return [
    'token' => 'test-token-xyz',
    'data_dir' => '$TMP/data',
    'db_path' => '$TMP/data/test.db',
    'require_id_token' => $require_token,
    'require_device_id' => false,
    'telemetry_enabled' => false,
    'llm_enabled' => true,
    'omniroute_base_url' => 'http://127.0.0.1:$GW_PORT',
    'omniroute_service_token' => 'fake-service-token',
    'llm_public_base_url' => 'https://llm.exemplo.com/v1',
    'llm_plan_cost_limit_free' => 0.50,
    'llm_plan_cost_limit_essencial' => 2.50,
    'llm_plan_cost_limit_pro' => 5.0,
    'llm_combo_pro' => 'stv/pro',
    'llm_combo_essencial' => 'stv/eco',
    'llm_combo_free' => 'stv/eco',
    'llm_default_model_free' => 'deepseek/deepseek-flash',
    'llm_default_model_essencial' => 'deepseek/deepseek-flash',
    'llm_default_model_pro' => 'deepseek/deepseek-v4-pro',
];
PHP
}

API="http://127.0.0.1:$PORT"

# ---- Passo 1: require_id_token = false ------------------------------------
write_config false
if ! start_server; then echo "falha ao subir servidor"; exit 1; fi

echo "=== /api/llm/credentials ==="
OUT=$(curl -s -m 20 -X POST "$API/api/llm/credentials" \
  -H 'Content-Type: application/json' -d '{"email":"llmt@exemplo.com"}')
echo "  resposta: $(echo "$OUT" | head -c 220)"

echo "$OUT" | grep -q '"baseURL":"https://llm.exemplo.com/v1"' && R=ok || R=fail
check "devolve baseURL pública" "$R" "ok"
echo "$OUT" | grep -q '"apiKey":"sk-fake-' && R=ok || R=fail
check "devolve apiKey do gateway" "$R" "ok"
echo "$OUT" | grep -q '"combo":"stv/pro"' && R=ok || R=fail
check "combo coerente com o plano" "$R" "ok"
echo "$OUT" | grep -q '"defaultModel":"deepseek/deepseek-v4-pro"' && R=ok || R=fail
check "devolve defaultModel do plano" "$R" "ok"
echo "$OUT" | grep -q 'costUsd' && R=leak || R=clean
check "não vaza custo em USD" "$R" "clean"

echo "=== idempotência ==="
OUT2=$(curl -s -m 20 -X POST "$API/api/llm/credentials" \
  -H 'Content-Type: application/json' -d '{"email":"llmt@exemplo.com"}')
K1=$(echo "$OUT" | python3 -c "import json,sys;print(json.load(sys.stdin).get('apiKey',''))" 2>/dev/null)
K2=$(echo "$OUT2" | python3 -c "import json,sys;print(json.load(sys.stdin).get('apiKey',''))" 2>/dev/null)
check "mesma chave em chamadas repetidas" "$([ -n "$K1" ] && [ "$K1" = "$K2" ] && echo ok || echo fail)" "ok"

echo "=== /api/llm/usage ==="
OUT3=$(curl -s -m 20 -X POST "$API/api/llm/usage" \
  -H 'Content-Type: application/json' -d '{"email":"llmt@exemplo.com"}')
echo "  resposta: $(echo "$OUT3" | head -c 180)"
echo "$OUT3" | grep -q '"tokens"' && R=ok || R=fail
check "devolve tokens" "$R" "ok"
echo "$OUT3" | grep -q '"costPercent"' && R=ok || R=fail
check "devolve percentual do limite" "$R" "ok"
echo "$OUT3" | grep -q '"windows"' && R=ok || R=fail
check "devolve janelas de cota" "$R" "ok"
echo "$OUT3" | grep -q '"daily":{"percentTenths":1124' && R=ok || R=fail
check "janela diária em percentual" "$R" "ok"
echo "$OUT3" | grep -q '"limitReached":true' && R=ok || R=fail
check "marca a janela esgotada" "$R" "ok"
echo "$OUT3" | grep -q 'Usd' && R=leak || R=clean
check "janelas não vazam USD" "$R" "clean"

echo "=== validações ==="
CODE=$(curl -s -m 20 -o /dev/null -w '%{http_code}' -X POST "$API/api/llm/credentials" \
  -H 'Content-Type: application/json' -d '{"email":"ninguem@exemplo.com"}')
check "licença inexistente -> 403" "$CODE" "403"

CODE=$(curl -s -m 20 -o /dev/null -w '%{http_code}' -X POST "$API/api/llm/credentials" \
  -H 'Content-Type: application/json' -d '{}')
check "sem identidade -> 400 (email obrigatório)" "$CODE" "400"

CODE=$(curl -s -m 20 -o /dev/null -w '%{http_code}' "$API/api/llm/summary")
check "summary sem token -> 401" "$CODE" "401"

CODE=$(curl -s -m 20 -o /dev/null -w '%{http_code}' -H 'X-Update-Token: test-token-xyz' "$API/api/llm/summary")
check "summary com token -> 200" "$CODE" "200"

# ---- Passo 2: require_id_token = true -------------------------------------
echo "=== com require_id_token=true ==="
stop_server
write_config true
if ! start_server; then echo "falha ao subir servidor (passo 2)"; exit 1; fi

CODE=$(curl -s -m 20 -o /dev/null -w '%{http_code}' -X POST "$API/api/llm/credentials" \
  -H 'Content-Type: application/json' -d '{}')
check "sem identidade -> 401" "$CODE" "401"

CODE=$(curl -s -m 20 -o /dev/null -w '%{http_code}' -X POST "$API/api/llm/credentials" \
  -H 'Content-Type: application/json' -d '{"email":"llmt@exemplo.com"}')
check "só e-mail com id token exigido -> 401" "$CODE" "401"

echo
echo "---------------------------------------------"
if [ "$FAILS" -eq 0 ]; then
  echo "ROTAS LLM OK — $CHECKS verificações"
  exit 0
fi
echo "FALHAS: $FAILS de $CHECKS"
echo "--- log do servidor ---"
tail -15 "$TMP/server.log" 2>/dev/null
exit 1

#!/usr/bin/env bash
# Painel /admin/accounts — verificação HTML com banco e gateway falsos.
set -uo pipefail

DIR="$(cd "$(dirname "$0")" && pwd)"
BACKEND="$(cd "$DIR/.." && pwd)"
TMP="$(mktemp -d)"
PORT=18091
GW_PORT=18090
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

contains() {
  # uso: contains "<texto>" "<padrao>"
  if printf '%s' "$1" | grep -q -- "$2"; then echo "ok"; else echo "fail"; fi
}

# --- gateway falso ------------------------------------------------------------
cat > "$TMP/gw.py" <<'PY'
import json, sys
from http.server import BaseHTTPRequestHandler, HTTPServer

class H(BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.1'
    def log_message(self, *a): pass
    def _s(self, code, obj):
        b = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(b)))
        self.end_headers()
        self.wfile.write(b)
    def do_GET(self):
        if self.path == '/healthz': return self._s(200, {'status': 'ok'})
        if self.path == '/api/combos': return self._s(200, {'combos': [{'name': 'stv/eco'}, {'name': 'stv/pro'}]})
        if 'usage-limits' in self.path:
            return self._s(200, {
                'key': {'dailyUsageLimitUsd': 0.16, 'weeklyUsageLimitUsd': 1.25},
                'status': {'enabled': True, 'dailySpentUsd': 0.0043,
                           'weeklySpentUsd': 0.0043, 'dailyUnpricedModels': []},
            })
        return self._s(404, {'error': 'nf'})
    def do_POST(self): return self._s(200, {'id': 'k1', 'key': 'sk-x', 'name': 'n'})
    def do_PATCH(self):
        n = int(self.headers.get('Content-Length') or 0)
        self.rfile.read(n)
        return self._s(200, {'ok': True})
    def do_DELETE(self): return self._s(200, {'ok': True})

HTTPServer(('127.0.0.1', int(sys.argv[1])), H).serve_forever()
PY

python3 "$TMP/gw.py" "$GW_PORT" &
GW_PID=$!
sleep 1

mkdir -p "$TMP/data"

# Banco com licença + conta + consumo
php -r '
require "'"$BACKEND"'/src/Db.php";
$db = new GeminiUpdates\Db("'"$TMP"'/data/t.db");
$lid = $db->createLicense("painel@exemplo.com","Painel","","active","pro",null,3,"GMD-PAIN-TEST-TEST");
$aid = $db->createLlmAccount($lid, "pro", 5000000);
$db->setLlmAccountKey($aid, "k1", "gmd-license-1");
$db->addLlmUsageTokens($aid, gmdate("Y-m-d"), 14000, 2000, 400, 5);
$db->setLlmUsageCost($aid, gmdate("Y-m-d"), 4300, 5);
echo "seed ok\n";
' || { echo "falha no seed"; exit 1; }

# Config com senha de admin conhecida
HASH=$(php -r 'echo password_hash("teste123", PASSWORD_DEFAULT);')
mkdir -p "$TMP/webroot"
cp -r "$BACKEND/public/." "$TMP/webroot/"
cp -r "$BACKEND/src" "$TMP/src"
cat > "$TMP/config.php" <<PHP
<?php
return [
    'token' => 'tok',
    'data_dir' => '$TMP/data',
    'db_path' => '$TMP/data/t.db',
    'admin_password_hash' => '$HASH',
    'require_id_token' => false,
    'telemetry_enabled' => false,
    'llm_enabled' => true,
    'omniroute_base_url' => 'http://127.0.0.1:$GW_PORT',
    'omniroute_service_token' => 'fake',
    'llm_plan_cost_limit_free' => 0.50,
    'llm_plan_cost_limit_essencial' => 2.50,
    'llm_plan_cost_limit_pro' => 5.0,
    'llm_combo_free' => 'stv/eco',
    'llm_combo_essencial' => 'stv/eco',
    'llm_combo_pro' => 'stv/pro',
];
PHP

( cd "$TMP" && exec php -S 127.0.0.1:"$PORT" -t "$TMP/webroot" >"$TMP/srv.log" 2>&1 ) &
SRV_PID=$!
for _ in $(seq 1 60); do
  C=$(curl -s -m 1 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/admin")
  [ "$C" = "200" ] && break
  sleep 0.25
done

API="http://127.0.0.1:$PORT"
JAR="$TMP/cookies.txt"

echo "=== autenticação ==="
CSRF=$(curl -s -c "$JAR" "$API/admin" | grep -oP 'name="csrf" value="\K[^"]+' | head -1)
CODE=$(curl -s -b "$JAR" -c "$JAR" -o /dev/null -w '%{http_code}' -X POST "$API/admin/login" \
  --data-urlencode "csrf=$CSRF" --data-urlencode "password=teste123")
check "login do painel" "$CODE" "303"

echo "=== página de contas ==="
PAGE=$(curl -s -b "$JAR" "$API/admin/accounts")
echo "$PAGE" | head -c 300 > "$TMP/page_head.txt"
check "página carrega" "$(contains "$PAGE" "Tok" "Tokens Stivetec")" "ok"
check "mostra e-mail da conta" "$(contains "$PAGE" "painel@exemplo.com")" "ok"
check "mostra plano" "$(contains "$PAGE" "<code>pro</code>")" "ok"
check "mostra tokens do mês" "$(contains "$PAGE" "16.400")" "ok"
check "mostra custo em USD (painel interno)" "$(contains "$PAGE" "US\$ 0,00")" "ok"
check "gateway online" "$(contains "$PAGE" "online")" "ok"
check "lista combos" "$(contains "$PAGE" "stv/eco")" "ok"
check "não mostra chave em claro" "$( [ "$(echo "$PAGE" | grep -c 'sk-x')" = "0" ] && echo ok || echo fail )" "ok"
check "tem formulário de plano" "$(contains "$PAGE" "accounts/1/plan")" "ok"
check "tem formulário de sync" "$(contains "$PAGE" "accounts/1/sync")" "ok"
check "tem formulário de modelo padrão por plano" "$(contains "$PAGE" "accounts/plans")" "ok"
check "campos de modelo por plano (free/essencial/pro)" \
  "$(contains "$PAGE" 'name="model_free"' | grep -q ok && contains "$PAGE" 'name="model_essencial"' | grep -q ok && contains "$PAGE" 'name="model_pro"' | grep -q ok && echo ok || echo fail)" "ok"
check "modelo padrão pré-preenchido (hardcoded)" "$(contains "$PAGE" 'deepseek/deepseek-flash')" "ok"

check "lista plano essencial no painel" "$(contains "$PAGE" "value=\"essencial\"")" "ok"

echo "=== aplicar plano (essencial) ==="
CSRF=$(echo "$PAGE" | grep -oP 'name="csrf" value="\K[^"]+' | head -1)
CODE=$(curl -s -b "$JAR" -o /dev/null -w '%{http_code}' -X POST "$API/admin/accounts/1/plan" \
  --data-urlencode "csrf=$CSRF" --data-urlencode "plan=essencial" --data-urlencode "status=active")
check "POST plano essencial aceito" "$CODE" "303"
PLAN=$(php -r '
require "'"$TMP"'/src/Db.php";
$db = new GeminiUpdates\Db("'"$TMP"'/data/t.db");
$r = $db->getLlmAccount(1);
echo $r["plan"] ?? "";
')
check "plano essencial persistido" "$PLAN" "essencial"

echo "=== aplicar plano (free) ==="
CODE=$(curl -s -b "$JAR" -o /dev/null -w '%{http_code}' -X POST "$API/admin/accounts/1/plan" \
  --data-urlencode "csrf=$CSRF" --data-urlencode "plan=free" --data-urlencode "status=active")
check "POST plano aceito" "$CODE" "303"
PLAN=$(php -r '
require "'"$TMP"'/src/Db.php";
$db = new GeminiUpdates\Db("'"$TMP"'/data/t.db");
$r = $db->getLlmAccount(1);
echo $r["plan"] ?? "";
')
check "plano persistido" "$PLAN" "free"

echo "=== sincronizar consumo ==="
require "'"$TMP"'/src/Db.php";
CODE=$(curl -s -b "$JAR" -o /dev/null -w '%{http_code}' -X POST "$API/admin/accounts/1/sync" \
  --data-urlencode "csrf=$CSRF")
check "POST sync aceito" "$CODE" "303"
COST=$(php -r '
require "'"$TMP"'/src/Db.php";
$db = new GeminiUpdates\Db("'"$TMP"'/data/t.db");
$u = $db->llmUsageMonth(1);
echo (int)$u["cost_micros"];
')
# O seed gravou 4300 e o gateway falso reporta 0.0043: o sync SOBRESCREVE o
# custo (setLlmUsageCost), então o valor final é o do gateway.
check "custo sincronizado do gateway" "$COST" "4300"
TOK=$(php -r '
require "'"$TMP"'/src/Db.php";
$db = new GeminiUpdates\Db("'"$TMP"'/data/t.db");
$u = $db->llmUsageMonth(1);
echo (int)$u["input_tokens"];
')
check "tokens preservados após sync" "$TOK" "14000"

echo "=== modelo padrão por plano ==="
CODE=$(curl -s -b "$JAR" -o /dev/null -w '%{http_code}' -X POST "$API/admin/accounts/plans" \
  --data-urlencode "csrf=$CSRF" \
  --data-urlencode "model_free=deepseek/deepseek-flash" \
  --data-urlencode "model_essencial=deepseek/deepseek-v4-mini" \
  --data-urlencode "model_pro=deepseek/deepseek-v4-pro")
check "POST modelos por plano aceito" "$CODE" "303"

MODEL_ESS=$(php -r '
require "'"$TMP"'/src/Db.php";
$db = new GeminiUpdates\Db("'"$TMP"'/data/t.db");
$s = $db->llmPlanSettings();
echo $s["essencial"] ?? "";
')
check "modelo essencial persistido no banco" "$MODEL_ESS" "deepseek/deepseek-v4-mini"

MODEL_PRO=$(php -r '
require "'"$TMP"'/src/Db.php";
$db = new GeminiUpdates\Db("'"$TMP"'/data/t.db");
$s = $db->llmPlanSettings();
echo $s["pro"] ?? "";
')
check "modelo pro persistido no banco" "$MODEL_PRO" "deepseek/deepseek-v4-pro"

PAGE2=$(curl -s -b "$JAR" "$API/admin/accounts")
check "flash de modelos atualizados" "$(contains "$PAGE2" "Modelos padrão atualizados.")" "ok"
check "valor salvo aparece no formulário" "$(contains "$PAGE2" 'value="deepseek/deepseek-v4-mini"')" "ok"

# Valor inválido (longo demais) é ignorado em silêncio: o valor anterior é mantido.
LONGO=$(printf 'a%.0s' $(seq 1 130))
CODE=$(curl -s -b "$JAR" -o /dev/null -w '%{http_code}' -X POST "$API/admin/accounts/plans" \
  --data-urlencode "csrf=$CSRF" \
  --data-urlencode "model_essencial=$LONGO" \
  --data-urlencode "model_free=")
check "POST com valores inválidos aceito" "$CODE" "303"
MODEL_ESS2=$(php -r '
require "'"$TMP"'/src/Db.php";
$db = new GeminiUpdates\Db("'"$TMP"'/data/t.db");
$s = $db->llmPlanSettings();
echo $s["essencial"] ?? "";
')
check "valor inválido não sobrescreve o salvo" "$MODEL_ESS2" "deepseek/deepseek-v4-mini"

echo "=== CSRF obrigatório ==="
CODE=$(curl -s -b "$JAR" -o /dev/null -w '%{http_code}' -X POST "$API/admin/accounts/1/plan" \
  --data-urlencode "plan=pro")
check "sem CSRF -> 403" "$CODE" "403"

echo "=== sem login ==="
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$API/admin/accounts")
check "sem sessão -> redirect" "$CODE" "303"

echo
echo "---------------------------------------------"
if [ "$FAILS" -eq 0 ]; then
  echo "PAINEL DE CONTAS OK — $CHECKS verificações"
  exit 0
fi
echo "FALHAS: $FAILS de $CHECKS"
grep -iE "error|fatal|warning" "$TMP/srv.log" 2>/dev/null | head -10
exit 1

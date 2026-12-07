#!/usr/bin/env bash
# Testes da camada de licenças: consulta por e-mail (identidade do agy),
# emissão de recibo assinado, CRUD no painel admin e rate limit.
# Usa um par Ed25519 gerado localmente, sem rede.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BACKEND_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

if ! command -v php >/dev/null 2>&1; then
    echo "[license] php não encontrado; pulando."
    exit 0
fi
if ! php -r 'exit(function_exists("sodium_crypto_sign_detached") ? 0 : 1);'; then
    echo "[license] extensão sodium ausente; pulando."
    exit 0
fi

PORT="${LICENSE_SMOKE_PORT:-8201}"
TOKEN="license-test-token-$(date +%s)"
ADMIN_PASS="senha-de-teste-$(date +%s)"
TMP_DIR="$(mktemp -d -t gmd-license-XXXXXX)"
LICENSED_EMAIL="licenciado@example.com"
OTHER_EMAIL="semlicenca@example.com"

cleanup() {
    if [[ -n "${PHP_PID:-}" ]] && kill -0 "$PHP_PID" 2>/dev/null; then
        kill "$PHP_PID" 2>/dev/null || true
        wait "$PHP_PID" 2>/dev/null || true
    fi
    rm -rf "$TMP_DIR"
    rm -f "$BACKEND_DIR/config.php"
}
trap cleanup EXIT

mkdir -p "$TMP_DIR/data"

# ------------------------------------------------------------------ chaves
php -r '
$dir = $argv[1];
$keypair = sodium_crypto_sign_keypair();
file_put_contents($dir . "/signing_secret.b64", base64_encode(sodium_crypto_sign_secretkey($keypair)));
file_put_contents($dir . "/signing_public.b64", base64_encode(sodium_crypto_sign_publickey($keypair)));

$rsa = openssl_pkey_new(["private_key_bits" => 2048, "private_key_type" => OPENSSL_KEYTYPE_RSA]);
openssl_pkey_export($rsa, $privPem);
$details = openssl_pkey_get_details($rsa);
$b64u = fn(string $s) => rtrim(strtr(base64_encode($s), "+/", "-_"), "=");
$jwks = [
    "keys" => [[
        "kty" => "RSA",
        "kid" => "smoke-rsa-1",
        "alg" => "RS256",
        "use" => "sig",
        "n" => $b64u($details["rsa"]["n"]),
        "e" => $b64u($details["rsa"]["e"]),
    ]]
];
file_put_contents($dir . "/rsa_priv.pem", $privPem);
file_put_contents($dir . "/jwks.json", json_encode($jwks));
' "$TMP_DIR"

SIGNING_SECRET="$(cat "$TMP_DIR/signing_secret.b64")"
SIGNING_PUBLIC="$(cat "$TMP_DIR/signing_public.b64")"
ADMIN_HASH="$(php -r 'echo password_hash($argv[1], PASSWORD_DEFAULT);' "$ADMIN_PASS")"

sign_jwt() {
    local sub="$1"
    local email="$2"
    php -r '
$priv = file_get_contents($argv[1]);
$sub = $argv[2];
$email = $argv[3];
$b64u = fn(string $s) => rtrim(strtr(base64_encode($s), "+/", "-_"), "=");
$hdr = $b64u(json_encode(["alg" => "RS256", "kid" => "smoke-rsa-1", "typ" => "JWT"]));
$now = time();
$pay = $b64u(json_encode([
    "iss" => "https://accounts.google.com",
    "sub" => $sub,
    "email" => $email,
    "email_verified" => true,
    "iat" => $now,
    "exp" => $now + 3600,
]));
openssl_sign($hdr . "." . $pay, $sig, $priv, OPENSSL_ALGO_SHA256);
echo $hdr . "." . $pay . "." . $b64u($sig);
' "$TMP_DIR/rsa_priv.pem" "$sub" "$email"
}

TOK_LICENSED="$(sign_jwt "sub-smoke-licensed" "$LICENSED_EMAIL")"
TOK_OTHER="$(sign_jwt "sub-smoke-other" "$OTHER_EMAIL")"
TOK_SPOOF="$(sign_jwt "sub-smoke-spoof" "$LICENSED_EMAIL")"

cat <<EOF > "$BACKEND_DIR/config.php"
<?php
return [
    'token' => '$TOKEN',
    'data_dir' => '$TMP_DIR/data',
    'db_path' => '$TMP_DIR/data/updates.db',
    'license_signing_key' => '$SIGNING_SECRET',
    'google_jwks_file' => '$TMP_DIR/jwks.json',
    'offline_grace_hours' => 72,
    'admin_password_hash' => '$ADMIN_HASH',
];
EOF

echo "[license] Iniciando php -S 127.0.0.1:$PORT..."
php -S "127.0.0.1:$PORT" -t "$BACKEND_DIR/public" >"$TMP_DIR/server.log" 2>&1 &
PHP_PID=$!

UP=0
for _ in {1..30}; do
    if curl -s "http://127.0.0.1:$PORT/api/latest?app=geminidesktop&os=linux&arch=amd64" >/dev/null 2>&1; then
        UP=1; break
    fi
    sleep 0.1
done
if [[ $UP -ne 1 ]]; then
    echo "[license] ERRO: servidor não subiu"; cat "$TMP_DIR/server.log"; exit 1
fi

fail() { echo "[license] ERRO: $1"; exit 1; }

PASS=0
ok() { PASS=$((PASS + 1)); echo "[license] ok $PASS: $1"; }

verify() {
    curl -s -X POST "http://127.0.0.1:$PORT/api/license/verify" \
        -H "Content-Type: application/json" "$@"
}

# 1. Conta sem licença (com token válido)
RESP=$(verify -d "{\"email\":\"$OTHER_EMAIL\",\"idToken\":\"$TOK_OTHER\",\"deviceId\":\"dev-smoke-0001\"}")
[[ "$RESP" == *'"licensed":false'* && "$RESP" == *'"reason":"not_licensed"'* ]] \
    || fail "conta sem licença deveria retornar not_licensed: $RESP"
ok "conta sem licença retorna not_licensed"

# 2. Token ausente → 401
CODE=$(curl -s -o "$TMP_DIR/out.json" -w "%{http_code}" -X POST "http://127.0.0.1:$PORT/api/license/verify" \
    -H "Content-Type: application/json" -d "{\"email\":\"$OTHER_EMAIL\",\"deviceId\":\"dev-smoke-0001\"}")
[[ "$CODE" == "401" ]] || fail "token ausente deveria dar 401, obteve $CODE: $(cat "$TMP_DIR/out.json")"
ok "token ausente retorna 401"

# 2b. deviceId ausente → 400
CODE=$(curl -s -o "$TMP_DIR/out.json" -w "%{http_code}" -X POST "http://127.0.0.1:$PORT/api/license/verify" \
    -H "Content-Type: application/json" -d "{\"email\":\"$OTHER_EMAIL\",\"idToken\":\"$TOK_OTHER\"}")
[[ "$CODE" == "400" ]] || fail "deviceId ausente deveria dar 400, obteve $CODE: $(cat "$TMP_DIR/out.json")"
ok "deviceId ausente retorna 400"

# 3. Token adulterado → 401
CODE=$(curl -s -o "$TMP_DIR/out.json" -w "%{http_code}" -X POST "http://127.0.0.1:$PORT/api/license/verify" \
    -H "Content-Type: application/json" -d "{\"email\":\"$OTHER_EMAIL\",\"idToken\":\"a.b.c\",\"deviceId\":\"dev-smoke-0001\"}")
[[ "$CODE" == "401" ]] || fail "token adulterado deveria dar 401, obteve $CODE"
ok "token adulterado retorna 401"

# 4. Login admin: senha errada
CSRF=$(curl -s -c "$TMP_DIR/jar" "http://127.0.0.1:$PORT/admin" | grep -o 'name="csrf" value="[^"]*"' | head -1 | sed 's/.*value="//;s/"//')
[[ -n "$CSRF" ]] || fail "não obteve token CSRF"
CODE=$(curl -s -b "$TMP_DIR/jar" -o /dev/null -w "%{http_code}" -X POST "http://127.0.0.1:$PORT/admin/login" \
    -d "csrf=$CSRF&password=errada")
[[ "$CODE" == "200" ]] || fail "senha errada deveria renderizar login (200), obteve $CODE"
ok "login com senha errada é rejeitado"

# 5. Login admin correto
CSRF=$(curl -s -b "$TMP_DIR/jar" -c "$TMP_DIR/jar" "http://127.0.0.1:$PORT/admin" | grep -o 'name="csrf" value="[^"]*"' | head -1 | sed 's/.*value="//;s/"//')
CODE=$(curl -s -b "$TMP_DIR/jar" -c "$TMP_DIR/jar" -o /dev/null -w "%{http_code}" -X POST "http://127.0.0.1:$PORT/admin/login" \
    --data-urlencode "csrf=$CSRF" --data-urlencode "password=$ADMIN_PASS")
[[ "$CODE" == "303" ]] || fail "login válido deveria redirecionar (303), obteve $CODE"
ok "login válido no painel admin"

# 6. Criar licença com limite de 2 dispositivos
CSRF=$(curl -s -b "$TMP_DIR/jar" -c "$TMP_DIR/jar" "http://127.0.0.1:$PORT/admin/licenses/new" | grep -o 'name="csrf" value="[^"]*"' | head -1 | sed 's/.*value="//;s/"//')
CODE=$(curl -s -b "$TMP_DIR/jar" -c "$TMP_DIR/jar" -o /dev/null -w "%{http_code}" -X POST "http://127.0.0.1:$PORT/admin/licenses" \
    --data-urlencode "csrf=$CSRF" --data-urlencode "email=$LICENSED_EMAIL" --data-urlencode "name=Conta Teste" --data-urlencode "max_devices=2")
[[ "$CODE" == "303" ]] || fail "criação de licença deveria redirecionar, obteve $CODE"
ok "licença criada pelo painel (max_devices=2)"

# 7. POST sem CSRF → 403
CODE=$(curl -s -b "$TMP_DIR/jar" -o /dev/null -w "%{http_code}" -X POST "http://127.0.0.1:$PORT/admin/licenses" \
    --data-urlencode "email=outro@example.com")
[[ "$CODE" == "403" ]] || fail "POST sem CSRF deveria dar 403, obteve $CODE"
ok "POST sem CSRF é bloqueado"

# 8. Conta licenciada recebe recibo assinado válido e registra 1º dispositivo + google_sub
RESP=$(verify -H "X-Gmd-Version: 0.9.0" -H "X-Gmd-OS: linux" -d "{\"email\":\"$LICENSED_EMAIL\",\"idToken\":\"$TOK_LICENSED\",\"deviceId\":\"dev-smoke-0001\",\"deviceName\":\"pc-1\"}")
[[ "$RESP" == *'"licensed":true'* && "$RESP" == *'"devicesUsed":1'* && "$RESP" == *'"maxDevices":2'* ]] \
    || fail "conta licenciada deveria retornar licensed:true e 1/2 dispositivos: $RESP"

PAYLOAD_B64=$(echo "$RESP" | php -r '$d=json_decode(stream_get_contents(STDIN),true); echo $d["payload"] ?? "";')
SIGNATURE=$(echo "$RESP" | php -r '$d=json_decode(stream_get_contents(STDIN),true); echo $d["signature"] ?? "";')
[[ -n "$PAYLOAD_B64" && -n "$SIGNATURE" ]] || fail "recibo sem payload/assinatura: $RESP"

php -r '
$payload = $argv[1]; $sig = $argv[2]; $pub = base64_decode($argv[3]);
$decoded = base64_decode(strtr($payload, "-_", "+/") . str_repeat("=", (4 - strlen($payload) % 4) % 4));
$ok = sodium_crypto_sign_verify_detached(base64_decode($sig), $decoded, $pub);
exit($ok ? 0 : 1);
' "$PAYLOAD_B64" "$SIGNATURE" "$SIGNING_PUBLIC" || fail "assinatura do recibo não valida com a chave pública"
ok "recibo assinado valida com a chave pública"

# 9. Recibo contém e-mail e janela offline (payload é base64url)
RECEIPT_JSON=$(php -r '
$payload = $argv[1];
echo base64_decode(strtr($payload, "-_", "+/") . str_repeat("=", (4 - strlen($payload) % 4) % 4), true);
' "$PAYLOAD_B64")
[[ "$RECEIPT_JSON" == *"\"email\":\"$LICENSED_EMAIL\""* ]] || fail "recibo sem e-mail: $RECEIPT_JSON"
[[ "$RECEIPT_JSON" == *'"validUntil"'* ]] || fail "recibo sem validUntil: $RECEIPT_JSON"
[[ "$RECEIPT_JSON" == *'"plan":"default"'* ]] || fail "recibo sem plano: $RECEIPT_JSON"
ok "recibo contém e-mail, plano e validUntil"

# 10. Telemetria de acesso + google_sub gravados
SEEN=$(php -r '
$db = new PDO("sqlite:" . $argv[1]);
$stmt = $db->query("SELECT last_seen_version, last_seen_at, google_sub FROM licenses WHERE email = \"licenciado@example.com\"");
$row = $stmt->fetch(PDO::FETCH_ASSOC);
echo ($row["last_seen_version"] ?? "") . "|" . (($row["last_seen_at"] ?? "") !== "" ? "yes" : "no") . "|" . ($row["google_sub"] ?? "");
' "$TMP_DIR/data/updates.db")
[[ "$SEEN" == "0.9.0|yes|sub-smoke-licensed" ]] || fail "telemetria/google_sub não registrados: $SEEN"
ok "telemetria de acesso e google_sub registrados"

# 10b. Outro google_sub com mesmo e-mail é bloqueado
RESP=$(verify -d "{\"email\":\"$LICENSED_EMAIL\",\"idToken\":\"$TOK_SPOOF\",\"deviceId\":\"dev-smoke-0001\"}")
[[ "$RESP" == *'"licensed":false'* && "$RESP" == *'"reason":"not_licensed"'* ]] \
    || fail "google_sub divergente não deveria liberar: $RESP"
ok "google_sub divergente do vinculado é bloqueado"

# 11. E-mail sem distinção de caixa no mesmo dispositivo mantém 1/2
RESP=$(verify -d "{\"email\":\"Licenciado@Example.COM\",\"idToken\":\"$TOK_LICENSED\",\"deviceId\":\"dev-smoke-0001\",\"deviceName\":\"pc-1\"}")
[[ "$RESP" == *'"licensed":true'* && "$RESP" == *'"devicesUsed":1'* ]] || fail "e-mail com outra caixa no mesmo dispositivo deveria manter 1/2: $RESP"
ok "e-mail é comparado sem distinção de caixa"

# 11a. Ativação sem idToken usando e-mail + código gerado pelo admin
ACTIVATION_CODE=$(php -r '$db=new PDO("sqlite:".$argv[1]); echo $db->query("SELECT activation_code FROM licenses WHERE email=\"licenciado@example.com\"")->fetchColumn();' "$TMP_DIR/data/updates.db")
[[ "$ACTIVATION_CODE" == GMD-* ]] || fail "activation_code não gerado: $ACTIVATION_CODE"
RESP=$(verify -d "{\"email\":\"$LICENSED_EMAIL\",\"activationCode\":\"$ACTIVATION_CODE\",\"deviceId\":\"dev-smoke-0001\",\"deviceName\":\"pc-1\"}")
[[ "$RESP" == *'"licensed":true'* ]] || fail "ativação com código válido falhou: $RESP"
CODE_BAD=$(curl -s -o /dev/null -w "%{http_code}" -X POST "http://127.0.0.1:$PORT/api/license/verify" \
    -H "Content-Type: application/json" -d "{\"email\":\"$LICENSED_EMAIL\",\"activationCode\":\"GMD-0000-0000-0000\",\"deviceId\":\"dev-smoke-0001\"}")
[[ "$CODE_BAD" == "401" ]] || fail "código errado deveria dar 401, obteve $CODE_BAD"
ok "ativação híbrida por código gerado no admin funciona e rejeita código inválido"

# 11b. 2º dispositivo distinto ocupa 2/2; 3º dispositivo é bloqueado e remoção libera vaga
RESP=$(verify -d "{\"email\":\"$LICENSED_EMAIL\",\"idToken\":\"$TOK_LICENSED\",\"deviceId\":\"dev-smoke-0002\",\"deviceName\":\"pc-2\"}")
[[ "$RESP" == *'"licensed":true'* && "$RESP" == *'"devicesUsed":2'* ]] || fail "2º dispositivo deveria ocupar 2/2: $RESP"

RESP=$(verify -d "{\"email\":\"$LICENSED_EMAIL\",\"idToken\":\"$TOK_LICENSED\",\"deviceId\":\"dev-smoke-0003\",\"deviceName\":\"pc-3\"}")
[[ "$RESP" == *'"licensed":false'* && "$RESP" == *'"reason":"device_limit_reached"'* ]] || fail "3º dispositivo deveria bloquear com device_limit_reached: $RESP"
ok "limite de dispositivos (2/2) bloqueia o 3º dispositivo"

ID=$(php -r '$db=new PDO("sqlite:".$argv[1]); echo $db->query("SELECT id FROM licenses WHERE email=\"licenciado@example.com\"")->fetchColumn();' "$TMP_DIR/data/updates.db")
DEV1_ROW_ID=$(php -r '$db=new PDO("sqlite:".$argv[1]); echo $db->query("SELECT id FROM license_devices WHERE device_id=\"dev-smoke-0001\"")->fetchColumn();' "$TMP_DIR/data/updates.db")
CSRF=$(curl -s -b "$TMP_DIR/jar" -c "$TMP_DIR/jar" "http://127.0.0.1:$PORT/admin/licenses/$ID/edit" | grep -o 'name="csrf" value="[^"]*"' | head -1 | sed 's/.*value="//;s/"//')
CODE=$(curl -s -b "$TMP_DIR/jar" -c "$TMP_DIR/jar" -o /dev/null -w "%{http_code}" -X POST "http://127.0.0.1:$PORT/admin/licenses/$ID/devices/$DEV1_ROW_ID/delete" \
    --data-urlencode "csrf=$CSRF")
[[ "$CODE" == "303" ]] || fail "remoção de dispositivo deveria redirecionar (303), obteve $CODE"

RESP=$(verify -d "{\"email\":\"$LICENSED_EMAIL\",\"idToken\":\"$TOK_LICENSED\",\"deviceId\":\"dev-smoke-0003\",\"deviceName\":\"pc-3\"}")
[[ "$RESP" == *'"licensed":true'* && "$RESP" == *'"devicesUsed":2'* ]] || fail "após remover pc-1, pc-3 deveria entrar (2/2): $RESP"
ok "remoção de dispositivo no painel libera vaga"

# 12. Suspender licença bloqueia
CSRF=$(curl -s -b "$TMP_DIR/jar" -c "$TMP_DIR/jar" "http://127.0.0.1:$PORT/admin/licenses/$ID/edit" | grep -o 'name="csrf" value="[^"]*"' | head -1 | sed 's/.*value="//;s/"//')
CODE=$(curl -s -b "$TMP_DIR/jar" -c "$TMP_DIR/jar" -o /dev/null -w "%{http_code}" -X POST "http://127.0.0.1:$PORT/admin/licenses/$ID" \
    --data-urlencode "csrf=$CSRF" --data-urlencode "email=$LICENSED_EMAIL" --data-urlencode "status=suspended" --data-urlencode "plan=default" --data-urlencode "max_devices=2")
[[ "$CODE" == "303" ]] || fail "edição deveria redirecionar, obteve $CODE"

RESP=$(verify -d "{\"email\":\"$LICENSED_EMAIL\",\"idToken\":\"$TOK_LICENSED\",\"deviceId\":\"dev-smoke-0002\"}")
[[ "$RESP" == *'"reason":"suspended"'* ]] || fail "licença suspensa deveria retornar suspended: $RESP"
ok "licença suspensa bloqueia o acesso"

# 13. Reativar com expiração no passado → expired
CSRF=$(curl -s -b "$TMP_DIR/jar" -c "$TMP_DIR/jar" "http://127.0.0.1:$PORT/admin/licenses/$ID/edit" | grep -o 'name="csrf" value="[^"]*"' | head -1 | sed 's/.*value="//;s/"//')
curl -s -b "$TMP_DIR/jar" -c "$TMP_DIR/jar" -o /dev/null -X POST "http://127.0.0.1:$PORT/admin/licenses/$ID" \
    --data-urlencode "csrf=$CSRF" --data-urlencode "email=$LICENSED_EMAIL" --data-urlencode "status=active" \
    --data-urlencode "expires_at=2020-01-01" --data-urlencode "max_devices=2"
RESP=$(verify -d "{\"email\":\"$LICENSED_EMAIL\",\"idToken\":\"$TOK_LICENSED\",\"deviceId\":\"dev-smoke-0002\"}")
[[ "$RESP" == *'"reason":"expired"'* ]] || fail "licença expirada deveria retornar expired: $RESP"
ok "licença expirada bloqueia o acesso"

# 14. Excluir licença
CSRF=$(curl -s -b "$TMP_DIR/jar" -c "$TMP_DIR/jar" "http://127.0.0.1:$PORT/admin/licenses" | grep -o 'name="csrf" value="[^"]*"' | head -1 | sed 's/.*value="//;s/"//')
CODE=$(curl -s -b "$TMP_DIR/jar" -c "$TMP_DIR/jar" -o /dev/null -w "%{http_code}" -X POST "http://127.0.0.1:$PORT/admin/licenses/$ID/delete" \
    --data-urlencode "csrf=$CSRF")
[[ "$CODE" == "303" ]] || fail "exclusão deveria redirecionar, obteve $CODE"

RESP=$(verify -d "{\"email\":\"$LICENSED_EMAIL\",\"idToken\":\"$TOK_LICENSED\",\"deviceId\":\"dev-smoke-0002\"}")
[[ "$RESP" == *'"reason":"not_licensed"'* ]] || fail "após excluir deveria retornar not_licensed: $RESP"
ok "licença excluída deixa de autorizar"

# 15. Admin exige login
CODE=$(curl -s -o /dev/null -w "%{http_code}" "http://127.0.0.1:$PORT/admin/licenses")
[[ "$CODE" == "303" ]] || fail "acesso sem sessão deveria redirecionar, obteve $CODE"
ok "painel exige autenticação"

# 16. Janela de compatibilidade: sem deviceId continua licenciado quando
#     require_device_id=false (clientes antigos durante a migração).
python3 - "$BACKEND_DIR/config.php" <<'PYCFG'
import re, sys
path = sys.argv[1]
src = open(path).read()
if "require_device_id" not in src:
    src = src.replace(
        "'admin_password_hash' =>",
        "    'require_device_id' => false,\n    'admin_password_hash' =>",
    )
open(path, "w").write(src)
PYCFG

# Recria a licença (o teste 19 a excluiu) para exercitar o modo compatível.
LEGACY_EMAIL="legado@example.com"
TOK_LEGACY="$(sign_jwt "sub-smoke-legacy" "$LEGACY_EMAIL")"
CSRF=$(curl -s -b "$TMP_DIR/jar" -c "$TMP_DIR/jar" "http://127.0.0.1:$PORT/admin/licenses/new" | grep -o 'name="csrf" value="[^"]*"' | head -1 | sed 's/.*value="//;s/"//')
CODE=$(curl -s -b "$TMP_DIR/jar" -c "$TMP_DIR/jar" -o /dev/null -w "%{http_code}" -X POST "http://127.0.0.1:$PORT/admin/licenses" \
    --data-urlencode "csrf=$CSRF" --data-urlencode "email=$LEGACY_EMAIL" --data-urlencode "name=Cliente Antigo" --data-urlencode "max_devices=1")
[[ "$CODE" == "303" ]] || fail "criação da licença legada deveria redirecionar, obteve $CODE"

RESP=$(verify -d "{\"email\":\"$LEGACY_EMAIL\",\"idToken\":\"$TOK_LEGACY\"}")
[[ "$RESP" == *'"licensed":true'* ]] || fail "sem deviceId e require_device_id=false deveria licenciar: $RESP"
PAYLOAD=$(printf '%s' "$RESP" | python3 -c 'import json,sys;print(json.load(sys.stdin).get("payload",""))')
DECODED=$(php -r '
$p = $argv[1];
echo base64_decode(strtr($p, "-_", "+/") . str_repeat("=", (4 - strlen($p) % 4) % 4), true);
' "$PAYLOAD")
[[ "$DECODED" == *'"deviceId":""'* ]] || fail "recibo legado deveria sair sem deviceId: $DECODED"
[[ "$DECODED" == *'"devicesUsed":0'* ]] || fail "recibo legado não deveria contar dispositivo: $DECODED"
ok "modo compatível aceita cliente sem deviceId"

# 17. deviceId malformado continua rejeitado mesmo em modo compatível.
CODE=$(curl -s -o "$TMP_DIR/out.json" -w "%{http_code}" -X POST "http://127.0.0.1:$PORT/api/license/verify" \
    -H "Content-Type: application/json" -d "{\"email\":\"$LEGACY_EMAIL\",\"idToken\":\"$TOK_LEGACY\",\"deviceId\":\"ab\"}")
[[ "$CODE" == "400" ]] || fail "deviceId malformado deveria dar 400, obteve $CODE: $(cat "$TMP_DIR/out.json")"
ok "deviceId malformado continua rejeitado"

echo "[license] SUCESSO: $PASS verificações passaram."

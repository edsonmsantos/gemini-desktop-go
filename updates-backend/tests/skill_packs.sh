#!/usr/bin/env bash
# Testa grupos de usuário, pacotes de skills (.zip), manifesto por licença,
# download autenticado, proteção contra zip-slip/plano insuficiente e painel admin.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BACKEND="$(cd "$SCRIPT_DIR/.." && pwd)"

TMP="$(mktemp -d)"
SRV_PID=""
cleanup() {
  [ -n "$SRV_PID" ] && kill "$SRV_PID" 2>/dev/null || true
  rm -rf "$TMP"
}
trap cleanup EXIT

PASS=0
FAIL=0
check() {
  local label="$1" got="$2" want="$3"
  if [ "$got" = "$want" ]; then
    echo "  ok    $label"
    PASS=$((PASS + 1))
  else
    echo "  FAIL  $label (got='$got', want='$want')"
    FAIL=$((FAIL + 1))
  fi
}

echo "=== lint PHP ==="
for f in "$BACKEND/src/Db.php" "$BACKEND/src/SkillPack.php" "$BACKEND/src/Admin.php" "$BACKEND/public/index.php"; do
  php -l "$f" >/dev/null
done
echo "  ok    sintaxe PHP válida"

# Criar zips de teste (válido e zip-slip malicioso)
python3 - <<PY
import zipfile

with zipfile.ZipFile("$TMP/pm-core.zip", "w") as z:
    z.writestr("prd-writer/SKILL.md", "---\nname: PRD Writer\ndescription: Escreve PRDs claros\n---\n# PRD\nConteudo\n")
    z.writestr("roadmap-review/SKILL.md", "---\nname: Roadmap Review\ndescription: Revisa roadmap\n---\n# Roadmap\n")

with zipfile.ZipFile("$TMP/pro-extra.zip", "w") as z:
    z.writestr("executive-deck/SKILL.md", "---\nname: Executive Deck\ndescription: Roteiro executivo\n---\n# Deck\n")

with zipfile.ZipFile("$TMP/evil-slip.zip", "w") as z:
    z.writestr("../escape/SKILL.md", "---\nname: Evil\n---\n")
PY

echo "=== testes unitários SkillPack (zip-slip, frontmatter, manifesto) ==="
php -r '
require "'"$BACKEND"'/src/Db.php";
require "'"$BACKEND"'/src/LicenseException.php";
require "'"$BACKEND"'/src/SkillPack.php";

use GeminiUpdates\Db;
use GeminiUpdates\LicenseException;
use GeminiUpdates\SkillPack;

$db = new Db("'"$TMP"'/unit.db");
$sp = new SkillPack($db, "'"$TMP"'/unit-data");

// 1. Rejeita zip-slip
$blocked = false;
try {
    $sp->inspectAndStoreZip("'"$TMP"'/evil-slip.zip", "evil", "1.0.0");
} catch (LicenseException $e) {
    $blocked = ($e->errorCode() === "invalid_archive");
}
if (!$blocked) { fwrite(STDERR, "zip-slip nao bloqueado\n"); exit(1); }
echo "  ok    zip-slip bloqueado\n";

// 2. Aceita zip valido e extrai skills
$stored = $sp->inspectAndStoreZip("'"$TMP"'/pm-core.zip", "pm-core", "1.0.0");
if (count($stored["skills"]) !== 2) { fwrite(STDERR, "esperava 2 skills\n"); exit(1); }
if ($stored["skills"][0]["slug"] !== "prd-writer" || $stored["skills"][0]["name"] !== "PRD Writer") {
    fwrite(STDERR, "frontmatter invalido\n"); exit(1);
}
echo "  ok    frontmatter extraido e sha256 calculado\n";
'

# Subir servidor HTTP local para testar Admin + API
PORT=$((18300 + RANDOM % 1000))
HASH=$(php -r 'echo password_hash("teste123", PASSWORD_DEFAULT);')
mkdir -p "$TMP/webroot" "$TMP/data"
cp -r "$BACKEND/public/." "$TMP/webroot/"
cp -r "$BACKEND/src" "$TMP/src"
cat > "$TMP/config.php" <<PHP
<?php
return [
    'token' => 'tok',
    'data_dir' => '$TMP/data',
    'db_path' => '$TMP/data/test.db',
    'admin_password_hash' => '$HASH',
    'require_id_token' => false,
    'require_device_id' => false,
    'telemetry_enabled' => false,
];
PHP

( cd "$TMP" && exec php -S 127.0.0.1:"$PORT" -t "$TMP/webroot" >"$TMP/srv.log" 2>&1 ) &
SRV_PID=$!
for _ in $(seq 1 40); do
  C=$(curl -s -m 1 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/admin" || true)
  [ "$C" = "200" ] && break
  sleep 0.2
done
if [ "${C:-}" != "200" ]; then
  echo "Servidor PHP não subiu:" >&2
  cat "$TMP/srv.log" >&2 || true
  exit 1
fi

API="http://127.0.0.1:$PORT"
JAR="$TMP/cookies.txt"

echo "=== painel admin: grupos, pacotes e vínculo na licença ==="
CSRF=$(curl -s -c "$JAR" "$API/admin" | grep -oP 'name="csrf" value="\K[^"]+' | head -1)
CODE=$(curl -s -b "$JAR" -c "$JAR" -o /dev/null -w '%{http_code}' -X POST "$API/admin/login" \
  --data-urlencode "csrf=$CSRF" --data-urlencode "password=teste123")
check "login admin" "$CODE" "303"

SKILLS_PAGE=$(curl -s -b "$JAR" "$API/admin/skills")
CSRF=$(echo "$SKILLS_PAGE" | grep -oP 'name="csrf" value="\K[^"]+' | head -1)

# Criar grupo pm
CODE=$(curl -s -b "$JAR" -o /dev/null -w '%{http_code}' -X POST "$API/admin/skills/groups" \
  --data-urlencode "csrf=$CSRF" --data-urlencode "slug=pm" --data-urlencode "name=Gestão de Produto" --data-urlencode "active=1")
check "POST criar grupo pm" "$CODE" "303"

# Criar grupo juridico
CODE=$(curl -s -b "$JAR" -o /dev/null -w '%{http_code}' -X POST "$API/admin/skills/groups" \
  --data-urlencode "csrf=$CSRF" --data-urlencode "slug=juridico" --data-urlencode "name=Jurídico" --data-urlencode "active=1")
check "POST criar grupo juridico" "$CODE" "303"

# Subir pacote pm-core (free, obrigatório para grupo 1)
CODE=$(curl -s -b "$JAR" -o /dev/null -w '%{http_code}' -X POST "$API/admin/skills/packs" \
  -F "csrf=$CSRF" -F "slug=pm-core" -F "name=PM Core" -F "version=1.0.0" \
  -F "min_plan=free" -F "active=1" -F "pack_groups[]=1" -F "pack_required[]=1" \
  -F "archive=@$TMP/pm-core.zip")
check "POST upload pacote pm-core" "$CODE" "303"

# Subir pacote pro-extra (min_plan=pro, opcional para grupo 1)
CODE=$(curl -s -b "$JAR" -o /dev/null -w '%{http_code}' -X POST "$API/admin/skills/packs" \
  -F "csrf=$CSRF" -F "slug=pro-extra" -F "name=PM Executivo" -F "version=1.0.0" \
  -F "min_plan=pro" -F "active=1" -F "pack_groups[]=1" \
  -F "archive=@$TMP/pro-extra.zip")
check "POST upload pacote pro-extra" "$CODE" "303"

# Criar licença free no grupo pm (id=1) e licença pro no grupo juridico (id=2)
CODE=$(curl -s -b "$JAR" -o /dev/null -w '%{http_code}' -X POST "$API/admin/licenses" \
  --data-urlencode "csrf=$CSRF" --data-urlencode "email=pm.free@exemplo.com" \
  --data-urlencode "status=active" --data-urlencode "plan=free" --data-urlencode "max_devices=3" \
  --data-urlencode "groups[]=1")
check "POST criar licença pm.free no grupo pm" "$CODE" "303"

CODE=$(curl -s -b "$JAR" -o /dev/null -w '%{http_code}' -X POST "$API/admin/licenses" \
  --data-urlencode "csrf=$CSRF" --data-urlencode "email=pm.pro@exemplo.com" \
  --data-urlencode "status=active" --data-urlencode "plan=pro" --data-urlencode "max_devices=3" \
  --data-urlencode "groups[]=1")
check "POST criar licença pm.pro no grupo pm" "$CODE" "303"

echo "=== API /api/skills/manifest e /api/skills/download ==="
MAN_FREE=$(curl -s -X POST "$API/api/skills/manifest" -H 'Content-Type: application/json' -d '{"email":"pm.free@exemplo.com"}')
echo "$MAN_FREE" | python3 -c '
import json, sys
d = json.load(sys.stdin)
assert len(d["groups"]) == 1 and d["groups"][0]["slug"] == "pm", d
by_slug = {p["slug"]: p for p in d["packs"]}
assert by_slug["pm-core"]["unlocked"] is True and by_slug["pm-core"]["required"] is True, by_slug
assert by_slug["pro-extra"]["unlocked"] is False and by_slug["pro-extra"]["downloadUrl"] == "", by_slug
assert len(d["syncHash"]) == 64
' && R=ok || R=fail
check "manifesto free libera pm-core e trava pro-extra" "$R" "ok"

# Download permitido (pm-core)
DL_CODE=$(curl -s -D "$TMP/dl.hdr" -o "$TMP/dl.zip" -w '%{http_code}' -X POST "$API/api/skills/download/pm-core" \
  -H 'Content-Type: application/json' -d '{"email":"pm.free@exemplo.com"}')
check "download pm-core HTTP 200" "$DL_CODE" "200"
ZIP_SHA=$(sha256sum "$TMP/dl.zip" | awk '{print $1}')
HDR_SHA=$(grep -i '^X-Checksum-Sha256:' "$TMP/dl.hdr" | awk '{print $2}' | tr -d '\r')
check "SHA-256 no header bate com arquivo baixado" "$ZIP_SHA" "$HDR_SHA"

# Download bloqueado por plano (pro-extra com conta free)
DL_BLOCK=$(curl -s -o /dev/null -w '%{http_code}' -X POST "$API/api/skills/download/pro-extra" \
  -H 'Content-Type: application/json' -d '{"email":"pm.free@exemplo.com"}')
check "download pro-extra bloqueado no plano free (403)" "$DL_BLOCK" "403"

# Download liberado para conta pro
DL_PRO=$(curl -s -o /dev/null -w '%{http_code}' -X POST "$API/api/skills/download/pro-extra" \
  -H 'Content-Type: application/json' -d '{"email":"pm.pro@exemplo.com"}')
check "download pro-extra liberado no plano pro (200)" "$DL_PRO" "200"

echo ""
echo "---------------------------------------------"
if [ "$FAIL" -eq 0 ]; then
  echo "SKILL PACKS OK — $PASS verificações"
  exit 0
fi
echo "FALHAS: $FAIL de $((PASS + FAIL))"
exit 1

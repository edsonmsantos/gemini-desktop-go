#!/usr/bin/env bash
# ==============================================================================
# Valida os schemas MCP do SICAP, limpa o cache local de tools do agy e
# reinicia a instância principal do Gemini Desktop com segurança (sem derrubar
# sessões avulsas do agy em terminais).
#
# Uso:
#   ./scripts/refresh-mcp-and-restart.sh [opções]
#
# Opções:
#   --delay <seg>     Aguarda N segundos antes de reiniciar (útil quando
#                     chamado de dentro de uma conversa do próprio app).
#   --check-only      Executa apenas as validações (PHP, bridge e schema MCP)
#                     sem limpar cache nem reiniciar o aplicativo.
#   --deploy-sicap    Executa também scripts/deploy.sh no repo SICAP-BOPE antes
#                     de reiniciar o aplicativo local.
#   --bin <caminho>   Caminho do binário geminidesktop-go.
#   -h, --help        Mostra esta ajuda.
# ==============================================================================
set -euo pipefail

BIN="${HOME}/.local/share/geminidesktop/geminidesktop-go"
SICAP_DIR="${SICAP_DIR:-${HOME}/Documentos/Github/SICAP-BOPE}"
BRIDGE_JS="${SICAP_DIR}/scripts/mcp-sicap-bridge.cjs"
TOOL_PHP="${SICAP_DIR}/app/Mcp/Tools/CadastrarPessoaTool.php"
MCP_CACHE_DIR="${HOME}/.gemini/antigravity-cli/mcp/sicap"
LOG_FILE="${HOME}/.geminidesktop/logs/refresh-mcp-restart.log"

DELAY=0
CHECK_ONLY=0
DEPLOY_SICAP=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --delay)
      DELAY="${2:-0}"
      shift 2
      ;;
    --check-only)
      CHECK_ONLY=1
      shift
      ;;
    --deploy-sicap)
      DEPLOY_SICAP=1
      shift
      ;;
    --bin)
      BIN="${2:-$BIN}"
      shift 2
      ;;
    -h|--help)
      sed -n '2,20p' "$0"
      exit 0
      ;;
    *)
      echo "Opção desconhecida: $1" >&2
      exit 1
      ;;
  esac
done

log() {
  printf '[%s] %s\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$*"
}

resolve_node() {
  if command -v node >/dev/null 2>&1; then
    command -v node
    return 0
  fi
  local candidate
  for candidate in \
    "${HOME}/.config/nvm/versions/node/"*/bin/node \
    "${HOME}/.nvm/versions/node/"*/bin/node; do
    if [[ -x "$candidate" ]]; then
      echo "$candidate"
    fi
  done | tail -n 1
}

find_main_app_pids() {
  # Seleciona apenas o processo principal do aplicativo (sem subcomandos como
  # mcp-bridge / mcp-telegram lançados por outras sessões do agy).
  local pid cmdline
  for proc_dir in /proc/[0-9]*; do
    pid="${proc_dir##*/}"
    [[ -r "${proc_dir}/cmdline" ]] || continue
    cmdline="$(tr '\0' '\n' < "${proc_dir}/cmdline" 2>/dev/null || true)"
    local arg0 arg1
    arg0="$(printf '%s\n' "$cmdline" | sed -n '1p')"
    arg1="$(printf '%s\n' "$cmdline" | sed -n '2p')"
    if [[ "$arg0" == "$BIN" && -z "$arg1" ]]; then
      echo "$pid"
    fi
  done
}

run_validations() {
  local node_bin
  node_bin="$(resolve_node || true)"
  if [[ -z "$node_bin" || ! -x "$node_bin" ]]; then
    echo "Erro: node não encontrado no PATH nem em nvm." >&2
    exit 1
  fi

  if [[ -f "$TOOL_PHP" ]] && command -v php >/dev/null 2>&1; then
    log "1/3 Validando sintaxe PHP de CadastrarPessoaTool.php..."
    php -l "$TOOL_PHP"
  fi

  if [[ ! -f "$BRIDGE_JS" ]]; then
    echo "Erro: bridge não encontrada em $BRIDGE_JS" >&2
    exit 1
  fi

  log "2/3 Validando sintaxe JS de mcp-sicap-bridge.cjs..."
  "$node_bin" -c "$BRIDGE_JS"

  log "3/3 Testando tools/list ao vivo via mcp-sicap-bridge.cjs..."
  python3 - "$node_bin" "$BRIDGE_JS" <<'PYEOF'
import json
import subprocess
import sys

node_bin, bridge_js = sys.argv[1], sys.argv[2]
p = subprocess.Popen(
    [node_bin, bridge_js],
    stdin=subprocess.PIPE,
    stdout=subprocess.PIPE,
    stderr=subprocess.PIPE,
    text=True,
)
reqs = [
    {
        "jsonrpc": "2.0",
        "id": 1,
        "method": "initialize",
        "params": {
            "protocolVersion": "2024-11-05",
            "capabilities": {},
            "clientInfo": {"name": "refresh-check", "version": "1.0"},
        },
    },
    {"jsonrpc": "2.0", "method": "notifications/initialized"},
    {"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": {}},
]
out, err = p.communicate("\n".join(json.dumps(r) for r in reqs) + "\n", timeout=30)
tools_msg = None
for line in out.splitlines():
    line = line.strip()
    if not line:
        continue
    msg = json.loads(line)
    if msg.get("id") == 2:
        tools_msg = msg
        break

if not tools_msg or "result" not in tools_msg or "tools" not in tools_msg["result"]:
    sys.stderr.write(f"Resposta inválida de tools/list: {out}\n{err}\n")
    sys.exit(1)

missing = []
def scan(obj, path):
    if isinstance(obj, dict):
        if obj.get("type") == "array" and "items" not in obj:
            missing.append(path)
        for k, v in obj.items():
            scan(v, f"{path}.{k}")
    elif isinstance(obj, list):
        for i, v in enumerate(obj):
            scan(v, f"{path}[{i}]")

tools = tools_msg["result"]["tools"]
for t in tools:
    scan(t.get("inputSchema", {}), t.get("name", "?"))

if missing:
    sys.stderr.write(f"Campos array sem items encontrados: {missing}\n")
    sys.exit(1)

print(f"OK: {len(tools)} tools validadas, 0 campos array sem items.")
PYEOF
}

mkdir -p "$(dirname "$LOG_FILE")"

run_validations

if [[ "$CHECK_ONLY" -eq 1 ]]; then
  log "Modo --check-only concluído com sucesso."
  exit 0
fi

if [[ ! -x "$BIN" ]]; then
  echo "Erro: binário não encontrado ou sem permissão de execução: $BIN" >&2
  exit 1
fi

if [[ "$DEPLOY_SICAP" -eq 1 ]]; then
  if [[ -x "${SICAP_DIR}/scripts/deploy.sh" ]]; then
    log "Executando deploy do SICAP-BOPE..."
    (cd "$SICAP_DIR" && ./scripts/deploy.sh)
  else
    echo "Erro: ${SICAP_DIR}/scripts/deploy.sh não encontrado." >&2
    exit 1
  fi
fi

if [[ "$DELAY" != "0" ]]; then
  log "Aguardando ${DELAY}s antes de reiniciar o Gemini Desktop..."
  sleep "$DELAY"
fi

# Captura variáveis da sessão gráfica do processo principal atual
DISP="${DISPLAY:-:0}"
XAUTH="${XAUTHORITY:-$HOME/.Xauthority}"
WAYLAND="${WAYLAND_DISPLAY:-}"
DBUS="${DBUS_SESSION_BUS_ADDRESS:-unix:path=/run/user/$(id -u)/bus}"
XDGRUN="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}"

mapfile -t PIDS < <(find_main_app_pids)

if [[ ${#PIDS[@]} -gt 0 ]]; then
  first_pid="${PIDS[0]}"
  if [[ -r "/proc/${first_pid}/environ" ]]; then
    read_env() {
      tr '\0' '\n' < "/proc/${first_pid}/environ" | grep -m1 "^${1}=" | cut -d= -f2- || true
    }
    v="$(read_env DISPLAY)"; [[ -n "$v" ]] && DISP="$v"
    v="$(read_env XAUTHORITY)"; [[ -n "$v" ]] && XAUTH="$v"
    v="$(read_env WAYLAND_DISPLAY)"; [[ -n "$v" ]] && WAYLAND="$v"
    v="$(read_env DBUS_SESSION_BUS_ADDRESS)"; [[ -n "$v" ]] && DBUS="$v"
    v="$(read_env XDG_RUNTIME_DIR)"; [[ -n "$v" ]] && XDGRUN="$v"
  fi

  log "Encerrando instância principal do Gemini Desktop (PIDs: ${PIDS[*]})..."
  for pid in "${PIDS[@]}"; do
    kill "$pid" 2>/dev/null || true
  done

  for _ in $(seq 1 30); do
    alive=0
    for pid in "${PIDS[@]}"; do
      if kill -0 "$pid" 2>/dev/null; then
        alive=1
      fi
    done
    [[ "$alive" -eq 0 ]] && break
    sleep 0.2
  done

  for pid in "${PIDS[@]}"; do
    if kill -0 "$pid" 2>/dev/null; then
      kill -9 "$pid" 2>/dev/null || true
    fi
  done
else
  log "Nenhuma instância principal do Gemini Desktop estava em execução."
fi

if [[ -d "$MCP_CACHE_DIR" ]]; then
  log "Limpando cache antigo de schemas MCP em $MCP_CACHE_DIR..."
  rm -rf "$MCP_CACHE_DIR"
fi

log "Iniciando nova instância do Gemini Desktop..."
if command -v systemd-run >/dev/null 2>&1 && systemctl --user is-active default.target >/dev/null 2>&1; then
  systemd-run --user --collect --no-block \
    --setenv="DISPLAY=$DISP" \
    --setenv="XAUTHORITY=$XAUTH" \
    --setenv="WAYLAND_DISPLAY=$WAYLAND" \
    --setenv="DBUS_SESSION_BUS_ADDRESS=$DBUS" \
    --setenv="XDG_RUNTIME_DIR=$XDGRUN" \
    "$BIN" >/dev/null 2>&1
else
  DISPLAY="$DISP" \
  XAUTHORITY="$XAUTH" \
  WAYLAND_DISPLAY="$WAYLAND" \
  DBUS_SESSION_BUS_ADDRESS="$DBUS" \
  XDG_RUNTIME_DIR="$XDGRUN" \
  setsid -f "$BIN" </dev/null >/dev/null 2>&1
fi

log "Aguardando novo processo e regeneração do schema MCP cadastrar_pessoa.json..."
new_pids=""
cache_ok=0
for _ in $(seq 1 40); do
  new_pids="$(find_main_app_pids | tr '\n' ' ' | xargs || true)"
  if [[ -n "$new_pids" && -f "${MCP_CACHE_DIR}/cadastrar_pessoa.json" ]]; then
    if python3 - "${MCP_CACHE_DIR}/cadastrar_pessoa.json" <<'PYEOF' 2>/dev/null
import json, sys
d = json.load(open(sys.argv[1]))
props = d.get("parameters", {}).get("properties", {})
for f in ("enderecos", "veiculos", "tags", "vinculos"):
    if "items" not in props.get(f, {}):
        sys.exit(1)
PYEOF
    then
      cache_ok=1
      break
    fi
  fi
  sleep 0.5
done

if [[ -n "$new_pids" ]]; then
  log "Gemini Desktop reiniciado com sucesso (PID: $new_pids)."
else
  log "Aviso: novo PID ainda não detectado após 20s; confira ~/.geminidesktop/logs/geminidesktop.log."
fi

if [[ "$cache_ok" -eq 1 ]]; then
  log "Cache MCP atualizado com sucesso (${MCP_CACHE_DIR}/cadastrar_pessoa.json contém 'items')."
else
  log "Nota: o cache ${MCP_CACHE_DIR}/cadastrar_pessoa.json será atualizado assim que o agy conectar ao MCP sicap."
fi

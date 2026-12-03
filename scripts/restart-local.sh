#!/usr/bin/env bash
# ==============================================================================
# Reinicia a instância local do Gemini Desktop fora da árvore do processo pai.
# Uso:
#   ./scripts/restart-local.sh [--delay <segundos>] [--bin <caminho>]
# ==============================================================================
set -euo pipefail

BIN="${HOME}/.local/share/geminidesktop/geminidesktop-go"
DELAY=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --delay)
      DELAY="${2:-0}"
      shift 2
      ;;
    --bin)
      BIN="${2:-$BIN}"
      shift 2
      ;;
    *)
      echo "Uso: $0 [--delay <segundos>] [--bin <caminho>]" >&2
      exit 1
      ;;
  esac
done

if [[ ! -x "$BIN" ]]; then
  echo "Erro: binário não encontrado ou sem permissão de execução: $BIN" >&2
  exit 1
fi

if [[ "$DELAY" != "0" ]]; then
  sleep "$DELAY"
fi

# Captura variáveis da sessão gráfica do processo atual (se estiver rodando)
DISP="${DISPLAY:-:0}"
XAUTH="${XAUTHORITY:-$HOME/.Xauthority}"
WAYLAND="${WAYLAND_DISPLAY:-}"
DBUS="${DBUS_SESSION_BUS_ADDRESS:-unix:path=/run/user/$(id -u)/bus}"
XDGRUN="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}"

mapfile -t PIDS < <(pgrep -f "^${BIN}( |$)" || true)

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

  for pid in "${PIDS[@]}"; do
    kill "$pid" 2>/dev/null || true
  done

  for _ in $(seq 1 25); do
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
fi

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

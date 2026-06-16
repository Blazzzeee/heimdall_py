#!/usr/bin/env bash
#
# Boots the full Heimdall ecosystem (control plane + node agent + Discord bot)
# from the Nix-built binaries and supervises them. No containers, no tmux.

set -euo pipefail

echo "🛡️  Booting Heimdall ecosystem..."

CTRL_PORT=${HEIMDALL_API_PORT:-8000}
AGENT_PORT=${HEIMDALL_AGENT_PORT:-8001}
PROD=${PROD:-false}
ROOT_DIR="$(cd "$(dirname "$0")" && pwd)"

if [ -f "$ROOT_DIR/.env" ]; then
  set -a
  . "$ROOT_DIR/.env"
  set +a
fi

: "${INFRA_API_KEY:?INFRA_API_KEY is required (set it in .env or the environment)}"
: "${INFRA_API_URL:?INFRA_API_URL is required (set it in .env or the environment)}"
export INFRA_API_URL="${INFRA_API_URL%/}"
export HEIMDALL_API_PORT="$CTRL_PORT"
export HEIMDALL_AGENT_PORT="$AGENT_PORT"

# Build the binaries reproducibly (cached after the first run).
echo "0. Building binaries with Nix..."
nix build "$ROOT_DIR#heimdall" --out-link "$ROOT_DIR/result"
BIN="$ROOT_DIR/result/bin"

mkdir -p "$ROOT_DIR/logs"

API_PID="" AGENT_PID="" BOT_PID=""
cleanup() {
  for pid in "$BOT_PID" "$AGENT_PID" "$API_PID"; do
    [ -n "$pid" ] && kill "$pid" 2>/dev/null || true
  done
  wait 2>/dev/null || true
}
trap cleanup INT TERM EXIT

echo "1. Starting control plane on port $CTRL_PORT..."
"$BIN/heimdall-control" >>"$ROOT_DIR/logs/control.log" 2>&1 &
API_PID="$!"

echo "⏳ Waiting for control plane..."
for _ in $(seq 1 20); do
  if curl -sf "http://localhost:$CTRL_PORT/health" >/dev/null 2>&1; then
    echo "🟢 Control plane is up."
    break
  fi
  sleep 0.5
done

echo "2. Bootstrapping 'local-agent' node..."
curl -sS -X POST "http://127.0.0.1:$CTRL_PORT/nodes" \
  -H "X-API-Key: $INFRA_API_KEY" -H "Content-Type: application/json" \
  -d "{\"name\":\"local-agent\",\"uuid\":\"local-agent\",\"host\":\"http://0.0.0.0:$AGENT_PORT\"}" >/dev/null || true

if [ "${PROD,,}" != "true" ]; then
  echo "3. Registering example services (service-1, worker-1)..."
  for svc in service-1:api_service worker-1:worker_service; do
    name="${svc%%:*}"; dir="${svc##*:}"
    curl -sS -X POST "http://127.0.0.1:$CTRL_PORT/services" \
      -H "X-API-Key: $INFRA_API_KEY" -H "Content-Type: application/json" \
      -d "{\"service\":\"$name\",\"node_name\":\"local-agent\",\"flake\":\"path:$ROOT_DIR/examples/$dir\"}" >/dev/null || true
  done
fi

echo "4. Starting node agent on port $AGENT_PORT..."
"$BIN/heimdall-agent" >>"$ROOT_DIR/logs/agent.log" 2>&1 &
AGENT_PID="$!"

if [ -n "${DISCORD_TOKEN:-}" ]; then
  echo "5. Starting Discord bot..."
  "$BIN/heimdall-bot" >>"$ROOT_DIR/logs/bot.log" 2>&1 &
  BOT_PID="$!"
else
  echo "5. Skipping Discord bot (DISCORD_TOKEN not set)."
fi

echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
echo "✅ Heimdall is up!"
echo "   - Control plane: http://localhost:$CTRL_PORT  (logs/control.log)"
echo "   - Node agent:    http://localhost:$AGENT_PORT  (logs/agent.log)"
[ -n "${DISCORD_TOKEN:-}" ] && echo "   - Discord bot:   active            (logs/bot.log)"
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"

# Keep the script alive so systemd can supervise it; exit if any child dies.
wait -n "$API_PID" "$AGENT_PID" ${BOT_PID:+"$BOT_PID"}
echo "❌ A component exited; shutting down the rest."
exit 1

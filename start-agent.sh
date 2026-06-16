#!/usr/bin/env bash
#
# Starts only the Heimdall node agent (for slave/worker machines).

set -euo pipefail

echo "🚀 Starting Heimdall agent..."

AGENT_PORT=${HEIMDALL_AGENT_PORT:-8001}
ROOT_DIR="$(cd "$(dirname "$0")" && pwd)"

if [ -f "$ROOT_DIR/.env" ]; then
  set -a
  . "$ROOT_DIR/.env"
  set +a
fi

: "${INFRA_API_KEY:?INFRA_API_KEY is required (set it in .env or the environment)}"
: "${INFRA_API_URL:?INFRA_API_URL is required (set it in .env or the environment)}"
export INFRA_API_URL="${INFRA_API_URL%/}"
export HEIMDALL_AGENT_PORT="$AGENT_PORT"

echo "0. Building agent with Nix..."
nix build "$ROOT_DIR#heimdall" --out-link "$ROOT_DIR/result"

mkdir -p "$ROOT_DIR/logs"
echo "⚡ Agent listening on port $AGENT_PORT (logs/agent.log)"
exec "$ROOT_DIR/result/bin/heimdall-agent" >>"$ROOT_DIR/logs/agent.log" 2>&1

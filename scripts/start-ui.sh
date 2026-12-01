#!/usr/bin/env bash
# Build the web UI and serve it on http://127.0.0.1:${UI_PORT:-5173}, proxying /api/<persona> to the REST
# APIs started by start-apis.sh (API_BASE must match, default 8081).
set -euo pipefail
PORT=${UI_PORT:-5173}
cd "$(dirname "$0")/../ui"
[ -d node_modules ] || npm ci --no-audit --no-fund
npm run build >/dev/null
mkdir -p ../.run
# Run vite itself (not via npm) so the recorded PID is the server process.
nohup ./node_modules/.bin/vite preview --port "$PORT" --host 127.0.0.1 --strictPort >../.run/ui.log 2>&1 &
echo $! > ../.run/ui.pid
for _ in $(seq 1 30); do curl -fs "127.0.0.1:$PORT" >/dev/null && break; sleep 1; done
curl -fs "127.0.0.1:$PORT" >/dev/null || { echo "UI failed to start, see .run/ui.log" >&2; exit 1; }
echo "UI on http://127.0.0.1:$PORT (log: .run/ui.log)"

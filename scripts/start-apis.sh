#!/usr/bin/env bash
# Export a connection profile + wallet per org and start one REST API per identity:
#   (ports from API_BASE, default 8081)
#   8081 Manufacturer/plant-operator   8082 Distributor/dispatcher
#   8083 Retailer/store-manager (+ public trace endpoints)
#   8084 Regulator/inspector           8085 Regulator/recall-officer
set -euo pipefail
cd "$(dirname "$0")/.."
. scripts/lib.sh   # sets FC to the fabricctl binary
BASE=${API_BASE:-8081}   # ports BASE..BASE+4
# Re-runnable: stop this project's APIs from a previous run (not the UI), then the ports must be free.
scripts/stop-apis.sh --apis >/dev/null
sleep 1
for port in $(seq "$BASE" $((BASE+4))); do
  if (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then
    echo "port $port is in use by another program: free it, or set API_BASE to use other ports" >&2
    exit 1
  fi
done
mkdir -p .profiles .run
(cd client && go build -o ../.run/scapi ./cmd/scapi)
for org in Manufacturer Distributor Retailer Regulator; do
  "$FC" profile "$org" -O ".profiles/$org" >/dev/null
done
start() { # port org user [extra flags]
  local port=$1 org=$2 user=$3; shift 3
  ./.run/scapi -profile ".profiles/$org" -user "$user" -listen "127.0.0.1:$port" "$@" >".run/api-$port.log" 2>&1 &
  echo $! > ".run/api-$port.pid"
}
start $((BASE+0)) Manufacturer plant-operator
start $((BASE+1)) Distributor dispatcher
start $((BASE+2)) Retailer store-manager -public -public-url http://127.0.0.1:$((BASE+2))
start $((BASE+3)) Regulator inspector
start $((BASE+4)) Regulator recall-officer
for port in $(seq "$BASE" $((BASE+4))); do
  for _ in $(seq 1 30); do curl -fs "127.0.0.1:$port/healthz" >/dev/null && break; sleep 1; done
  # The answer must come from the API just started, not from anything else on that port.
  if ! curl -fs "127.0.0.1:$port/healthz" >/dev/null || ! kill -0 "$(cat ".run/api-$port.pid")" 2>/dev/null; then
    echo "API on :$port failed:" >&2; tail -3 ".run/api-$port.log" >&2; exit 1
  fi
done
echo "APIs up on 127.0.0.1:$BASE-$((BASE+4)) (logs in .run/)"

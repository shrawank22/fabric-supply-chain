#!/usr/bin/env bash
# Stop the REST APIs and the UI of this project:
#   scripts/stop-apis.sh          # APIs and UI
#   scripts/stop-apis.sh --apis   # APIs only
# Processes are found by their pid files in .run/ and, on Linux, also by their working directory,
# so APIs whose pid files were lost (e.g. .run/ deleted while they ran) are stopped as well.
cd "$(dirname "$0")/.."
root=$(pwd -P)
apis_only=false; [ "${1:-}" = --apis ] && apis_only=true
files=".run/api-*.pid"; $apis_only || files="$files .run/ui.pid"
pids=""
for f in $files; do [ -f "$f" ] && pids="$pids $(cat "$f")"; rm -f "$f"; done
if [ -d /proc ]; then
  pattern='\.run/scapi '; $apis_only || pattern="$pattern|vite preview"
  for p in $(pgrep -f "$pattern" 2>/dev/null); do
    case "$(readlink "/proc/$p/cwd" 2>/dev/null)" in "$root" | "$root/ui") pids="$pids $p" ;; esac
  done
fi
[ -n "${pids// /}" ] && kill $pids 2>/dev/null
if $apis_only; then echo "APIs stopped"; else echo "APIs and UI stopped"; fi

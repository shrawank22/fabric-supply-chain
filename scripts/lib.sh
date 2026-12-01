#!/usr/bin/env bash
# Sourced by the other scripts, from the repository root. Sets FC to the fabricctl binary:
# $FABRICCTL, else the pinned bin/fabricctl (scripts/get-fabricctl.sh), else fabricctl on PATH.
if [ -n "${FABRICCTL:-}" ]; then
  FC=$FABRICCTL
elif [ -x bin/fabricctl ]; then
  FC=bin/fabricctl
else
  FC=$(command -v fabricctl || true)
fi
[ -n "$FC" ] || { echo "fabricctl not found: run scripts/get-fabricctl.sh (or set FABRICCTL)" >&2; exit 1; }

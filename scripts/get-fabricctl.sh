#!/usr/bin/env bash
# Download the pinned fabricctl release into bin/fabricctl and verify its checksum.
#   scripts/get-fabricctl.sh              # version from the FABRICCTL_VERSION file
#   scripts/get-fabricctl.sh v0.2.0       # a specific release tag
#   FABRICCTL_REPO=acme/fabricctl scripts/get-fabricctl.sh   # a fork (default shrawank22/fabricctl)
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION=${1:-$(tr -d '[:space:]' < FABRICCTL_VERSION)}
REPO=${FABRICCTL_REPO:-shrawank22/fabricctl}

case "$(uname -s)" in Linux) os=linux ;; Darwin) os=darwin ;; *) echo "unsupported OS: $(uname -s)" >&2; exit 1 ;; esac
case "$(uname -m)" in x86_64|amd64) arch=amd64 ;; aarch64|arm64) arch=arm64 ;; *) echo "unsupported CPU: $(uname -m)" >&2; exit 1 ;; esac
asset=fabricctl-$os-$arch
base=https://github.com/$REPO/releases/download/$VERSION

tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
echo "downloading $asset $VERSION from $REPO"
# An authenticated gh can also read releases of private repositories; plain curl only public ones.
if command -v gh >/dev/null && gh auth status >/dev/null 2>&1; then
  gh release download "$VERSION" -R "$REPO" -D "$tmp" -p "$asset" -p SHA256SUMS
else
  curl -fsSL -o "$tmp/$asset" "$base/$asset" ||
    { echo "download failed; if $REPO is private, install gh and run 'gh auth login' (or set GH_TOKEN)" >&2; exit 1; }
  curl -fsSL -o "$tmp/SHA256SUMS" "$base/SHA256SUMS"
fi
want=$(awk -v a="$asset" '$2 == a {print $1}' "$tmp/SHA256SUMS")
[ -n "$want" ] || { echo "no checksum for $asset in SHA256SUMS" >&2; exit 1; }
if command -v sha256sum >/dev/null; then got=$(sha256sum "$tmp/$asset" | cut -d' ' -f1); else got=$(shasum -a 256 "$tmp/$asset" | cut -d' ' -f1); fi
[ "$got" = "$want" ] || { echo "checksum mismatch for $asset" >&2; exit 1; }

mkdir -p bin
install -m 0755 "$tmp/$asset" bin/fabricctl
bin/fabricctl version

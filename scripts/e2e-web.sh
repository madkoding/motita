#!/usr/bin/env bash
# End-to-end test of the web UI: a real browser on a real gateway, with a scripted model.
#
#   ./scripts/e2e-web.sh            builds the agent (and the web UI when it is not built) and tests it
#   ./scripts/e2e-web.sh BINARY     tests a binary that exists already
#
# It needs Node and Playwright with its Chromium. Playwright is NOT a dependency of web/: node finds
# it in NODE_PATH or in a node_modules above this script. Without it:
#
#   npm install --prefix /some/dir playwright@1.63.0 && /some/dir/node_modules/.bin/playwright install chromium
#   NODE_PATH=/some/dir/node_modules ./scripts/e2e-web.sh
#
# Everything runs in a temporary folder with a HOME of its own, on free ports of the loopback.
# Exit codes: 0 every check passed, 1 one failed, 2 it could not run.
set -euo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
OUT="$(mktemp -d "${TMPDIR:-/tmp}/motita-e2e-web.XXXXXX")"
trap 'rm -rf "$OUT"' EXIT

command -v node >/dev/null 2>&1 || { echo "ERROR: node is not on the PATH"; exit 2; }

BINARY="${1:-}"
if [ -z "$BINARY" ]; then
  if [ ! -d "$REPO/internal/webui/assets/assets" ]; then
    echo "==> Building the web UI"
    (cd "$REPO/web" && npm ci && npm run build) || { echo "ERROR: the web UI does not build"; exit 2; }
  fi
  echo "==> Building the agent"
  BINARY="$OUT/motita"
  (cd "$REPO" && go build -o "$BINARY" ./cmd/agent) || { echo "ERROR: the agent does not build"; exit 2; }
fi

node "$REPO/scripts/e2e-web/run.mjs" "$BINARY" "$OUT"

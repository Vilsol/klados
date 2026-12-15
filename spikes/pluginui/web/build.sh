#!/usr/bin/env bash
# Resolves every template into src/models.json and builds the harness into dist/.
set -euo pipefail
web="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$web/../../.." && pwd)"

if [ ! -d "$repo/frontend/node_modules" ]; then
  echo "frontend/node_modules missing: run pnpm install --frozen-lockfile at the repo root" >&2
  exit 1
fi
if [ ! -d "$repo/frontend/src/gen" ]; then
  (cd "$repo" && timeout 300 mise exec -- buf generate)
fi
ln -sfn ../../../frontend/node_modules "$web/node_modules"

(cd "$web/.." && timeout 300 mise exec -- go run ./cmd/resolve) > "$web/src/models.json.tmp"
mv "$web/src/models.json.tmp" "$web/src/models.json"

cd "$web"
timeout 300 mise exec -- node node_modules/vite/bin/vite.js build --logLevel warn

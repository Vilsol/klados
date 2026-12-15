#!/usr/bin/env bash
# Builds the harness and serves it on http://127.0.0.1:${PORT:-5180} until interrupted.
set -euo pipefail
web="$(cd "$(dirname "$0")" && pwd)"
"$web/build.sh"
cd "$web"
exec mise exec -- node node_modules/vite/bin/vite.js preview --host 127.0.0.1 --port "${PORT:-5180}" --strictPort

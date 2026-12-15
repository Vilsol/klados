#!/usr/bin/env bash
# Builds the harness and screenshots every entry into ../screenshots/web-*.png
# with headless Chromium in a throwaway HOME (no display, no session bus).
set -euo pipefail
web="$(cd "$(dirname "$0")" && pwd)"
"$web/build.sh"

out="$web/../screenshots"
mkdir -p "$out"
work="$(mktemp -d "${TMPDIR:-/tmp}/pluginui-shoot-XXXXXX")"
trap 'rm -rf "$work"' EXIT
node_bin="$(dirname "$(mise exec -- which node)")"

timeout 300 taskset -c 0-5 env -i \
  PATH="$node_bin:/usr/bin:/bin" HOME="$work" TMPDIR="$work" \
  XDG_CONFIG_HOME="$work/.config" XDG_CACHE_HOME="$work/.cache" XDG_RUNTIME_DIR="$work" \
  NODE_PATH="$(mise where npm:playwright-core)/node_modules" \
  KLADOS_CHROMIUM="${KLADOS_CHROMIUM:-$(command -v chromium)}" \
  node "$web/shoot.mjs" "$web/dist" "$out"

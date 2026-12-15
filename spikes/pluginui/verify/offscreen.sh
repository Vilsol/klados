#!/usr/bin/env bash
# Renders every gallery entry with go-gui's CPU renderer, no display server
# at all, into screenshots/gogui-offscreen-<name>.png. Run inside
# `nix develop path:$PWD/spikes/nativeui#verify` (for DejaVu fonts).
#
#   verify/offscreen.sh <binary>
set -euo pipefail
bin=$1
out="$(cd "$(dirname "$0")/.." && pwd)/screenshots"
mkdir -p "$out"
sb="$(mktemp -d)"
trap 'rm -rf "$sb"' EXIT
mkdir -p "$sb/run" && chmod 700 "$sb/run"
env -i PATH="$PATH" HOME="$sb" TMPDIR="$sb" XDG_RUNTIME_DIR="$sb/run" \
	XDG_CONFIG_HOME="$sb/config" XDG_DATA_HOME="$sb/data" XDG_STATE_HOME="$sb/state" XDG_CACHE_HOME="$sb/cache" \
	DBUS_SESSION_BUS_ADDRESS="unix:path=$sb/no-bus" XDG_DATA_DIRS="$SPIKE_FONTS_SHARE" GOMAXPROCS=6 \
	timeout 200 "$bin" --screenshot-dir "$out"

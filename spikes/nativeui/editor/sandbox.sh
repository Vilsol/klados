#!/usr/bin/env bash
# Runs a command (a go test, the demo) with a throwaway HOME and XDG tree,
# no KUBECONFIG, no display, no session bus, at most half the cores, and a
# hard timeout (SANDBOX_TIMEOUT, default 900 s). Run it under `mise exec`
# (or a mise task) so `go` is the pinned toolchain.
#
#   sandbox.sh <command> [args...]
set -euo pipefail
export GOCACHE="$(go env GOCACHE)" GOMODCACHE="$(go env GOMODCACHE)"
sb="$(mktemp -d)"
trap 'rm -rf "$sb"' EXIT
mkdir -p "$sb/run" && chmod 700 "$sb/run"
exec env -u KUBECONFIG -u WAYLAND_DISPLAY -u DISPLAY -u DBUS_SESSION_BUS_ADDRESS \
  HOME="$sb" XDG_CONFIG_HOME="$sb/.config" XDG_STATE_HOME="$sb/.local/state" XDG_DATA_HOME="$sb/.local/share" \
  XDG_CACHE_HOME="$sb/.cache" XDG_RUNTIME_DIR="$sb/run" TMPDIR="$sb" GOMAXPROCS="${GOMAXPROCS:-6}" \
  timeout "${SANDBOX_TIMEOUT:-900}" "$@"

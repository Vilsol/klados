#!/usr/bin/env bash
# Drives the shell demo under Xvfb with software rendering and saves
# screenshots (spikes/nativeui/screenshots/shell-*.png). Run inside
# `nix develop path:$PWD/spikes/nativeui#verify` (the spike:shell:verify
# task does). It never touches the session's display, compositor or
# D-Bus: the demo runs under `env -i` with a throwaway HOME/XDG tree,
# DBUS_SESSION_BUS_ADDRESS pointing at a socket that does not exist (go-gui
# connects to the session bus for AT-SPI on every window's first frame),
# no WAYLAND_DISPLAY, and Mesa's llvmpipe.
#
#   verify/shell-xvfb.sh <binary> <name> [script] [demo args...]
#
# script is a file of steps sourced after the window is up (default: the
# full walk-through below); SHELL_W/SHELL_H size the screen.
set -euo pipefail
bin=$1 name=$2
script=${3:-}
shift 2
[ $# -gt 0 ] && shift
out="$(cd "$(dirname "$0")/.." && pwd)/screenshots"
mkdir -p "$out"
W=${SHELL_W:-1600} H=${SHELL_H:-1000}
sb="$(mktemp -d "${SPIKE_TMP:-${TMPDIR:-/tmp}}/shell-xvfb.XXXXXX")"
mkdir -p "$sb/run" && chmod 700 "$sb/run"
disp=171
while [ -e "/tmp/.X11-unix/X$disp" ] || [ -e "/tmp/.X$disp-lock" ]; do disp=$((disp + 1)); done
Xvfb ":$disp" -screen 0 "${W}x${H}x24" -nolisten tcp >"$sb/xvfb.log" 2>&1 &
xvfb=$!
demo=
cleanup() {
	[ -n "$demo" ] && kill "$demo" 2>/dev/null || true
	kill "$xvfb" 2>/dev/null || true
	wait 2>/dev/null || true
	rm -rf "$sb"
}
trap cleanup EXIT
for _ in $(seq 50); do [ -e "/tmp/.X11-unix/X$disp" ] && break; sleep 0.1; done
export DISPLAY=":$disp"
x() { env -i PATH="$PATH" DISPLAY="$DISPLAY" HOME="$sb" LANG=C.UTF-8 LC_ALL=C.UTF-8 xdotool "$@"; }
shot() { env -i PATH="$PATH" DISPLAY="$DISPLAY" HOME="$sb" import -window root "$out/$name-$1.png"; echo "saved $name-$1.png"; }
key() { x key --delay 80 "$@"; sleep 0.6; }
typ() { x type --delay 40 "$1"; sleep 0.5; }
click() { x mousemove "$1" "$2" click "${3:-1}"; sleep 0.7; }

env -i PATH="$PATH" HOME="$sb" TMPDIR="$sb" XDG_RUNTIME_DIR="$sb/run" DISPLAY="$DISPLAY" \
	XDG_CONFIG_HOME="$sb/config" XDG_DATA_HOME="$sb/data" XDG_STATE_HOME="$sb/state" XDG_CACHE_HOME="$sb/cache" \
	DBUS_SESSION_BUS_ADDRESS="unix:path=$sb/no-bus" XDG_DATA_DIRS="$SPIKE_FONTS_SHARE${SPIKE_EXTRA_FONTS:+:$SPIKE_EXTRA_FONTS}" \
	LD_LIBRARY_PATH="$SPIKE_GOGUI_LIBS:$MESA_LIB" \
	__EGL_VENDOR_LIBRARY_FILENAMES="$MESA_EGL_VENDOR" LIBGL_ALWAYS_SOFTWARE=1 GALLIUM_DRIVER=llvmpipe \
	GOGUI_WAYLAND=0 GOGUI_RENDERER=gl KLADOS_LOG_LEVEL=warn GOMAXPROCS=6 ${SPIKE_ENV:-} \
	timeout "${SHELL_TIMEOUT:-500}" "$bin" "$@" >"$out/$name-run.log" 2>&1 &
demo=$!

wid=
for _ in $(seq 150); do
	wid=$(x search --name "klados native shell" 2>/dev/null | head -1 || true)
	[ -n "$wid" ] && break
	sleep 0.2
done
[ -n "$wid" ] || { echo "no window; log:"; cat "$out/$name-run.log"; exit 1; }
if [ -z "${SHELL_NO_RESIZE:-}" ]; then x windowmove "$wid" 0 0 windowsize "$wid" "$W" "$H" windowfocus "$wid"; else x windowfocus "$wid"; fi
sleep 5

if [ -n "$script" ]; then
	# shellcheck disable=SC1090
	. "$script"
else
	. "$(dirname "$0")/shell-steps.sh"
fi
[ -n "${demo_exited:-}" ] || kill -0 "$demo" 2>/dev/null || { echo "demo exited early; log:"; tail -40 "$out/$name-run.log"; exit 1; }

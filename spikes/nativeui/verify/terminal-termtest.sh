#!/usr/bin/env bash
# Runs the terminal demo's scripted measurements (SPIKE_TERM_TEST=1) under
# Xvfb with software rendering and prints the TERMTEST lines. Software
# rendering makes submit times and frame intervals meaningless; the
# emulator's and widget's CPU work (throughput, build, reflow, the log
# view's times) carries over. Run inside
# `nix develop path:$PWD/spikes/nativeui#verify`.
#
#   verify/terminal-termtest.sh <binary> [WxH]
set -euo pipefail
bin=$1 size=${2:-1600x1000}
out="$(cd "$(dirname "$0")/.." && pwd)"
logdir="$out/../../bin/profiles"
mkdir -p "$logdir"
log="$logdir/terminal-termtest.log"
sb="$(mktemp -d)"
mkdir -p "$sb/run" && chmod 700 "$sb/run"
disp=177
while [ -e "/tmp/.X11-unix/X$disp" ] || [ -e "/tmp/.X$disp-lock" ]; do disp=$((disp + 1)); done
Xvfb ":$disp" -screen 0 "${size}x24" -nolisten tcp >"$sb/xvfb.log" 2>&1 &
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
env -i PATH="$PATH" HOME="$sb" TMPDIR="$sb" XDG_RUNTIME_DIR="$sb/run" DISPLAY=":$disp" \
	XDG_CONFIG_HOME="$sb/config" XDG_DATA_HOME="$sb/data" XDG_STATE_HOME="$sb/state" XDG_CACHE_HOME="$sb/cache" \
	DBUS_SESSION_BUS_ADDRESS="unix:path=$sb/no-bus" XDG_DATA_DIRS="$SPIKE_FONTS_SHARE" \
	LD_LIBRARY_PATH="$SPIKE_GOGUI_LIBS:$MESA_LIB" __EGL_VENDOR_LIBRARY_FILENAMES="$MESA_EGL_VENDOR" \
	LIBGL_ALWAYS_SOFTWARE=1 GALLIUM_DRIVER=llvmpipe GOGUI_WAYLAND=0 GOGUI_RENDERER=gl KLADOS_LOG_LEVEL=warn GOMAXPROCS=6 \
	SPIKE_TERM_TEST=1 SPIKE_TERM_TEST_EXIT=1 ${SPIKE_ENV:-} timeout 600 "$bin" >"$log" 2>&1 &
demo=$!
for _ in $(seq 60); do
	wid=$(env -i PATH="$PATH" DISPLAY=":$disp" HOME="$sb" xdotool search --name "terminal on go-gui" 2>/dev/null | head -1 || true)
	[ -n "$wid" ] && break
	sleep 0.5
done
[ -n "${wid:-}" ] && env -i PATH="$PATH" DISPLAY=":$disp" HOME="$sb" xdotool windowmove "$wid" 0 0 windowsize "$wid" "${size%x*}" "${size#*x}" || true
for _ in $(seq 580); do
	grep -q "TERMTEST done" "$log" 2>/dev/null && break
	kill -0 "$demo" 2>/dev/null || break
	sleep 1
done
grep -E "^TERMTEST" "$log" || { echo "no TERMTEST lines"; tail -20 "$log"; }

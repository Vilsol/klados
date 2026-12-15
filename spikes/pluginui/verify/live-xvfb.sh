#!/usr/bin/env bash
# Drives the demo's live entries under Xvfb: the Certificate tab over the
# fake cluster (klados in process, the cert-manager-ui Wasm plugin), Renew
# through the real plugin command path, the renewal completing, and the
# read-only entry with Renew disabled. Run inside
# `nix develop path:$PWD/spikes/nativeui#verify` from the repository root.
# It never touches the session's display, compositor or D-Bus: the demo
# runs under `env -i` with a throwaway HOME/XDG tree, only the Xvfb
# DISPLAY, and Mesa's llvmpipe selected explicitly.
#
#   verify/live-xvfb.sh <binary> <guest.wasm>
set -euo pipefail
bin=$1 guest=$2
out="$(cd "$(dirname "$0")/.." && pwd)/screenshots"
mkdir -p "$out"
sb="$(mktemp -d)"
mkdir -p "$sb/run" && chmod 700 "$sb/run"
disp=187
while [ -e "/tmp/.X11-unix/X$disp" ] || [ -e "/tmp/.X$disp-lock" ]; do disp=$((disp + 1)); done
Xvfb ":$disp" -screen 0 1600x1000x24 -nolisten tcp >"$sb/xvfb.log" 2>&1 &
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
x() { env -i PATH="$PATH" DISPLAY="$DISPLAY" HOME="$sb" xdotool "$@"; }
shot() { env -i PATH="$PATH" DISPLAY="$DISPLAY" HOME="$sb" import -window root "$out/gogui-xvfb-$1.png"; echo "saved gogui-xvfb-$1.png"; }
run() {
	env -i PATH="$PATH" HOME="$sb" TMPDIR="$sb" XDG_RUNTIME_DIR="$sb/run" DISPLAY="$DISPLAY" \
		XDG_CONFIG_HOME="$sb/config" XDG_DATA_HOME="$sb/data" XDG_STATE_HOME="$sb/state" XDG_CACHE_HOME="$sb/cache" \
		DBUS_SESSION_BUS_ADDRESS="unix:path=$sb/no-bus" XDG_DATA_DIRS="$SPIKE_FONTS_SHARE" \
		LD_LIBRARY_PATH="$SPIKE_GOGUI_LIBS:$MESA_LIB" \
		__EGL_VENDOR_LIBRARY_FILENAMES="$MESA_EGL_VENDOR" LIBGL_ALWAYS_SOFTWARE=1 GALLIUM_DRIVER=llvmpipe \
		GOGUI_WAYLAND=0 GOGUI_RENDERER=gl GOMAXPROCS=6 "$@"
}

mapfile -t names < <(run timeout 60 "$bin" --list)
run timeout 300 "$bin" --live-guest "$guest" --entry live.certificate >"$out/gogui-live-run.log" 2>&1 &
demo=$!

wid=
for _ in $(seq 150); do
	wid=$(x search --name "klados pluginui demo" 2>/dev/null | head -1 || true)
	[ -n "$wid" ] && break
	sleep 0.2
done
[ -n "$wid" ] || { echo "no window; log:"; cat "$out/gogui-live-run.log"; exit 1; }
x windowmove "$wid" 0 0 windowsize "$wid" 1600 1000 windowfocus "$wid"
x mousemove 1590 990
sleep 6
shot live-1-ready
x mousemove 406 685 click 1
sleep 1
shot live-2-renew-confirm
x mousemove 770 556 click 1
sleep 2
shot live-3-issuing
x mousemove 1590 990
sleep 10
shot live-4-renewed
# The read-only entry is the 15th in the sidebar (rows 32 px apart from y=40).
x mousemove 150 $((40 + 32 * 14)) click 1
sleep 1.5
x mousemove 400 680
sleep 0.3
x mousemove 406 685
sleep 1.5
shot live-5-read-only-disabled

kill -0 "$demo" 2>/dev/null && echo "demo still running" || { echo "demo exited early"; cat "$out/gogui-live-run.log"; }

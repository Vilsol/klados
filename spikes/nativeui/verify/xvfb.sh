#!/usr/bin/env bash
# Drives one spike under Xvfb with software rendering and saves screenshots.
# Run inside `nix develop path:$PWD/spikes/nativeui#verify`. It never touches
# the session's display, compositor or D-Bus: the spike runs under `env -i`
# with only the variables below, a throwaway HOME/XDG tree and Mesa's
# llvmpipe/lavapipe selected explicitly.
#
#   [SPIKE_ENV="K=V ..."] verify/xvfb.sh <binary> <name> <libpath> <header-y> <row-y> [spike args...]
set -euo pipefail
bin=$1 name=$2 libs=$3 header_y=$4 row_y=$5
shift 5
out="$(cd "$(dirname "$0")/.." && pwd)/screenshots"
mkdir -p "$out"
sb="$(mktemp -d)"
mkdir -p "$sb/run" && chmod 700 "$sb/run"

disp=147
while [ -e "/tmp/.X11-unix/X$disp" ] || [ -e "/tmp/.X$disp-lock" ]; do disp=$((disp + 1)); done
Xvfb ":$disp" -screen 0 1600x1000x24 -nolisten tcp >"$sb/xvfb.log" 2>&1 &
xvfb=$!
spike=
cleanup() {
	[ -n "$spike" ] && kill "$spike" 2>/dev/null || true
	kill "$xvfb" 2>/dev/null || true
	wait 2>/dev/null || true
	rm -rf "$sb"
}
trap cleanup EXIT
for _ in $(seq 50); do [ -e "/tmp/.X11-unix/X$disp" ] && break; sleep 0.1; done

export DISPLAY=":$disp"
x() { env -i PATH="$PATH" DISPLAY="$DISPLAY" HOME="$sb" xdotool "$@"; }
shot() { env -i PATH="$PATH" DISPLAY="$DISPLAY" HOME="$sb" import -window root "$out/$name-$1.png"; echo "saved $name-$1.png"; }

env -i PATH="$PATH" HOME="$sb" TMPDIR="$sb" XDG_RUNTIME_DIR="$sb/run" DISPLAY="$DISPLAY" \
	XDG_CONFIG_HOME="$sb/config" XDG_DATA_HOME="$sb/data" XDG_STATE_HOME="$sb/state" XDG_CACHE_HOME="$sb/cache" \
	DBUS_SESSION_BUS_ADDRESS="unix:path=$sb/no-bus" XDG_DATA_DIRS="$SPIKE_FONTS_SHARE" \
	LD_LIBRARY_PATH="$libs:$MESA_LIB" \
	__EGL_VENDOR_LIBRARY_FILENAMES="$MESA_EGL_VENDOR" VK_ICD_FILENAMES="$MESA_VK_ICD" VK_DRIVER_FILES="$MESA_VK_ICD" \
	LIBGL_ALWAYS_SOFTWARE=1 GALLIUM_DRIVER=llvmpipe GOGUI_WAYLAND=0 KLADOS_LOG_LEVEL=warn ${SPIKE_ENV:-} \
	timeout 300 "$bin" "$@" >"$out/$name-run.log" 2>&1 &
spike=$!

wid=
for _ in $(seq 100); do
	wid=$(x search --name "klados native spike" 2>/dev/null | head -1 || true)
	[ -n "$wid" ] && break
	sleep 0.2
done
[ -n "$wid" ] || { echo "no window; log:"; cat "$out/$name-run.log"; exit 1; }
x windowmove "$wid" 0 0 windowsize "$wid" 1600 1000 windowfocus "$wid"
sleep 30 # 100k pods: list, project, sort
shot 1-live
sleep 2
shot 1b-live-2s-later

x mousemove 400 500
for _ in $(seq 40); do x click 5; done
sleep 1
shot 2-wheel-scrolled

x mousemove 300 "$row_y" click 1
sleep 1
x key Down Down Down
sleep 1
shot 3-row-selected-yaml

x key Next Next End
sleep 1
shot 4-keyboard-end

x key Home
x mousemove 40 "$header_y" click 1
sleep 4
shot 5-sorted-name-asc
x click 1
sleep 4
shot 6-sorted-name-desc

x key ctrl+f
sleep 0.5
x type --delay 60 "77"
sleep 3
shot 7-filtered
x key Escape
sleep 1
shot 8-escape-pane-closed

x windowsize "$wid" 1300 800
sleep 3
shot 9-resized-1300x800

kill -0 "$spike" 2>/dev/null && echo "spike still running" || { echo "spike exited early"; cat "$out/$name-run.log"; }

#!/usr/bin/env bash
# Drives the go-gui plugin UI gallery under Xvfb with software rendering:
# a screenshot of every entry (n steps), the Certificate renew confirmation
# and the tooltip of a disabled button. Run inside
# `nix develop path:$PWD/spikes/nativeui#verify` from the repository root.
# It never touches the session's display, compositor or D-Bus: the demo
# runs under `env -i` with a throwaway HOME/XDG tree, only the Xvfb
# DISPLAY, and Mesa's llvmpipe selected explicitly.
#
#   verify/xvfb.sh <binary>
set -euo pipefail
bin=$1
out="$(cd "$(dirname "$0")/.." && pwd)/screenshots"
mkdir -p "$out"
sb="$(mktemp -d)"
mkdir -p "$sb/run" && chmod 700 "$sb/run"
disp=167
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
run timeout 300 "$bin" --entry "${names[0]}" >"$out/gogui-xvfb-run.log" 2>&1 &
demo=$!

wid=
for _ in $(seq 100); do
	wid=$(x search --name "klados pluginui demo" 2>/dev/null | head -1 || true)
	[ -n "$wid" ] && break
	sleep 0.2
done
[ -n "$wid" ] || { echo "no window; log:"; cat "$out/gogui-xvfb-run.log"; exit 1; }
x windowmove "$wid" 0 0 windowsize "$wid" 1600 1000 windowfocus "$wid"
x mousemove 1590 990
sleep 2

for i in "${!names[@]}"; do
	shot "$(printf '%02d' $((i + 1)))-${names[$i]}"
	x key n
	sleep 0.8
done

# Sidebar rows are 32 px apart from y=40; the Certificate's actions sit at
# y=685 (see the offscreen shots).
entry_y() {
	for i in "${!names[@]}"; do [ "${names[$i]}" = "$1" ] && echo $((40 + 32 * i)); done
}
x mousemove 150 "$(entry_y cert-manager-ui.certificate-status)" click 1
sleep 0.8
x mousemove 406 685 click 1
sleep 1
shot renew-confirm
x mousemove 770 556 click 1 # Yes: the gallery's OnCommand fails, a toast says why
sleep 0.6
shot renew-error-toast
x mousemove 1590 990
sleep 3.5

x mousemove 644 685 click 1
sleep 0.6
shot copy-toast

x mousemove 150 "$(entry_y cert-manager-ui.certificate-status.read-only)" click 1
sleep 0.8
x mousemove 400 680
sleep 0.3
x mousemove 406 685
sleep 1.5
shot disabled-tooltip

kill -0 "$demo" 2>/dev/null && echo "demo still running" || { echo "demo exited early"; cat "$out/gogui-xvfb-run.log"; }

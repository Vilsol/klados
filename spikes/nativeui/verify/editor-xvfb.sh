#!/usr/bin/env bash
# Drives the editor demo under Xvfb with software rendering and saves
# screenshots of each step: open an object, edit (typing, auto-indent,
# undo, selection), search, save, a conflict provoked at the source,
# Refresh into the diff, Apply. Run inside
# `nix develop path:$PWD/spikes/nativeui#verify`. It never touches the
# session's display, compositor or D-Bus: the demo runs under `env -i` with
# a throwaway HOME/XDG tree and Mesa's llvmpipe selected explicitly.
#
#   [SPIKE_ENV="K=V ..."] verify/editor-xvfb.sh <binary> <name> [demo args...]
set -euo pipefail
bin=$1 name=$2
shift 2
out="$(cd "$(dirname "$0")/.." && pwd)/screenshots"
mkdir -p "$out"
sb="$(mktemp -d)"
mkdir -p "$sb/run" && chmod 700 "$sb/run"
disp=157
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
shot() { env -i PATH="$PATH" DISPLAY="$DISPLAY" HOME="$sb" import -window root "$out/$name-$1.png"; echo "saved $name-$1.png"; }
key() { x key --delay 80 "$@"; sleep 0.6; }
typ() { x type --delay 70 "$1"; sleep 0.6; }

env -i PATH="$PATH" HOME="$sb" TMPDIR="$sb" XDG_RUNTIME_DIR="$sb/run" DISPLAY="$DISPLAY" \
	XDG_CONFIG_HOME="$sb/config" XDG_DATA_HOME="$sb/data" XDG_STATE_HOME="$sb/state" XDG_CACHE_HOME="$sb/cache" \
	DBUS_SESSION_BUS_ADDRESS="unix:path=$sb/no-bus" XDG_DATA_DIRS="$SPIKE_FONTS_SHARE" \
	LD_LIBRARY_PATH="$SPIKE_GOGUI_LIBS:$MESA_LIB" \
	__EGL_VENDOR_LIBRARY_FILENAMES="$MESA_EGL_VENDOR" LIBGL_ALWAYS_SOFTWARE=1 GALLIUM_DRIVER=llvmpipe \
	GOGUI_WAYLAND=0 GOGUI_RENDERER=gl KLADOS_LOG_LEVEL=warn GOMAXPROCS=6 ${SPIKE_ENV:-} \
	timeout 300 "$bin" "$@" >"$out/$name-run.log" 2>&1 &
demo=$!

wid=
for _ in $(seq 100); do
	wid=$(x search --name "YAML editor on go-gui" 2>/dev/null | head -1 || true)
	[ -n "$wid" ] && break
	sleep 0.2
done
[ -n "$wid" ] || { echo "no window; log:"; cat "$out/$name-run.log"; exit 1; }
x windowmove "$wid" 0 0 windowsize "$wid" 1600 1000 windowfocus "$wid"
sleep 8 # boot, list live

# 1. open the second Deployment
x mousemove 250 51 click 1; sleep 3
x mousemove 150 185 click 1; sleep 2
shot 1-deployment-open

# 2. edit: find spec.replicas, type at its end, Enter auto-indents, undo
key ctrl+e
key ctrl+f
typ "replicas"
key Return Escape
key End
typ "0"
key Return
typ "minReadySeconds: 5"
shot 2-edit-typed-autoindent
key ctrl+z
shot 3-undo-typing
key ctrl+z
key shift+Down shift+Down shift+End
shot 4-selection
key Left

# 3. search with a count, next match
key ctrl+f
key ctrl+a
typ "app"
key Return
shot 5-search
key Escape

# 4. a conflict: change the object at the source, save, refresh, apply
key ctrl+shift+b
key ctrl+s
sleep 1
shot 6-conflict-banner
key ctrl+r
sleep 1
shot 7-refresh-diff
key ctrl+Return
sleep 1
shot 8-applied

# 5. completion and diagnostics on a Pod (schema from klados' service)
x mousemove 140 51 click 1; sleep 3
x mousemove 150 185 click 1; sleep 3
key ctrl+e
key ctrl+f
key ctrl+a
typ "restartPolicy"
key Return Escape
key End
key ctrl+shift+Left
typ "Nev"
sleep 1
shot 9-completion-value
key Escape
key End Return
typ "hostNe"
sleep 1
shot 10-completion-key
key Return
typ "maybe"
sleep 2
shot 11-diagnostics
x mousemove 612 933
sleep 1.5
shot 12-hover-diagnostic
key ctrl+shift+Left BackSpace
key ctrl+space
sleep 1
shot 13-completion-bool
key Escape
x mousemove 520 833
sleep 1.5
shot 14-hover-field

kill -0 "$demo" 2>/dev/null && echo "demo still running" || { echo "demo exited early"; tail -20 "$out/$name-run.log"; }

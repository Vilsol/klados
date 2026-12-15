#!/usr/bin/env bash
# Runs the editor demo's large-file test (--big, SPIKE_EDITOR_TEST=1) under
# Xvfb with software rendering, with CPU and allocation profiles, saves a
# screenshot mid-run and prints the EDITOR and EDITORTEST lines. Software
# rendering makes frame intervals meaningless; the editor's own CPU work
# (build, keystroke cost, allocations) and the open figures stand. Run
# inside `nix develop path:$PWD/spikes/nativeui#verify`.
#
#   verify/editor-bigfile.sh <binary> [MB]
set -euo pipefail
bin=$1 mb=${2:-20}
out="$(cd "$(dirname "$0")/.." && pwd)"
prof="$out/../../bin/profiles"
mkdir -p "$prof" "$out/screenshots"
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
env -i PATH="$PATH" HOME="$sb" TMPDIR="$sb" XDG_RUNTIME_DIR="$sb/run" DISPLAY=":$disp" \
	DBUS_SESSION_BUS_ADDRESS="unix:path=$sb/no-bus" XDG_DATA_DIRS="$SPIKE_FONTS_SHARE" \
	LD_LIBRARY_PATH="$SPIKE_GOGUI_LIBS:$MESA_LIB" __EGL_VENDOR_LIBRARY_FILENAMES="$MESA_EGL_VENDOR" \
	LIBGL_ALWAYS_SOFTWARE=1 GALLIUM_DRIVER=llvmpipe GOGUI_WAYLAND=0 GOGUI_RENDERER=gl KLADOS_LOG_LEVEL=warn GOMAXPROCS=6 \
	SPIKE_EDITOR_TEST=1 SPIKE_CPUPROFILE="$prof/editor-big.cpu" SPIKE_MEMPROFILE="$prof/editor-big.mem" SPIKE_PROFILE_SECONDS=100 \
	${SPIKE_ENV:-} timeout 300 "$bin" --big "$mb" >"$prof/editor-big.log" 2>&1 &
demo=$!
for _ in $(seq 60); do
	grep -q "EDITORTEST scrolling" "$prof/editor-big.log" 2>/dev/null && break
	sleep 1
done
sleep 6 # mid-way down
env -i PATH="$PATH" DISPLAY=":$disp" HOME="$sb" import -window root "$out/screenshots/editor-big-20mb.png" || true
for _ in $(seq 280); do
	grep -q "EDITORTEST keystroke" "$prof/editor-big.log" 2>/dev/null && break
	kill -0 "$demo" 2>/dev/null || break
	sleep 1
done
grep -E "^EDITOR" "$prof/editor-big.log" || { echo "no summary"; tail -20 "$prof/editor-big.log"; }

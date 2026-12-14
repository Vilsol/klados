#!/usr/bin/env bash
# Runs a spike's scroll test (SPIKE_SCROLLTEST) under Xvfb with software
# rendering, with CPU and allocation profiles, and prints its summary line.
# Software rendering makes frame intervals meaningless; build time,
# allocations and the profiles are the spike's own CPU work and compare.
# Run inside `nix develop path:$PWD/spikes/nativeui#verify`.
#
#   [SPIKE_ENV="K=V ..."] verify/scrolltest.sh <binary> <name> <libpath> [rows-per-frame]
set -euo pipefail
bin=$1 name=$2 libs=$3 step=${4:-40}
out="$(cd "$(dirname "$0")/.." && pwd)/../../bin/profiles"
mkdir -p "$out"
sb="$(mktemp -d)"
mkdir -p "$sb/run" && chmod 700 "$sb/run"
disp=147
while [ -e "/tmp/.X11-unix/X$disp" ] || [ -e "/tmp/.X$disp-lock" ]; do disp=$((disp + 1)); done
Xvfb ":$disp" -screen 0 1600x1000x24 -nolisten tcp >"$sb/xvfb.log" 2>&1 &
xvfb=$!
trap 'kill "$xvfb" 2>/dev/null || true; wait 2>/dev/null || true; rm -rf "$sb"' EXIT
for _ in $(seq 50); do [ -e "/tmp/.X11-unix/X$disp" ] && break; sleep 0.1; done

env -i PATH="$PATH" HOME="$sb" TMPDIR="$sb" XDG_RUNTIME_DIR="$sb/run" DISPLAY=":$disp" \
	DBUS_SESSION_BUS_ADDRESS="unix:path=$sb/no-bus" XDG_DATA_DIRS="$SPIKE_FONTS_SHARE" \
	LD_LIBRARY_PATH="$libs:$MESA_LIB" \
	__EGL_VENDOR_LIBRARY_FILENAMES="$MESA_EGL_VENDOR" VK_ICD_FILENAMES="$MESA_VK_ICD" VK_DRIVER_FILES="$MESA_VK_ICD" \
	LIBGL_ALWAYS_SOFTWARE=1 GALLIUM_DRIVER=llvmpipe GOGUI_WAYLAND=0 KLADOS_LOG_LEVEL=warn \
	SPIKE_SCROLLTEST="$step" SPIKE_CPUPROFILE="$out/$name.cpu" SPIKE_MEMPROFILE="$out/$name.mem" SPIKE_PROFILE_SECONDS=75 \
	${SPIKE_ENV:-} timeout 90 "$bin" >"$out/$name.log" 2>&1 || true
grep SCROLLTEST "$out/$name.log" || { echo "no summary"; tail -5 "$out/$name.log"; }

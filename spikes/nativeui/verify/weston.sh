#!/usr/bin/env bash
# Starts one spike as a native Wayland client of a headless Weston (pixman,
# its own socket in a throwaway XDG_RUNTIME_DIR) and saves one screenshot.
# Proves the Wayland code path draws, in software; no input is injected.
# Run inside `nix develop path:$PWD/spikes/nativeui#verify`.
#
#   [SPIKE_ENV="K=V ..."] verify/weston.sh <binary> <name> <libpath> [spike args...]
set -euo pipefail
bin=$1 name=$2 libs=$3
shift 3
out="$(cd "$(dirname "$0")/.." && pwd)/screenshots"
# Short names: a Wayland socket path must fit in 108 bytes (SPIKE_TMP may
# be a long directory).
sb="$(mktemp -d "${SPIKE_TMP:-${TMPDIR:-/tmp}}/w.XXX")"
run="$sb/r"
mkdir -p "$run" && chmod 700 "$run"
spike=
weston=
cleanup() {
	[ -n "$spike" ] && kill "$spike" 2>/dev/null || true
	[ -n "$weston" ] && kill "$weston" 2>/dev/null || true
	wait 2>/dev/null || true
	rm -rf "$sb"
}
trap cleanup EXIT

base() { env -i PATH="$PATH" HOME="$sb" XDG_RUNTIME_DIR="$run" "$@"; }
env -i PATH="$PATH" HOME="$sb" XDG_RUNTIME_DIR="$run" weston --backend=headless --renderer=pixman --width="${WESTON_W:-1600}" --height="${WESTON_H:-1000}" \
	--scale="${WESTON_SCALE:-1}" --socket=wl --shell=kiosk --debug >"$sb/weston.log" 2>&1 &
weston=$!
for _ in $(seq 50); do [ -e "$run/wl" ] && break; sleep 0.1; done
[ -e "$run/wl" ] || { cat "$sb/weston.log"; exit 1; }

env -i PATH="$PATH" HOME="$sb" TMPDIR="$sb" XDG_RUNTIME_DIR="$run" WAYLAND_DISPLAY=wl \
	XDG_CONFIG_HOME="$sb/config" XDG_DATA_HOME="$sb/data" XDG_STATE_HOME="$sb/state" XDG_CACHE_HOME="$sb/cache" \
	DBUS_SESSION_BUS_ADDRESS="unix:path=$sb/no-bus" XDG_DATA_DIRS="$SPIKE_FONTS_SHARE" \
	LD_LIBRARY_PATH="$libs:$MESA_LIB" \
	__EGL_VENDOR_LIBRARY_FILENAMES="$MESA_EGL_VENDOR" VK_ICD_FILENAMES="$MESA_VK_ICD" VK_DRIVER_FILES="$MESA_VK_ICD" \
	LIBGL_ALWAYS_SOFTWARE=1 GALLIUM_DRIVER=llvmpipe KLADOS_LOG_LEVEL=warn ${SPIKE_ENV:-} \
	timeout 120 "$bin" "$@" >"$out/$name-wayland-run.log" 2>&1 &
spike=$!
sleep "${WESTON_WAIT:-35}"
(cd "$sb" && base WAYLAND_DISPLAY=wl weston-screenshooter >/dev/null 2>&1 || true)
shotfile=$(ls "$sb"/wayland-screenshot-*.png 2>/dev/null | head -1 || true)
if [ -n "$shotfile" ]; then
	cp "$shotfile" "$out/$name-wayland.png"
	echo "saved $name-wayland.png"
else
	echo "no screenshot; weston log:"
	tail -20 "$sb/weston.log"
fi
kill -0 "$spike" 2>/dev/null && echo "spike still running" || { echo "spike exited"; cat "$out/$name-wayland-run.log"; }

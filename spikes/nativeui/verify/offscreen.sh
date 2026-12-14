#!/usr/bin/env bash
# Renders each spike's --screenshot mode with no display server at all: Gio
# through gpu/headless on Mesa (llvmpipe), go-gui through its CPU renderer.
# Run inside `nix develop path:$PWD/spikes/nativeui#verify`.
#
#   verify/offscreen.sh <gio-binary> <gogui-binary>
set -euo pipefail
gio=$1 gogui=$2
out="$(cd "$(dirname "$0")/.." && pwd)/screenshots"
sb="$(mktemp -d)"
trap 'rm -rf "$sb"' EXIT
mkdir -p "$sb/run" && chmod 700 "$sb/run"
common=(PATH="$PATH" HOME="$sb" TMPDIR="$sb" XDG_RUNTIME_DIR="$sb/run" DBUS_SESSION_BUS_ADDRESS="unix:path=$sb/no-bus" KLADOS_LOG_LEVEL=warn)

env -i "${common[@]}" LD_LIBRARY_PATH="$SPIKE_GIO_LIBS:$MESA_LIB" __EGL_VENDOR_LIBRARY_FILENAMES="$MESA_EGL_VENDOR" \
	VK_ICD_FILENAMES="$MESA_VK_ICD" LIBGL_ALWAYS_SOFTWARE=1 \
	timeout 200 "$gio" --screenshot "$out/gio-offscreen" && echo "gio offscreen ok"
env -i "${common[@]}" XDG_DATA_DIRS="$SPIKE_FONTS_SHARE" \
	timeout 200 "$gogui" --screenshot "$out/gogui-offscreen.png" && echo "gogui offscreen ok"

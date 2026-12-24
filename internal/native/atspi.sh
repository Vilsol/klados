#!/usr/bin/env bash
# Starts a built client on a virtual display with a synthetic cluster, uses its
# keys, and prints what a screen reader is told, by the registry and the library
# of at-spi2-core on a bus of its own. Fails if something is not told. Nothing of
# the session is used. Run it by `mise run native:atspi`, which sets ATSPI_*.
set -euo pipefail
cd "$(dirname "$0")/../.."
client=$(realpath "${1:-bin/klados-native}")
mkdir -p bin
sb=$(mktemp -d "$PWD/bin/atspi.XXXX")
mkdir -m 700 "$sb/run"
pids=()
trap 'kill "${pids[@]}" 2>/dev/null || true; wait 2>/dev/null; rm -rf "$sb"' EXIT
Xvfb -displayfd 5 -screen 0 1600x1000x24 -nolisten tcp 5>"$sb/display" 2>/dev/null &
pids+=($!)
until [ -s "$sb/display" ]; do sleep 0.1; done
cat >"$sb/bus.conf" <<X
<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig><type>session</type><listen>unix:path=$sb/bus</listen><auth>EXTERNAL</auth>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>
X

# alone runs a command with nothing of the session around it; in a subshell.
alone() {
	exec env -i PATH="$PATH" HOME="$sb" TMPDIR="$sb" XDG_RUNTIME_DIR="$sb/run" DISPLAY=":$(cat "$sb/display")" \
		XDG_CONFIG_HOME="$sb/config" XDG_DATA_HOME="$sb/data" XDG_STATE_HOME="$sb/state" XDG_CACHE_HOME="$sb/cache" \
		AT_SPI_BUS_ADDRESS="unix:path=$sb/bus" DBUS_SESSION_BUS_ADDRESS="unix:path=$sb/no-bus" "$@"
}
alone dbus-daemon --config-file="$sb/bus.conf" --nofork &
pids+=($!)
until [ -S "$sb/bus" ]; do sleep 0.1; done
alone "$ATSPI_REGISTRYD" 2>/dev/null &
pids+=($!)
alone LD_LIBRARY_PATH="${LD_LIBRARY_PATH:-}" "$client" --fake-cluster pods=200 --fake-cluster-state "$sb/fake" --allow-writes >"$sb/log" 2>&1 &
pids+=($!)
(alone PYTHONPATH="$ATSPI_PYTHONPATH" GI_TYPELIB_PATH="$ATSPI_TYPELIBS" timeout 90 "$ATSPI_PYTHON" "$PWD/internal/native/readertest/testdata/client.py") || {
	grep -A9 '^panic\|^fatal' "$sb/log" || true
	exit 1
}

#!/usr/bin/env bash
# Runs the scroll test of one list spike under Xvfb with software rendering and
# prints its SCROLLTEST line, then what the process used: CPU seconds of its own
# threads and of Mesa's software GPU (llvmpipe), memory, and the CPU it takes when
# nothing changes. For comparing spikes in turns on a busy machine; frame intervals
# say nothing without a GPU. Nothing of the session is reachable: env -i, a private
# HOME, no D-Bus, no Wayland.
#
#   SPIKE_LIBS=… MESA_LIB=… MESA_EGL_VENDOR=… MESA_VK_ICD=… SPIKE_FONTS_SHARE=… verify/abtest.sh <binary> <name> <WxH> <rows-per-frame> [spike args...]
set -euo pipefail
bin=$1 name=$2 size=$3 step=$4
shift 4
sb="$(mktemp -d)"
mkdir -p "$sb/run" && chmod 700 "$sb/run"
disp=147
while [ -e "/tmp/.X11-unix/X$disp" ] || [ -e "/tmp/.X$disp-lock" ]; do disp=$((disp + 1)); done
Xvfb ":$disp" -screen 0 "${size}x24" -nolisten tcp >"$sb/xvfb.log" 2>&1 &
xvfb=$!
spike=
cleanup() {
	[ -n "$spike" ] && kill "$spike" 2>/dev/null || true
	kill "$xvfb" 2>/dev/null || true
	wait 2>/dev/null || true
	cp "$sb/log" "${SPIKE_LOG:-/dev/null}" 2>/dev/null || true
	rm -rf "$sb"
}
trap cleanup EXIT
for _ in $(seq 50); do [ -e "/tmp/.X11-unix/X$disp" ] && break; sleep 0.1; done
x() { env -i PATH="$PATH" DISPLAY=":$disp" HOME="$sb" "$@"; }
cpu() { # user+system ticks of the process' threads: its own, llvmpipe's
	cat /proc/"$spike"/task/*/stat 2>/dev/null | awk '{n=$0; sub(/^[^(]*\(/,"",n); sub(/\).*$/,"",n); r=$0; sub(/^.*\) /,"",r); split(r,f," "); t=f[12]+f[13]; if (n ~ /llvmpipe/) l+=t; else o+=t} END {printf "%.2f %.2f", o/100, l/100}'
}
env -i PATH="$PATH" HOME="$sb" TMPDIR="$sb" XDG_RUNTIME_DIR="$sb/run" DISPLAY=":$disp" \
	XDG_CONFIG_HOME="$sb/config" XDG_DATA_HOME="$sb/data" XDG_STATE_HOME="$sb/state" XDG_CACHE_HOME="$sb/cache" \
	DBUS_SESSION_BUS_ADDRESS="unix:path=$sb/no-bus" XDG_DATA_DIRS="$SPIKE_FONTS_SHARE" \
	LD_LIBRARY_PATH="$SPIKE_LIBS:$MESA_LIB" __EGL_VENDOR_LIBRARY_FILENAMES="$MESA_EGL_VENDOR" VK_ICD_FILENAMES="$MESA_VK_ICD" VK_DRIVER_FILES="$MESA_VK_ICD" \
	LIBGL_ALWAYS_SOFTWARE=1 GALLIUM_DRIVER=llvmpipe LP_NUM_THREADS=1 GOMAXPROCS=2 \
	GOGUI_WAYLAND=0 GDK_BACKEND=x11 GSETTINGS_BACKEND=memory WAILS_FLUIDUI_SOFTWARE=1 \
	KLADOS_LOG_LEVEL=warn SPIKE_SCROLLTEST="$step" ${SPIKE_ENV:-} \
	timeout "${SPIKE_TIMEOUT:-150}" "$bin" "$@" >"$sb/log" 2>&1 &
wrapper=$!
spike=$wrapper
wid=
for _ in $(seq 400); do
	wid=$(x xdotool search --name "klados native spike" 2>/dev/null | head -1 || true)
	[ -n "$wid" ] && break
	sleep 0.1
done
[ -n "$wid" ] || { echo "no window"; tail -5 "$sb/log" | cut -c1-300; exit 1; }
spike=$(cat /proc/"$wrapper"/task/"$wrapper"/children | awk '{print $1}')
[ -n "$spike" ] || spike=$wrapper
x xdotool windowmove "$wid" 0 0 windowsize "$wid" "${size%x*}" "${size#*x}" || true
for _ in $(seq "$((${SPIKE_TIMEOUT:-150} * 2))"); do
	grep -q SCROLLTEST "$sb/log" && break
	kill -0 "$spike" 2>/dev/null || break
	sleep 0.5
done
read -r own lp <<<"$(cpu)"
grep SCROLLTEST "$sb/log" || { echo "no summary"; tail -5 "$sb/log" | cut -c1-300; }
[ -n "${SPIKE_SHOT:-}" ] && x import -window root "$SPIKE_SHOT"
sleep 3
read -r own1 lp1 <<<"$(cpu)"
sleep 10
read -r own2 lp2 <<<"$(cpu)"
awk '/^Pss:/{p=$2} /^Private_Dirty:/{d=$2} /^Private_Clean:/{c=$2} END{printf "pss_mb=%d private_mb=%d ", p/1024, (c+d)/1024}' /proc/"$spike"/smaps_rollup
awk -v o="$own" -v l="$lp" -v a="$own1" -v b="$lp1" -v c="$own2" -v d="$lp2" -v n="$name" 'BEGIN{printf "%s cpu_s=%s llvmpipe_s=%s after_test_cpu_pct=%.1f after_test_llvmpipe_pct=%.1f\n", n, o, l, (c-a)*10, (d-b)*10}'
echo "load $(cut -d' ' -f1-3 /proc/loadavg)"

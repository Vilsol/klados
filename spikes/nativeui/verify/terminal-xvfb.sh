#!/usr/bin/env bash
# Drives the terminal demo under Xvfb with software rendering and saves
# screenshots: a shell in the fake pod through klados' exec path (colours,
# Unicode, vim, htop, less, selection and paste, scrollback, search,
# resize) and the logs tab (follow, filter, search, no-wrap). Run inside
# `nix develop path:$PWD/spikes/nativeui#verify` with bash, vim, htop and
# less on PATH (the spike:terminal:verify task does). It never touches the
# session's display, compositor or D-Bus: the demo runs under `env -i`
# with a throwaway HOME/XDG tree and Mesa's llvmpipe; the shell it starts
# in the fake pod gets that HOME too.
#
#   verify/terminal-xvfb.sh <binary> <name> [demo args...]
set -euo pipefail
bin=$1 name=$2
shift 2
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
x() { env -i PATH="$PATH" DISPLAY="$DISPLAY" HOME="$sb" LANG=C.UTF-8 LC_ALL=C.UTF-8 xdotool "$@"; }
shot() { env -i PATH="$PATH" DISPLAY="$DISPLAY" HOME="$sb" import -window root "$out/$name-$1.png"; echo "saved $name-$1.png"; }
key() { x key --delay 60 "$@"; sleep 0.5; }
typ() { x type --delay 25 "$1"; sleep 0.4; }
run() { typ "$1"; key Return; sleep "${2:-1}"; }

env -i PATH="$PATH" HOME="$sb" TMPDIR="$sb" XDG_RUNTIME_DIR="$sb/run" DISPLAY="$DISPLAY" \
	XDG_CONFIG_HOME="$sb/config" XDG_DATA_HOME="$sb/data" XDG_STATE_HOME="$sb/state" XDG_CACHE_HOME="$sb/cache" \
	DBUS_SESSION_BUS_ADDRESS="unix:path=$sb/no-bus" XDG_DATA_DIRS="$SPIKE_FONTS_SHARE${SPIKE_EXTRA_FONTS:+:$SPIKE_EXTRA_FONTS}" \
	LD_LIBRARY_PATH="$SPIKE_GOGUI_LIBS:$MESA_LIB" \
	__EGL_VENDOR_LIBRARY_FILENAMES="$MESA_EGL_VENDOR" LIBGL_ALWAYS_SOFTWARE=1 GALLIUM_DRIVER=llvmpipe \
	GOGUI_WAYLAND=0 GOGUI_RENDERER=gl KLADOS_LOG_LEVEL=warn GOMAXPROCS=6 ${SPIKE_ENV:-} \
	timeout 400 "$bin" "$@" >"$out/$name-run.log" 2>&1 &
demo=$!

wid=
for _ in $(seq 100); do
	wid=$(x search --name "terminal on go-gui" 2>/dev/null | head -1 || true)
	[ -n "$wid" ] && break
	sleep 0.2
done
[ -n "$wid" ] || { echo "no window; log:"; cat "$out/$name-run.log"; exit 1; }
x windowmove "$wid" 0 0 windowsize "$wid" 1600 1000 windowfocus "$wid"
sleep 4

# 1. colours, attributes, Unicode
run "clear; printf '\\e[1mbold\\e[0m \\e[3mitalic\\e[0m \\e[4munderline\\e[0m \\e[4:3mcurly\\e[0m \\e[9mstrike\\e[0m \\e[7minverse\\e[0m \\e[2mdim\\e[0m\\n'"
run "for i in \$(seq 0 255); do printf '\\e[48;5;%dm%4d\\e[0m' \$i \$i; [ \$((i % 32)) = 31 ] && echo; done"
run "for i in \$(seq 0 4 255); do printf '\\e[48;2;%d;%d;200m \\e[0m' \$i \$((255-i)); done; echo"
# xdotool cannot type CJK or emoji into Xvfb: bash's printf builds them.
run "printf 'wide: \\u4e2d\\u6587\\u5b57\\u7b26 \\u65e5\\u672c\\u8a9e \\ud55c\\uad6d\\uc5b4  emoji: \\U0001F469\\u200d\\U0001F4BB \\U0001F1E9\\U0001F1EA \\u2764\\ufe0f \\U0001F600  combining: e\\u0301 n\\u0303 a\\u0308  box: \\u250c\\u2500\\u252c\\u2500\\u2510 \\u2554\\u2550\\u2557 \\u2581\\u2582\\u2583\\u2584\\u2585\\u2586\\u2587\\u2588 \\u28ff\\n'"
run "printf '\\e]8;;https://example.com/klados\\e\\\\an OSC 8 link\\e]8;;\\e\\\\ and https://kubernetes.io\\n'"
shot 1-colors-unicode

# 2. vim with syntax, numbers, a split
run "for i in \$(seq 1 200); do printf 'item-%03d:\\n  name: \"web-%d\" # comment\\n  replicas: %d\\n' \$i \$i \$((i % 5)); done > deploy.yaml" 1
run "vim -u NONE -N -i NONE -n +'syntax on' +'set number cursorline' +'vsplit' deploy.yaml" 2
key 4 0 G
shot 2-vim
key Escape colon q a exclam Return
sleep 1

# 3. htop (only its own shell, so no process of this machine shows)
run "htop -p \$\$" 3
shot 3-htop
key q
sleep 1

# 4. less with search
run "seq 1 3000 | less" 1
typ "/2500"
key Return
sleep 1
shot 4-less-search
key q
sleep 0.5

# 5. scrollback, selection, copy and paste
run "clear; seq 1 5000 | sed 's/^/scrollback line /'" 2
key shift+Prior shift+Prior shift+Prior
shot 5-scrollback
key shift+End
x mousemove 60 200 mousedown 1 mousemove 400 260 mouseup 1
sleep 0.5
shot 6-selection
key ctrl+shift+c
typ "echo pasted: "
key ctrl+shift+v
sleep 0.5
shot 7-paste
key ctrl+u

# 6. search in the scrollback
key ctrl+shift+f
typ "line 4242"
key Return
sleep 1
shot 8-search
key Escape

# 7. resize: a long line reflows
run "clear; printf '%s' \"\$(seq -s ' ' 1 300)\"; echo" 1
x windowsize "$wid" 1000 700
sleep 2
shot 9-resize-narrow
x windowsize "$wid" 1600 1000
sleep 2
shot 10-resize-wide

# 8. the logs tab
key ctrl+Next
sleep 2
shot 11-logs-follow
key ctrl+l
typ "error"
sleep 2
shot 12-logs-filter
key ctrl+a BackSpace Escape
sleep 1
key ctrl+f
typ "items/9"
key Return
sleep 1
shot 13-logs-search
key Escape
key w
sleep 1
shot 14-logs-wrap
key ctrl+Prior

kill -0 "$demo" 2>/dev/null && echo "demo still running" || { echo "demo exited early"; tail -20 "$out/$name-run.log"; }

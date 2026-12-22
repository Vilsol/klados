#!/usr/bin/env bash
# Prints how long the packaged client takes from exec to its screens, in
# milliseconds, under a virtual display of its own and with a synthetic
# cluster: median and [fastest] of RUNS (default 7). Run it by
# `mise run native:startup`.
#
#   clusters  exec to the first frame with the list of clusters, on a first run
#   list      exec to the first frame with all rows of 1,000 pods, when the last
#             run ended there
#
# cold: the client, its libraries and fonts are not in the page cache. The
# system's GL driver may be: other programs use it.
# FONTS=<dir>:… adds data directories with fonts, as a desktop has them.
set -euo pipefail
cd "$(dirname "$0")/../.."
client=$(realpath "${1:-bin/klados-native-nix/bin/klados-native}")
runs=${RUNS:-7}
sb=$(mktemp -d "$PWD/bin/startup.XXXX")
mkdir -m 700 "$sb/run"
Xvfb -displayfd 5 -screen 0 1600x1000x24 -nolisten tcp 5>"$sb/display" 2>"$sb/xvfb.log" &
xvfb=$!
trap 'kill $xvfb; wait; rm -rf "$sb"' EXIT
until [ -s "$sb/display" ]; do sleep 0.1; done

# start <home> <until>: one run, which ends at that step; its steps and times.
start() {
	local t0 pid
	mkdir -p "$1"
	rm -f "$1/log"
	mkfifo "$1/log"
	t0=$(date +%s%3N)
	env -i PATH="$PATH" HOME="$1" TMPDIR="$1" XDG_RUNTIME_DIR="$sb/run" DISPLAY=":$(cat "$sb/display")" \
		XDG_CONFIG_HOME="$1/config" XDG_DATA_HOME="$1/data" XDG_STATE_HOME="$1/state" XDG_CACHE_HOME="$1/cache" \
		XDG_DATA_DIRS="${FONTS:-}" DBUS_SESSION_BUS_ADDRESS="unix:path=$sb/no-bus" KLADOS_LOG_LEVEL=debug \
		"$client" --fake-cluster pods=1000,churn=10 --fake-cluster-state "$1/fake" >/dev/null 2>"$1/log" &
	pid=$!
	sed -u 's/\x1b\[[0-9;]*m//g' "$1/log" | while read -r at _ message step; do
		[ "$message" = startup ] || continue
		echo "${step#at=} $(($(date -d "$at" +%s%3N) - t0))"
		[ "$step" != "at=clusters" ] || [ "$2" = clusters ] || env -i PATH="$PATH" DISPLAY=":$(cat "$sb/display")" xdotool key Return
		[ "$step" != "at=$2" ] || kill "$pid"
	done
	wait "$pid" || true
}

evict() {
	nix-store -qR "$client" | xargs -I{} find {} -type f -print0 | xargs -0 -I{} dd if={} iflag=nocache count=0 status=none
}

# measure <name> <home> <until> [cold]
measure() {
	for _ in $(seq "$runs"); do
		[ -z "${4:-}" ] || evict
		[ "$3" = list ] || rm -rf "$2"
		start "$2" "$3"
	done | awk -v name="$1" '
		{ if (!($1 in n)) order[++steps] = $1; v[$1, ++n[$1]] = $2 }
		END {
			printf "%-14s", name
			for (s = 1; s <= steps; s++) {
				k = order[s]
				for (i = 2; i <= n[k]; i++) for (j = i; j > 1 && v[k, j] < v[k, j-1]; j--) { t = v[k, j]; v[k, j] = v[k, j-1]; v[k, j-1] = t }
				printf "  %s %d [%d]", k, v[k, int((n[k] + 1) / 2)], v[k, 1]
			}
			print ""
		}'
}

stored() { [[ $client == /nix/store/* ]]; }
if stored; then measure "clusters cold" "$sb/new" clusters cold; fi
measure "clusters warm" "$sb/new" clusters
start "$sb/again" list >/dev/null # which opens the cluster, for the next run
if stored; then measure "list cold" "$sb/again" list cold; fi
measure "list warm" "$sb/again" list

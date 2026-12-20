#!/usr/bin/env bash
# What a screen reader would see of the shell: runs a11yprobe (a private
# D-Bus daemon standing in for the accessibility bus and the AT-SPI
# registry; never the session bus) and the shell demo under Xvfb pointed
# at it, opens the pod list, and saves the probe's report to
# screenshots/shell-a11y-tree.txt. Run inside the verify shell.
#
#   verify/shell-a11y.sh <a11yprobe-binary> <shell-demo-binary>
set -euo pipefail
probe=$1 bin=$2
here="$(cd "$(dirname "$0")" && pwd)"
tmp="$(mktemp -d "${SPIKE_TMP:-${TMPDIR:-/tmp}}/a11y.XXX")"
pp= mp=
trap '[ -n "$pp" ] && kill "$pp" 2>/dev/null; [ -n "$mp" ] && kill "$mp" 2>/dev/null; wait 2>/dev/null; rm -rf "$tmp"' EXIT
# REGISTRYD=<at-spi2-registryd>: use the real AT-SPI registry instead of
# the stand-in, and report whether the application stays embedded.
report="$here/../screenshots/shell-a11y-tree.txt"
extra=()
if [ -n "${REGISTRYD:-}" ]; then
	report="$here/../screenshots/shell-a11y-registryd.txt"
	extra=(-registryd "$REGISTRYD")
fi
TMPDIR="$tmp" "$probe" -addr-file "$tmp/addr" -out "$report" -wait 25s -max 500 "${extra[@]}" &
pp=$!
for _ in $(seq 50); do [ -s "$tmp/addr" ] && break; sleep 0.1; done
[ -s "$tmp/addr" ] || { echo "probe did not start"; exit 1; }
# A11Y_MONITOR=<file>: record the accessibility bus traffic.
if [ -n "${A11Y_MONITOR:-}" ]; then
	env -i PATH="$PATH" dbus-monitor --address "$(cat "$tmp/addr")" >"$A11Y_MONITOR" 2>&1 &
	mp=$!
fi
cat >"$tmp/steps.sh" <<'STEPS'
click 600 200
sleep 4
key ctrl+k
typ "pods"
key Return
sleep 30
shot a11y-pods
STEPS
SPIKE_ENV="DBUS_SESSION_BUS_ADDRESS=$(cat "$tmp/addr") ${SPIKE_ENV:-}" "$here/shell-xvfb.sh" "$bin" shell "$tmp/steps.sh" --fake-cluster pods=2000,churn=20
wait "$pp" || true
pp=
echo "report: $report"

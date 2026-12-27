#!/usr/bin/env bash
# Runs the native client, and builds and starts it again each time one of its Go
# files is saved, at the place where it was. A build that fails leaves the old one
# open. It ends with the window, or with Ctrl+C.
set -uo pipefail
cd "$(dirname "$0")/../.."
state=$PWD/bin/native-dev
mkdir -p "$state"
if [ $# = 0 ]; then
	set -- --allow-writes --fake-cluster-state "$state" \
		--fake-cluster "pods=300,deployments=40,configmaps=30,events=200,nodes=5,namespaces=6,secrets=20,churn=1,metrics=true"
fi
export KLADOS_LOG_LEVEL="${KLADOS_LOG_LEVEL:-error}"
pid=
end() {
	[ -z "$pid" ] || { kill "$pid" && wait "$pid"; } 2>/dev/null
	exit
}
trap end INT TERM
# The first time all of native:build, then only what a saved file changes.
build() {
	if [ -z "$pid" ]; then
		mise run native:build
		return
	fi
	local flags=()
	[ ! -L bin/.klados-native-libs ] || flags=(-ldflags "-r $(readlink bin/.klados-native-libs)/lib")
	(cd internal/native && CGO_ENABLED=0 go build "${flags[@]}" -o ../../bin/klados-native .)
}
while :; do
	touch "$state/built"
	if build >"$state/build.log" 2>&1; then
		[ -z "$pid" ] || { kill "$pid" && wait "$pid"; } 2>/dev/null
		bin/klados-native "$@" &
		pid=$!
		echo "$(date +%T) running"
	else
		echo "$(date +%T) does not build, the window is the one from before:"
		grep -E '\.go:[0-9]+' "$state/build.log" | head -n 12
	fi
	until [ -n "$(find internal/native internal/ui -name '*.go' -newer "$state/built" -print -quit)" ]; do
		if [ -n "$pid" ] && ! kill -0 "$pid" 2>/dev/null; then
			echo "$(date +%T) the window was closed"
			exit
		fi
		sleep 0.2
	done
done

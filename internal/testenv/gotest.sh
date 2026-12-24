#!/usr/bin/env bash
# gotest.sh "<dir>=<processes> ..." [go flags] <packages>: go test -race in a
# sandbox, the packages with many tests in several processes, then a verdict
# with every part of it. A test that hangs, or was never built, prints no
# failure: ok is only what said so. The output is kept in bin/test-logs.
set -uo pipefail
export GOCACHE="$(go env GOCACHE)" GOMODCACHE="$(go env GOMODCACHE)" GOPATH="$(go env GOPATH)" CGO_ENABLED=1
split=$1 flags=() began=$SECONDS bad=0
shift
while [[ $1 == -* ]]; do flags+=("$1"); shift; done
top=$(git rev-parse --show-toplevel) work=$(mktemp -d)
logs=$top/bin/test-logs/$(basename "$PWD")
rm -rf "$logs"
mkdir -p "$logs" "$work"/{home,bin}
# The tests write and sync thousands of small files.
ram=$work
[ "$(df --output=avail /dev/shm 2>/dev/null | tail -1)" -gt 4000000 ] 2>/dev/null && ram=$(mktemp -d /dev/shm/klados-test.XXXXXX)
trap 'rm -rf "$work" "$ram"' EXIT

sandbox() {
	env -u KUBECONFIG -u DOCKER_CONFIG -u DISPLAY -u WAYLAND_DISPLAY HOME="$work/home" XDG_CONFIG_HOME="$work/home/.config" \
		XDG_STATE_HOME="$work/home/.local/state" XDG_DATA_HOME="$work/home/.local/share" XDG_CACHE_HOME="$work/home/.cache" \
		DBUS_SESSION_BUS_ADDRESS="unix:path=$work/no-bus" KLADOS_TEST_WASM="$top/bin/test-wasm" "$@"
}
verdict() { # <ok|FAILED|MISSING> <part> <what>
	[ "$1" = ok ] || bad=1
	printf '%-8s %-34s %s\n' "$@" >>"$work/verdict"
}
output() { # <log> <test>: what the test said
	awk -v t="$2" '$2 == "RUN" && $3 == t {on = 1} on {print} on && $0 ~ "--- FAIL: " t " " {exit}' "$1" | tail -n 150
}

module=$(go list "${flags[@]}" -m)
mapfile -t rest < <(go list "${flags[@]}" "$@")
parts=()
for s in $split; do
	parts+=("./${s%=*}")
	mapfile -t rest < <(printf '%s\n' "${rest[@]}" | grep -vx "$module/${s%=*}")
done
[ ${#parts[@]} = 0 ] || go test -race "${flags[@]}" -c -o "$work/bin/" "${parts[@]}" || bad=1

sandbox go test -race -timeout 20m "${flags[@]}" -exec "env TMPDIR=$ram" "${rest[@]}" 2>&1 | tee "$logs/rest.log" &
for s in $split; do
	dir=${s%=*} n=${s#*=} name=$(basename "${s%=*}")
	(cd "$dir" && TMPDIR=$ram sandbox "$work/bin/$name.test" -test.list .) | grep -E '^(Test|Example|Fuzz)' >"$work/$name.list"
	for ((i = 0; i < n; i++)); do
		awk -v n="$n" -v i="$i" 'NR % n == i' "$work/$name.list" >"$work/$name.$i"
		(
			cd "$dir"
			from=$SECONDS
			TMPDIR=$ram sandbox "$work/bin/$name.test" -test.v -test.paniconexit0 -test.timeout 20m \
				-test.run "^($(paste -sd'|' "$work/$name.$i"))\$" >"$logs/$name.$i.log" 2>&1
			echo "$? $((SECONDS - from))" >"$work/$name.$i.end"
		) &
	done
done
wait

for p in "${rest[@]}"; do
	line=$(grep -P "^(ok  |FAIL|\?   )\t$p(\t| )" "$logs/rest.log" | head -1)
	case $line in
	ok* | \?*) ;;
	FAIL*) verdict FAILED "${p#"$module"/}" "(${logs#"$top"/}/rest.log)" ;;
	*) verdict MISSING "${p#"$module"/}" "it said nothing" ;;
	esac
done
[ $bad = 1 ] || verdict ok "the other packages" "${#rest[@]}"
for s in $split; do
	dir=${s%=*} n=${s#*=} name=$(basename "${s%=*}")
	[ -s "$work/$name.list" ] || verdict MISSING "$dir" "it has no tests, or was not built"
	for ((i = 0; i < n; i++)); do
		log=$logs/$name.$i.log
		read -r code took <"$work/$name.$i.end" || code=none took=0
		failed=$(grep -oP -- '^--- FAIL: \K\S+' "$log")
		ended=$(grep -oP -- '--- (PASS|SKIP|FAIL): \K[^/ ]+(?= \()' "$log" | sort -u)
		missing=$(comm -23 <(sort -u "$work/$name.$i") <(echo "$ended") | tr '\n' ' ')
		for t in $failed; do output "$log" "$t"; done
		if [ -n "$missing" ]; then
			grep -m1 -A60 -E '^(panic:|fatal error:|WARNING: DATA RACE)' "$log"
			verdict MISSING "$dir $((i + 1))/$n" "$missing"
		fi
		if [ -n "$failed" ] || [ "$code" != 0 ]; then
			verdict FAILED "$dir $((i + 1))/$n" "${failed//$'\n'/ } (exit $code, ${log#"$top"/})"
		elif [ -z "$missing" ]; then
			verdict ok "$dir $((i + 1))/$n" "$(wc -l <"$work/$name.$i") tests, ${took}s"
		fi
	done
done
leaks=$(find "$work/home" -mindepth 1 -not -path "$work/home/.config" -not -path "$work/home/.config/go" -not -path "$work/home/.config/go/*")
[ -z "$leaks" ] || verdict FAILED "a package wrote to HOME" "$leaks: give it a TestMain that calls testenv.Main"
echo "--- go test, $((SECONDS - began))s"
cat "$work/verdict"
exit $bad

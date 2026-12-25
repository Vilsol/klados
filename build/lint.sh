#!/usr/bin/env bash
# Looks for mistakes in the Go code: golangci-lint with .golangci.yml over the main
# module, as server and as desktop app, and the native client's, and gofmt over
# every file. The spikes are formatted and no more.
#
#   build/lint.sh          # everything
#   build/lint.sh main     # only the packages that differ from main
set -uo pipefail
cd "$(dirname "$0")/.."
bad=0

files=$(git ls-files '*.go')
if [ $# -gt 0 ]; then
	base=$(git merge-base "$1" HEAD) || exit 1
	files=$(git diff --name-only --diff-filter=d "$base" -- '*.go')
fi

ugly=$(xargs -r gofmt -l <<<"$files")
if [ -n "$ugly" ]; then
	printf 'not formatted (gofmt -w):\n%s\n' "$ugly" >&2
	bad=1
fi

# packages reads files and writes the packages of the module in $1 that have them.
packages() { sed -n "s|^$1||p" | xargs -r dirname | sort -u | sed 's|^|./|'; }

# lint <folder of the module> <build tags>, for the packages it reads.
lint() {
	local found
	mapfile -t found
	[ ${#found[@]} = 0 ] || (cd "$1" && golangci-lint run --build-tags "$2" "${found[@]}") || bad=1
}

own=$(grep -vE '^(internal/native|spikes|sdk|examples)/|/testdata/' <<<"$files")
lint . headless,realapi,e2e < <(packages '' <<<"$own")
# The desktop app, where it is another program.
lint . '' < <(xargs -r grep -l '^//go:build.*headless' <<<"$own" | packages '')
if grep -q '^internal/native/' <<<"$files"; then
	GOWORK=$(internal/native/workspace.sh) || exit 1
	export GOWORK CGO_ENABLED=0
	lint internal/native '' < <(packages internal/native/ <<<"$files")
fi
exit $bad

#!/usr/bin/env bash
# Builds the shell demo against a patched copy of the pinned go-gui module
# (the list spike's patches, then the shell's own in ../patches),
# as spikes/nativeui/gogui/build.sh does for the list spike: the copy goes
# to bin/shell-demo-build/go-gui with spikes/nativeui/gogui/patches/*.patch
# applied, and a generated modfile points go-gui at it. go.mod, go.sum and
# the module cache stay untouched.
#
#   build.sh [output]          build bin/klados-shell-demo (or output)
#   build.sh --modfile-only    prepare the copy and modfile (for go test)
#   build.sh --print-modfile   print the modfile's path
set -euo pipefail
cd "$(dirname "$0")"
work=$(realpath -m ../../../../bin/shell-demo-build)
if [ "${1:-}" = --print-modfile ]; then
	echo "$work/build.mod"
	exit 0
fi
mod=$(go list -m -f '{{.Dir}}' github.com/go-gui-org/go-gui)
stamp="$work/.stamp"
want=$(cat ../../gogui/patches/*.patch ../patches/*.patch go.mod go.sum | sha256sum | cut -d' ' -f1)
if [ "$(cat "$stamp" 2>/dev/null)" != "$want" ]; then
	rm -rf "$work"
	mkdir -p "$work"
	cp -r "$mod" "$work/go-gui"
	chmod -R u+w "$work/go-gui"
	for p in ../../gogui/patches/*.patch ../patches/*.patch; do
		patch -s -p1 -d "$work/go-gui" <"$p"
	done
	cp go.mod "$work/build.mod"
	cp go.sum "$work/build.sum"
	printf '\nreplace github.com/go-gui-org/go-gui => %s\n' "$work/go-gui" >>"$work/build.mod"
	echo "$want" >"$stamp"
fi
[ "${1:-}" = --modfile-only ] && exit 0
out=$(realpath -m "${1:-../../../../bin/klados-shell-demo}")
CGO_ENABLED=0 go build -modfile "$work/build.mod" -o "$out" .

#!/usr/bin/env bash
# Builds the FluidUI spike against a patched copy of the pinned Wails v3 module,
# in bin/wails-src, as ../gogui/build.sh does with go-gui. Without cgo: GTK 4 is
# loaded at run time, so nothing but Go is needed here.
#
#   build.sh [output]
set -euo pipefail
cd "$(dirname "$0")"
out=$(realpath -m "${1:-../../../bin/klados-spike-wailsgpu}")
work=$(realpath -m ../../../bin/wails-src)
mod=$(go list -m -f '{{.Dir}}' github.com/wailsapp/wails/v3)
rm -rf "$work"
mkdir -p "$work"
cp -r "$mod" "$work/v3"
chmod -R u+w "$work/v3"
for p in patches/*.patch; do
	patch -s -p1 -d "$work/v3" <"$p"
done
cp go.mod "$work/build.mod"
cp go.sum "$work/build.sum"
printf '\nreplace github.com/wailsapp/wails/v3 => %s\n' "$work/v3" >>"$work/build.mod"
CGO_ENABLED=0 go build -tags "${SPIKE_TAGS:-purego}" -modfile "$work/build.mod" -o "$out" .

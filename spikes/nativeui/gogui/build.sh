#!/usr/bin/env bash
# Builds the go-gui spike against a patched copy of the pinned go-gui
# module: copies it from the module cache to bin/gogui-src, applies
# patches/*.patch (plain diffs against the module root), and builds with a
# generated go.mod that replaces go-gui with the copy. The spike's go.mod and
# the module cache stay untouched.
#
#   build.sh [output]
set -euo pipefail
cd "$(dirname "$0")"
out=$(realpath -m "${1:-../../../bin/klados-spike-gogui}")
work=$(realpath -m ../../../bin/gogui-src)
mod=$(go list -m -f '{{.Dir}}' github.com/go-gui-org/go-gui)
rm -rf "$work"
mkdir -p "$work"
cp -r "$mod" "$work/go-gui"
chmod -R u+w "$work/go-gui"
for p in patches/*.patch; do
	patch -s -p1 -d "$work/go-gui" <"$p"
done
cp go.mod "$work/build.mod"
cp go.sum "$work/build.sum"
# The copy's own relative replaces, if any, do not apply to a dependency.
printf '\nreplace github.com/go-gui-org/go-gui => %s\n' "$work/go-gui" >>"$work/build.mod"
CGO_ENABLED=0 go build -modfile "$work/build.mod" -o "$out" .

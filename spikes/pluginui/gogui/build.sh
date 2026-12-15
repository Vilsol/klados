#!/usr/bin/env bash
# Builds the plugin UI gallery on go-gui against a patched copy of the pinned
# go-gui module, as spikes/nativeui/gogui/build.sh does: copies it from the
# module cache to bin/pluginui-gogui-src, applies the native spike's
# patches (spikes/nativeui/gogui/patches/*.patch, used in place) and builds
# with a generated go.mod that replaces go-gui with the copy. This module's
# go.mod and the module cache stay untouched.
#
#   build.sh [output]
set -euo pipefail
cd "$(dirname "$0")"
out=$(realpath -m "${1:-../../../bin/klados-pluginui-demo}")
work=$(realpath -m ../../../bin/pluginui-gogui-src)
mod=$(go list -m -f '{{.Dir}}' github.com/go-gui-org/go-gui)
rm -rf "$work"
mkdir -p "$work"
cp -r "$mod" "$work/go-gui"
chmod -R u+w "$work/go-gui"
for p in ../../nativeui/gogui/patches/*.patch; do
	patch -s -p1 -d "$work/go-gui" <"$p"
done
cp go.mod "$work/build.mod"
cp go.sum "$work/build.sum"
printf '\nreplace github.com/go-gui-org/go-gui => %s\n' "$work/go-gui" >>"$work/build.mod"
CGO_ENABLED=0 go build -p "${GO_BUILD_P:-6}" -modfile "$work/build.mod" -o "$out" .

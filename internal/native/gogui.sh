#!/usr/bin/env bash
# Prints the -modfile to build internal/native with: go.mod with go-gui
# replaced by a copy of the pinned release with klados' patches applied, in
# bin/native-gogui. go.mod itself and the module cache stay as they are.
#
# When go.mod replaces go-gui by itself (the fork), that is the answer and
# nothing is patched.
#
#   go build -modfile "$(./gogui.sh)" .
set -euo pipefail
cd "$(dirname "$0")"
module=github.com/go-gui-org/go-gui
root=$(realpath ../..)
if [ -n "$(go list -m -f '{{with .Replace}}{{.Path}}{{end}}' "$module")" ]; then
	echo "$PWD/go.mod"
	exit 0
fi
patches=("$root"/spikes/nativeui/gogui/patches/*.patch "$root"/spikes/nativeui/shell/patches/*.patch patches/*.patch)
work=$root/bin/native-gogui
mkdir -p "$root/bin"
exec 9>"$work.lock"
flock 9
want=$(cat "${patches[@]}" go.mod go.sum "$0" | sha256sum | cut -d' ' -f1)
if [ "$(cat "$work/stamp" 2>/dev/null)" != "$want" ]; then
	rm -rf "$work"
	mkdir -p "$work"
	go mod download "$module"
	cp -r "$(go list -m -f '{{.Dir}}' "$module")" "$work/go-gui"
	chmod -R u+w "$work/go-gui"
	for p in "${patches[@]}"; do
		patch -s -p1 -d "$work/go-gui" <"$p" >&2
	done
	# go resolves a modfile's relative paths against go.mod's directory.
	cp go.mod "$work/build.mod"
	cp go.sum "$work/build.sum"
	printf '\nreplace %s => %s\n' "$module" "$work/go-gui" >>"$work/build.mod"
	echo "$want" >"$work/stamp"
fi
echo "$work/build.mod"

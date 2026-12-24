#!/usr/bin/env bash
# Prints the -modfile to build internal/native with: go.mod with go-gui and
# go-glyph, which draws its text, replaced by copies of the pinned releases with
# klados' patches applied, in bin/native-gogui. go.mod itself and the module
# cache stay as they are.
#
# What go.mod replaces by itself (the fork) is not patched.
#
#   go build -modfile "$(./gogui.sh)" .
set -euo pipefail
cd "$(dirname "$0")"
root=$(realpath ../..)
declare -A patches=(
	# In this order: the later ones change what the first ones did.
	[go-gui]="$(echo ../../spikes/nativeui/{gogui,shell}/patches/*.patch patches/*.patch)"
	[go-glyph]="$(echo patches/go-glyph/*.patch)"
)
modules=()
for name in go-gui go-glyph; do
	[ -n "$(go list -m -f '{{with .Replace}}{{.Path}}{{end}}' "github.com/go-gui-org/$name")" ] || modules+=("$name")
done
if [ ${#modules[@]} = 0 ]; then
	echo "$PWD/go.mod"
	exit 0
fi
work=$root/bin/native-gogui
mkdir -p "$root/bin"
exec 9>"$work.lock"
flock 9
want=$(cat ${patches[@]} go.mod go.sum "$0" | sha256sum | cut -d' ' -f1)
if [ "$(cat "$work/stamp" 2>/dev/null)" != "$want" ]; then
	rm -rf "$work"
	mkdir -p "$work"
	# go resolves a modfile's relative paths against go.mod's directory. The
	# binary says what they are, so they are not absolute.
	cp go.mod "$work/build.mod"
	cp go.sum "$work/build.sum"
	for name in "${modules[@]}"; do
		module=github.com/go-gui-org/$name
		go mod download "$module"
		cp -r "$(go list -m -f '{{.Dir}}' "$module")" "$work/$name"
		chmod -R u+w "$work/$name"
		for p in ${patches[$name]}; do
			patch -s -p1 -d "$work/$name" <"$p" >&2
		done
		printf '\nreplace %s => ../../bin/native-gogui/%s\n' "$module" "$name" >>"$work/build.mod"
	done
	echo "$want" >"$work/stamp"
fi
echo "$work/build.mod"

#!/usr/bin/env bash
# Prints the GOWORK to look at internal/native with: a workspace of it alone, with
# the patched modules of gogui.sh. For tools that load packages by themselves and
# do not work with a -modfile (golangci-lint, govulncheck).
#
#   GOWORK="$(./workspace.sh)" govulncheck .
set -euo pipefail
cd "$(dirname "$0")"
modfile=$(./gogui.sh)
work=$(realpath ../..)/bin/native-gogui.work
{
	sed -n 's/^go .*/&/p' go.mod
	echo 'use ../internal/native'
	# A workspace resolves a relative path against its own folder.
	sed -n 's|^\(replace .* => \)\.\./\.\./bin/|\1./|p' "$modfile"
} >"$work.$$"
mv "$work.$$" "$work"
echo "$work"

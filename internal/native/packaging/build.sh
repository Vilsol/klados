#!/usr/bin/env bash
# Makes the packages of the native client for Linux on amd64, in bin/packages: a
# deb, an rpm and an AppImage. `mise run native:packages` runs it, with the tools
# it needs from nixpkgs. No root, and what it downloads comes through Nix, by
# checksum, and stays in its store.
#
# VERSION is that of the packages, MAINTAINER who the deb and the rpm name.
set -euo pipefail
cd "$(dirname "$0")/../../.."
here=$PWD/internal/native/packaging out=$PWD/bin/packages
export VERSION=${VERSION:-0.0.1} MAINTAINER=${MAINTAINER:-The klados project <https://github.com/Vilsol/klados/issues>}
SOURCE_DATE_EPOCH=$(git log -1 --format=%ct) # that of a nix shell is 1980
export SOURCE_DATE_EPOCH
work=$(mktemp -d "$PWD/bin/packages.XXXX")
trap 'chmod -R u+w "$work"; rm -rf "$work"' EXIT
mkdir -p "$out"

# What all three install.
share=$work/root/usr/share doc=$work/root/usr/share/doc/klados-native
(cd internal/native && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags '-s -w' -modfile "$(./gogui.sh)" -o "$work/root/usr/bin/klados-native" .)
install -Dm644 "$here/klados-native.desktop" -t "$share/applications"
desktop-file-validate "$share/applications/klados-native.desktop"
install -Dm644 build/appicon.png "$share/icons/hicolor/512x512/apps/klados-native.png"
install -Dm644 LICENSE "$doc/copyright"
install -Dm644 internal/native/fonts/LICENSE-*.txt -t "$doc"
(cd internal/native && go list -modfile "$(./gogui.sh)" -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}' .) | sort -u |
	while read -r module dir; do
		[[ $module != github.com/Vilsol/klados* ]] || continue
		files=$(find "$dir" -maxdepth 1 -type f \( -iname 'licen[cs]e*' -o -iname 'copying*' -o -iname 'notice*' -o -iname 'third_party*' \) | sort)
		[ -n "$files" ] || echo "no licence found: $module" >&2
		printf '\n==== %s ====\n\n' "$module"
		[ -z "$files" ] || xargs -d '\n' cat <<<"$files"
	done >"$doc/THIRD-PARTY-LICENSES.txt"

for format in deb rpm; do
	(cd "$work" && nfpm package -f "$here/nfpm.yaml" -p "$format" -t "$out")
done

# The AppImage also has libraries for a system without them (bundled_linux.go).
# Not libEGL, which is a part of the system's GL driver, and not libdecor, for
# the frame of the window on GNOME: it is useless without a plugin, which needs
# Pango or GTK, and Xwayland brings it.
app=$work/AppDir lib=$work/AppDir/usr/lib/klados-native
cp -r "$work/root" "$app"
mkdir -p "$lib"
out() { nix build --inputs-from . --no-link --print-out-paths "nixpkgs#$1^${2:-out}"; }
from() {
	install -m755 "$(out "$1")/lib/$2" -t "$lib"
	patchelf --remove-rpath "$lib/$2"
}
from libffi libffi.so.8
from wayland libwayland-client.so.0
from wayland libwayland-egl.so.1
from libxkbcommon libxkbcommon.so.0
for name in libffi wayland libxkbcommon; do
	printf '\n==== %s (AppImage) ====\n\n' "$name"
	source=$(out "$name.src")
	if [ -d "$source" ]; then cat "$source/LICENSE"; else tar -xOf "$source" --wildcards --no-wildcards-match-slash '*/LICENSE' '*/COPYING' 2>/dev/null || true; fi
done >>"$app/usr/share/doc/klados-native/THIRD-PARTY-LICENSES.txt"
ln -s usr/bin/klados-native "$app/AppRun"
ln -s usr/share/applications/klados-native.desktop "$app/klados-native.desktop"
ln -s usr/share/icons/hicolor/512x512/apps/klados-native.png "$app/klados-native.png"
ln -s klados-native.png "$app/.DirIcon"
runtime=$(nix store prefetch-file --json --expected-hash sha256-L8qLRDySUQ8Ug6iD9gBhrQm0a5eLJjHIB82HOkfsJg0= \
	https://github.com/AppImage/type2-runtime/releases/download/20251108/runtime-x86_64 | sed -E 's/.*"storePath":"([^"]+)".*/\1/')
mksquashfs "$app" "$work/fs" -root-owned -noappend -comp zstd -quiet -no-progress
image=$out/klados-native-$VERSION-x86_64.AppImage
cat "$runtime" "$work/fs" >"$image"
chmod 755 "$image"
ls -l "$out" | awk 'NR > 1 { print $5, $9 }'

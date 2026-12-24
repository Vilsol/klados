#!/usr/bin/env bash
# Looks into the packages of the desktop app and starts the klados of each on a
# fake cluster, with a throwaway HOME. VERSION, if set, is what they must have.
#   build/linux/check.sh bin/klados.deb bin/klados.rpm bin/klados-x86_64.AppImage
# Needs dpkg-deb, rpm, rpm2cpio, cpio, readelf, desktop-file-validate and curl.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
fail() { echo "$package: $*" >&2; exit 1; }

# What libwebkit2gtk-4.1 and libgtk-3 bring, beside themselves and glibc.
known='^(libwebkit2gtk-4\.1|libgtk-3|libgdk-3|libgdk_pixbuf-2\.0|libpango(cairo)?-1\.0|libharfbuzz|libatk-1\.0|libcairo(-gobject)?|libz|libjavascriptcoregtk-4\.1|libsoup-3\.0|libglib-2\.0|libgobject-2\.0|libgio-2\.0|libgmodule-2\.0|libc|libm|libdl|libpthread|libresolv|ld-linux-x86-64)\.so'

starts() { # binary
	local home=$work/home log=$work/log url page pid
	mkdir -p "$home"
	env -i HOME="$home" TMPDIR="$home" XDG_CONFIG_HOME="$home/config" XDG_STATE_HOME="$home/state" XDG_DATA_HOME="$home/data" XDG_CACHE_HOME="$home/cache" \
		"$1" serve --fake-cluster pods=50 --addr 127.0.0.1:0 >"$log" 2>&1 &
	pid=$!
	for _ in $(seq 120); do
		url=$(sed 's/\x1b\[[0-9;]*m//g' "$log" | grep -o 'addr=127.0.0.1:[1-9][0-9]*' | head -n 1 | cut -d= -f2 || true)
		[ -n "$url" ] && break
		kill -0 "$pid" 2>/dev/null || break
		sleep 0.5
	done
	[ -n "$url" ] || { kill "$pid" 2>/dev/null; cat "$log" >&2; fail "klados did not start"; }
	page=$(curl -fsS -m 20 "http://$url/" || true)
	[[ $page == *'<script'* ]] || { kill "$pid"; fail "serves no page"; }
	kill -TERM "$pid"
	timeout 20 tail --pid="$pid" -f /dev/null || { kill -KILL "$pid"; fail "does not stop at SIGTERM"; }
	wait "$pid" || fail "ends with status $? at SIGTERM"
}

holds() { # folder
	local bin=$1/usr/bin/klados doc=$1/usr/share/doc/klados
	[ -x "$bin" ] || fail "no usr/bin/klados"
	cmp "$here/../../LICENSE" "$doc/copyright" || fail "the licence is missing"
	grep -q 'github.com/wailsapp/wails' "$doc/third-party-notices.txt" || fail "the licences of others are missing"
	desktop-file-validate "$1/usr/share/applications/klados.desktop" || fail "the desktop entry is not valid"
	cmp "$here/../appicon.png" "$1/usr/share/icons/hicolor/512x512/apps/klados.png" || fail "the icon is missing"
	local unknown
	unknown=$(readelf -d "$bin" | sed -n 's/.*(NEEDED).*\[\(.*\)\]/\1/p' | grep -vE "$known" | tr '\n' ' ' || true)
	[ -z "$unknown" ] || fail "links what it does not depend on: $unknown"
	starts "$bin"
}

for package; do
	dir=$work/$(basename "$package")
	mkdir "$dir"
	case $package in
	*.deb)
		dpkg-deb -x "$package" "$dir"
		version=$(dpkg-deb -f "$package" Version)
		depends=$(dpkg-deb -f "$package" Depends)
		needs="libc6 (>= $("$here/glibc.sh" "$dir/usr/bin/klados"))"
		holds "$dir"
		;;
	*.rpm)
		rpm2cpio "$package" | (cd "$dir" && cpio -idm --quiet)
		version=$(rpm -qp --qf '%{VERSION}' "$package")
		depends=$(rpm -qp --requires "$package")
		needs="libc.so.6(GLIBC_$("$here/glibc.sh" "$dir/usr/bin/klados"))(64bit)"
		holds "$dir"
		;;
	*.AppImage)
		image=$(realpath "$package")
		(cd "$dir" && "$image" --appimage-extract >/dev/null)
		dir=$dir/squashfs-root version=${VERSION:-} depends='' needs=''
		[ -n "$(find "$dir" -name gschemas.compiled)" ] || fail "no GSettings schemas: GTK ends klados without them"
		[ -n "$(find "$dir" -name WebKitWebProcess)" ] || fail "no WebKitWebProcess"
		starts "$dir/AppRun"
		;;
	*) fail "is no package that this knows" ;;
	esac
	[[ $depends == *"$needs"* ]] || fail "does not depend on $needs, but on: $depends"
	# rpm and deb write 1.0.0-rc.1 as 1.0.0~rc.1
	[ -z "${VERSION:-}" ] || [[ ${version/\~/-} == "$VERSION"* ]] || fail "has version $version, not $VERSION"
	echo "$package is fine ($version)"
done

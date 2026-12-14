#!/usr/bin/env bash
# Builds gio/wasmsize and gogui/wasmsize for GOOS=js GOARCH=wasm (stripped)
# and prints raw, gzip -9 and brotli -q 11 sizes. Needs brotli on PATH
# (`nix shell nixpkgs#brotli`).
set -euo pipefail
cd "$(dirname "$0")/.."
out=$(realpath -m ../../bin/wasm)
mkdir -p "$out"
for t in gio gogui; do
	(cd "$t" && GOOS=js GOARCH=wasm CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$out/$t.wasm" ./wasmsize)
	printf '%s raw=%d gzip=%d brotli=%d\n' "$t" "$(wc -c <"$out/$t.wasm")" \
		"$(gzip -9 -c "$out/$t.wasm" | wc -c)" "$(brotli -q 11 -c "$out/$t.wasm" | wc -c)"
done

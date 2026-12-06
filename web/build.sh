#!/bin/sh
# Builds the demo page into web/dist: the decoder as WebAssembly, the
# wasm_exec.js that belongs to the Go toolchain doing the build, and the page.
set -eu
cd "$(dirname "$0")/.."
out=web/dist
rm -rf "$out"
mkdir -p "$out"
GOOS=js GOARCH=wasm go build -trimpath -ldflags="-s -w" -o "$out/furlong.wasm" ./cmd/furlong-wasm
goroot=$(go env GOROOT)
if [ -f "$goroot/lib/wasm/wasm_exec.js" ]; then
	cp "$goroot/lib/wasm/wasm_exec.js" "$out/"
else
	cp "$goroot/misc/wasm/wasm_exec.js" "$out/"
fi
cp web/index.html web/app.js "$out/"
echo "built $out"

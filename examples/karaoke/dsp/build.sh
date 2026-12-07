#!/bin/sh
set -eu
cd "$(dirname "$0")"
"${ZIG:-zig}" cc -target wasm32-freestanding -O3 -nostdlib -fno-builtin \
  -Wl,-z,stack-size=16384 -Wl,--no-entry -Wl,--export=reset -Wl,--export=process -Wl,--export=buffer \
  -Wl,--export-memory -Wl,--strip-all -o ../karaoke.wasm karaoke.c
chmod 644 ../karaoke.wasm

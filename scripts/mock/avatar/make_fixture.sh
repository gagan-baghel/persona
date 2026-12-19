#!/bin/bash
# Makes scripts/mock/avatar/fixture.bin again (the mock hub's talking-head avatar, #29298): builds make_fixture.swift on
# this Mac and runs it. Needs Xcode (VideoToolbox's H.264 encoder, the system's Opus encoder).
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
xcrun swiftc -O -parse-as-library -o "$tmp/make_fixture" "$here/make_fixture.swift"
"$tmp/make_fixture" "$here/fixture.bin"

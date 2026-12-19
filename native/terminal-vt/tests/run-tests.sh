#!/usr/bin/env bash
set -euo pipefail
TESTS=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
source "$TESTS/../scripts/common.sh"

JDK=$("$VT_ROOT/scripts/java-home.sh")
vt_init
HOST="$VT_TMP/host"
"$VT_ROOT/scripts/build-host.sh" "$HOST"
case "$(uname -s)" in
  Darwin)
    compiler=(xcrun --sdk macosx clang)
    extension=dylib
    system_libs=()
    ;;
  Linux)
    compiler=("${CC:-clang}")
    extension=so
    system_libs=(-lm -ldl)
    ;;
  *) exit 2 ;;
esac
python3 -B "$TESTS/recorded-fixture.py" "$VT_ROOT/../../spec/fixtures/terminal/recorded.json" \
  "$VT_TMP/recorded-fixture.inc"
printf 'terminal-vt-test: C wrapper with ASan and UBSan\n'
"${compiler[@]}" -std=c11 -g -O1 -Wall -Wextra -Werror -pthread -fsanitize=address,undefined \
  -fno-sanitize-recover=all -fno-omit-frame-pointer -I"$VT_ROOT/c" -I"$VT_SOURCE/include" -I"$VT_TMP" \
  "$TESTS/test_persona_terminal_vt.c" "$VT_ROOT/c/persona_terminal_vt.c" "$HOST/libpersona_terminal_vt.a" \
  ${system_libs[@]+"${system_libs[@]}"} -o "$VT_TMP/c-tests"
"$VT_TMP/c-tests"

"$JDK/bin/java" -version
"$JDK/bin/javac" -encoding UTF-8 -d "$VT_TMP/classes" "$TESTS"/jni/persona/core/terminalvt/*.java
"$JDK/bin/java" -Xcheck:jni -cp "$VT_TMP/classes" persona.core.terminalvt.HostJniSmokeTest \
  "$HOST/libpersona_terminal_vt.$extension"

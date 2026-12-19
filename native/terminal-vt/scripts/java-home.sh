#!/usr/bin/env bash
# Print the JDK 21 directory used by the host build and JNI smoke test.
set -euo pipefail

jdk=${JAVA_HOME:-}
if [[ -z $jdk && $(uname -s) == Darwin ]]; then
  if command -v brew >/dev/null; then
    prefix=$(brew --prefix openjdk@21 2>/dev/null || true)
    candidate="$prefix/libexec/openjdk.jdk/Contents/Home"
    [[ ! -x $candidate/bin/javac ]] || jdk=$candidate
  fi
  if [[ -z $jdk ]]; then
    jdk=$(/usr/libexec/java_home -v 21 2>/dev/null || true)
  fi
elif [[ -z $jdk ]] && command -v javac >/dev/null; then
  jdk=$(python3 -I -c 'from pathlib import Path; import sys; print(Path(sys.argv[1]).resolve().parent.parent)' \
    "$(command -v javac)")
fi

if [[ -z $jdk || ! -f $jdk/include/jni.h || ! -x $jdk/bin/javac || ! -x $jdk/bin/java ]]; then
  printf 'persona-terminal-vt-host: install JDK 21 or set JAVA_HOME\n' >&2
  exit 1
fi
version=$("$jdk/bin/javac" -version)
case "$version" in
  'javac 21'|'javac 21.'*|'javac 21-'*) ;;
  *) printf 'persona-terminal-vt-host: expected JDK 21, found %s\n' "$version" >&2; exit 1 ;;
esac
cd "$jdk"
pwd -P

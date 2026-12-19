#!/usr/bin/env bash
# Shared initialization for the native build entry points.
VT_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
VT_BUILD_DIR="$VT_ROOT/build"
VT_SUPPORT="$VT_ROOT/scripts/build_support.py"

vt_init() {
  mkdir -p "${TMPDIR:-$VT_BUILD_DIR}"
  VT_TMP=$(mktemp -d "${TMPDIR:-$VT_BUILD_DIR}/persona-terminal-vt.XXXXXX")
  trap 'rm -rf "$VT_TMP"' EXIT
  local paths
  paths=$(python3 -B "$VT_SUPPORT" --tmp "$VT_TMP" paths) || return
  { IFS= read -r VT_ZIG && IFS= read -r VT_SOURCE; } <<< "$paths"
  export TMPDIR="$VT_TMP"
}

vt_build() {
  local target=$1
  shift
  if [[ $# != 0 ]]; then
    set -- --strip "$1"
  fi
  python3 -B "$VT_SUPPORT" --tmp "$VT_TMP" archive "$target" "$@"
}

vt_manifest() {
  python3 -B "$VT_SUPPORT" manifest "$1"
}

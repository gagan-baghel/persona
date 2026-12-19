#!/bin/sh
# Print GOFLAGS with -trimpath added, for the scripts that build and test Go (#10614):
#   flags=$(sh scripts/test/go_trimpath.sh) && export GOFLAGS="$flags"
# Without -trimpath, Go's build cache key includes each package's absolute directory, so every worktree compiles and
# caches every package again; with it, the same package at the same commit is one cache entry in all of them.
# The base is the effective GOFLAGS (the environment, else `go env -w`), kept as it is. A value that already sets the
# flag, -trimpath=false included, gets no -trimpath. docs/operations/testing.md, "Go build cache across worktrees".
# --test prints the value for steps that only build and run test binaries (#26136). It also adds
#   -gcflags=github.com/nwverse/persona/server/internal/assistant=-dwarf=false -ldflags=-w
# unless PERSONA_GO_TEST_DWARF is set to anything but empty or 0, or the base already sets -gcflags or -ldflags (the
# caller's flags win). go build, go vet and release builds never take it.
# docs/operations/testing.md, "Test binaries without debug information".
test_flags=
if [ "$#" -gt 0 ]; then
  if [ "$#" -ne 1 ] || [ "$1" != --test ]; then
    echo 'usage: sh scripts/test/go_trimpath.sh [--test]' >&2
    exit 2
  fi
  case ${PERSONA_GO_TEST_DWARF:-0} in
    0) test_flags='-gcflags=github.com/nwverse/persona/server/internal/assistant=-dwarf=false -ldflags=-w' ;;
  esac
fi
flags=$(go env GOFLAGS 2>/dev/null) || flags=${GOFLAGS-}
set -f
trimpath=-trimpath
for flag in $flags; do
  case $flag in
    -trimpath | -trimpath=* | --trimpath | --trimpath=*) trimpath= ;;
  esac
  # Go splits GOFLAGS with quoted.Split, so a caller's entry may also start with a quote ('-ldflags=-X main.v=1').
  case ${flag#[\"\']} in
    -gcflags | -gcflags=* | --gcflags | --gcflags=* | -ldflags | -ldflags=* | --ldflags | --ldflags=*) test_flags= ;;
  esac
done
for flag in $trimpath $test_flags; do
  flags=${flags:+$flags }$flag
done
printf '%s\n' "$flags"

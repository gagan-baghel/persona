#!/bin/bash
# agysb: run the real agy binary (black box, unmodified) in a network-isolated sandbox whose only "internet" is a fake
# egress server that records every request. A manual troubleshooting tool for when agy updates or behaves oddly; it is
# not part of CI or any merge check. Linux only; usage and what it found: docs/integrations/runtimes.md
# ("Antigravity CLI", the black-box sandbox paragraph).
#
#   scripts/test/agy-sandbox/run.sh [--mode MODES] [--tools N] [--agy-version latest|X.Y.Z | --agy-bin PATH]
#                                   [--sandbox auto|bwrap|unshare] [--timeout SECONDS] [--proxy] [--update-check]
#                                   [--model ID] [--copy-to DIR]
#
# MODES (comma list, or both = lazy,always-load, all = every mode): lazy (agy's default), always-load (per-tool
# _meta "antigravity/alwaysLoad" in tools/list), eager-session / eager-list / eager-init / eager-server (where
# _meta.antigravity goes), update (`agy update` against the fake release server).
#
# Sandbox: bwrap (only /usr, a synthetic /etc and the run directory are visible) when it works here, otherwise unshare
# (user + net + uts + pid namespaces; the filesystem is the host's). Either way the network namespace has only lo.
# No account is used: agy gets a fake Gemini API key and a base URL on the fake egress. Runs go to $AGYSB_ROOT/runs
# (default /tmp/agysb); each has fs-probe.txt (what the sandbox could see and write) and verdict.txt, whose last line
# is AGYSB: PASS|FAIL ...
set -uo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=${AGYSB_ROOT:-/tmp/agysb}
TOOLS=10 MODES="lazy always-load" AGYV=latest AGYBIN="" SANDBOX=auto TIMEOUT=240 PROXY="" MODEL="" UPDCHK="" COPYTO=""
while [ $# -gt 0 ]; do
  case "$1" in
    --tools) TOOLS=$2; shift 2 ;;
    --mode) MODES=${2//,/ }; [ "$MODES" = both ] && MODES="lazy always-load"
      [ "$MODES" = all ] && MODES="lazy eager-session eager-list eager-init eager-server always-load update"; shift 2 ;;
    --agy-version) AGYV=$2; shift 2 ;;
    --agy-bin) AGYBIN=$2; shift 2 ;;
    --sandbox) SANDBOX=$2; shift 2 ;;
    --timeout) TIMEOUT=$2; shift 2 ;;
    --proxy) PROXY=1; shift ;;
    --update-check) UPDCHK=1; shift ;;
    --model) MODEL=$2; shift 2 ;;
    --copy-to) COPYTO=$2; shift 2 ;;
    *) echo "unknown argument $1" >&2; exit 2 ;;
  esac
done
mkdir -p "$ROOT/agy" "$ROOT/bin" "$ROOT/runs"

# 1. agy: the official public release (no account), verified against the manifest's sha512 and cached per version;
#    or a binary given with --agy-bin, used as it is.
# The release server is the one Google's own install script downloads from.
INSTALLER=https://antigravity.google/cli/install.sh
if [ -n "$AGYBIN" ]; then
  AGY=$(cd "$(dirname "$AGYBIN")" && pwd)/$(basename "$AGYBIN")
  [ -x "$AGY" ] || { echo "AGYSB: FAIL $AGYBIN is not executable"; exit 1; }
  AGYV=given
else
  if [ "$AGYV" = latest ] || [ ! -x "$ROOT/agy/$AGYV/agy" ]; then
    updater=$(curl -fsSL -m 30 "$INSTALLER" | sed -n 's/^DOWNLOAD_BASE_URL="\(.*\)"$/\1/p')
    [ -n "$updater" ] || { echo "AGYSB: FAIL cannot find the release server in $INSTALLER"; exit 1; }
    manifest=$(curl -fsSL -m 30 "$updater/manifests/linux_amd64.json") || { echo "AGYSB: FAIL cannot read the agy manifest"; exit 1; }
    latest=$(printf '%s' "$manifest" | python3 -c 'import json,sys; print(json.load(sys.stdin)["version"])')
    [ "$AGYV" = latest ] && AGYV=$latest
  fi
  AGY=$ROOT/agy/$AGYV/agy
  if [ ! -x "$AGY" ]; then
    [ "$AGYV" = "$latest" ] || { echo "AGYSB: FAIL agy $AGYV is not cached and only the latest ($latest) can be downloaded"; exit 1; }
    url=$(printf '%s' "$manifest" | python3 -c 'import json,sys; print(json.load(sys.stdin)["url"])')
    sha=$(printf '%s' "$manifest" | python3 -c 'import json,sys; print(json.load(sys.stdin)["sha512"])')
    mkdir -p "$ROOT/agy/$AGYV"
    curl -fsSL -m 600 -o "$ROOT/agy/$AGYV/pkg.tar.gz" "$url" || { echo "AGYSB: FAIL download"; exit 1; }
    [ "$(sha512sum "$ROOT/agy/$AGYV/pkg.tar.gz" | cut -d' ' -f1)" = "$sha" ] || { echo "AGYSB: FAIL sha512 mismatch"; exit 1; }
    # -m: a fresh mtime, so tmp cleaners that go by age leave the cache alone
    tar -m -xzf "$ROOT/agy/$AGYV/pkg.tar.gz" -C "$ROOT/agy/$AGYV" antigravity && mv "$ROOT/agy/$AGYV/antigravity" "$AGY"
    rm -f "$ROOT/agy/$AGYV/pkg.tar.gz"
  fi
  chmod 555 "$AGY"
fi
AGYSHA=$(sha256sum "$AGY" | cut -d' ' -f1)

# 2. agysb itself (standard library only); a machine without Go uses a prebuilt $ROOT/bin/agysb.
SELF=$ROOT/bin/agysb
if command -v go >/dev/null; then
  export GOCACHE=$ROOT/gocache GOTOOLCHAIN=local GOFLAGS='' CGO_ENABLED=0
  (cd "$HERE/agysb" && nice -n 10 go build -p 4 -o "$SELF" .) || { echo "AGYSB: FAIL build"; exit 1; }
elif [ ! -x "$SELF" ]; then
  echo "AGYSB: FAIL no Go here and no prebuilt $SELF (build one elsewhere with CGO_ENABLED=0 go build)"; exit 1
fi

# 3. Sandbox mode.
BWRAP=$(command -v bwrap || true)
bwrap_ok() { [ -n "$BWRAP" ] && "$BWRAP" --unshare-all --uid 0 --gid 0 --cap-add CAP_NET_BIND_SERVICE --ro-bind / / --dev /dev --proc /proc true 2>/dev/null; }
case $SANDBOX in
  auto) if bwrap_ok; then SBX=bwrap; else SBX=unshare; fi ;;
  bwrap) bwrap_ok || { echo "AGYSB: FAIL bwrap does not work here"; exit 1; }; SBX=bwrap ;;
  unshare) SBX=unshare ;;
  *) echo "AGYSB: FAIL --sandbox auto|bwrap|unshare"; exit 2 ;;
esac
REALHOST=$(hostname)
OUTSIDE=$ROOT/outside-probe   # a host directory the sandbox should not be able to write
mkdir -p "$OUTSIDE"

# bwrap: an empty root with /usr read-only, a synthetic /etc (no machine-id, no host names), the scripts, agy and
# agysb read-only, and the run directory read-write. uid 0 and CAP_NET_BIND_SERVICE only inside, for ports 53 and 443.
run_bwrap() {
  local etc=$RUN/etc d
  mkdir -p "$etc"
  printf 'root:x:0:0:root:/root:/bin/bash\n' > "$etc/passwd"
  printf 'root:x:0:\n' > "$etc/group"
  printf 'passwd: files\ngroup: files\nhosts: files dns\n' > "$etc/nsswitch.conf"
  printf '127.0.0.1 localhost agysb\n::1 localhost\n' > "$etc/hosts"
  printf 'nameserver 127.0.0.1\n' > "$etc/resolv.conf"
  cp -L /etc/os-release "$etc/os-release" 2>/dev/null
  local args=(--unshare-all --die-with-parent --new-session --hostname agysb --uid 0 --gid 0 --cap-add CAP_NET_BIND_SERVICE
    --ro-bind /usr /usr --ro-bind "$etc" /etc --dev /dev --proc /proc --tmpfs /tmp)
  for d in bin sbin lib lib64 lib32 libx32; do
    if [ -L "/$d" ]; then args+=(--symlink "$(readlink "/$d")" "/$d"); elif [ -d "/$d" ]; then args+=(--ro-bind "/$d" "/$d"); fi
  done
  args+=(--ro-bind "$HERE" "$HERE" --ro-bind "$(dirname "$AGY")" "$(dirname "$AGY")" --ro-bind "$SELF" "$SELF" --bind "$RUN" "$RUN")
  timeout -k 10 $((TIMEOUT + 90)) "$BWRAP" "${args[@]}" -- bash "${inner[@]}"
}

scrub_words="$REALHOST,$(awk '/^(search|domain)/{for(i=2;i<=NF;i++) printf "%s,", $i}' /etc/resolv.conf)$(awk '/^nameserver/{printf "%s,", $2}' /etc/resolv.conf)"
case $HOME in /home/*) scrub_words="$scrub_words,$HOME" ;; esac

last=""
for mode in $MODES; do
  RUN=$ROOT/runs/$(date -u +%Y%m%dT%H%M%SZ)-agy$AGYV-$SBX-$mode
  mkdir -p "$RUN/sbx/home" "$RUN/sbx/work" "$RUN/sbx/tmp"
  cat > "$RUN/meta.json" <<EOF
{"agy_version": "$AGYV", "agy_sha256": "$AGYSHA", "sandbox": "$SBX", "mode": "$mode", "tools": $TOOLS, "proxy": "${PROXY:-no}", "auto_update_check": "${UPDCHK:-disabled}", "model": "${MODEL:-agy default}", "started": "$(date -u +%Y-%m-%dT%H:%M:%SZ)"}
EOF
  echo "== agy $AGYV mode=$mode sandbox=$SBX run=$RUN"
  rm -f "$OUTSIDE/written-from-sandbox"
  # `agy update` refuses before any request when its directory is read-only (as the cache is under bwrap), so the
  # update mode runs a disposable writable copy and checks that copy afterwards.
  RAGY=$AGY
  if [ "$mode" = update ]; then mkdir -p "$RUN/agybin" && cp "$AGY" "$RUN/agybin/agy" && chmod 755 "$RUN/agybin/agy" && RAGY=$RUN/agybin/agy; fi
  inner=("$HERE/inner.sh" "$RUN" "$RAGY" "$SELF" "$TOOLS" "$mode" "$TIMEOUT" "$SBX" "$REALHOST" "$PROXY" "$MODEL" "$UPDCHK" "$OUTSIDE" "$HOME")
  if [ "$SBX" = bwrap ]; then
    run_bwrap
  else
    timeout -k 10 $((TIMEOUT + 90)) unshare --user --map-root-user --net --uts --pid --fork --kill-child -- bash "${inner[@]}"
  fi
  echo "inner rc=$?"
  if [ -e "$OUTSIDE/written-from-sandbox" ]; then echo "host_saw_sandbox_write=yes" >> "$RUN/fs-probe.txt"; else echo "host_saw_sandbox_write=no" >> "$RUN/fs-probe.txt"; fi
  rm -f "$OUTSIDE/written-from-sandbox"
  [ "$(sha256sum "$RAGY" | cut -d' ' -f1)" = "$AGYSHA" ] && echo "agy binary unchanged" > "$RUN/binary-check.txt" || echo "agy binary CHANGED" > "$RUN/binary-check.txt"
  [ "$RAGY" = "$AGY" ] || rm -rf "${RUN:?}/agybin"
  "$SELF" scrub --dir "$RUN" --words "$scrub_words"
  "$SELF" verdict --dir "$RUN" --tools "$TOOLS" --mode "$mode" | tail -n 200
  # what agy left in its throwaway HOME: a listing, plus the small files
  (cd "$RUN" && find sbx -type f -printf '%10s  %p\n' | sort -k2 > sbx-files.txt)
  (cd "$RUN" && find sbx -type f -size -1024k -print0 | tar --null -czf sbx-small.tgz -T - 2>/dev/null)
  if [ -n "$COPYTO" ]; then
    mkdir -p "$COPYTO/${RUN##*/}" && (cd "$RUN" && tar --exclude=./sbx --exclude=./etc -cf - .) | tar -xf - -C "$COPYTO/${RUN##*/}"
  fi
  last="$last$(tail -n 1 "$RUN/verdict.txt")"$'\n'
done
printf '%s' "$last"

#!/bin/bash
# Before / after screenshots of one web change (#23922): build each side, serve both against one mock hub, and run
# the same shoot script on each. Nothing of a machine's own is written here; the builds go under TMPDIR and the shots
# where you say (never inside the repository: CLAUDE.md, "Screenshots go in the PR, never in the repository").
#
#   web/e2e/capture/before-after.sh <before worktree> <after worktree> <shoot script> <out directory> [--skip-build]
#
# The shoot script is called as `node <script> <origin> <out directory> before|after`, once per side, with the mock
# hub's own switches passed through from this script's environment (MOCK_* and PERSONA_*):
#
#   MOCK_NOTIFICATIONS=1 web/e2e/capture/before-after.sh ../base ../work web/e2e/inbox-history-keys.mjs /tmp/shots
#
# It prints each build's first-screen weight, so a change's cost is in the same output as its look.
set -u
BEFORE_WT=$1; AFTER_WT=$2; SHOOT=$3; OUT=$4; SKIP=${5:-}
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)     # web/e2e/capture -> the repository root
WORK=${PERSONA_SHOTS_WORK:-${TMPDIR:-/tmp}/persona-web-shots}
mkdir -p "$WORK" "$OUT" || exit 1

free() { local p=$1; while lsof -nP -iTCP:$p -sTCP:LISTEN -t >/dev/null 2>&1; do p=$((p + 1)); done; echo $p; }

build() { # <worktree> <name>
  local wt=$1 name=$2
  local log="$WORK/$name.log"   # its own statement: one `local` expands every word before it assigns any
  ( cd "$wt/web" && ./node_modules/.bin/vite build --outDir "$WORK/$name" --emptyOutDir >"$log" 2>&1 )
  local rc=$?
  echo "$name build rc=$rc $(grep -o 'startup-preload: first screen.*' "$log" | head -1)"
  [ $rc -eq 0 ] || { echo "see $log"; return 1; }
}

if [ "$SKIP" != "--skip-build" ]; then
  build "$BEFORE_WT" before || exit 1
  build "$AFTER_WT" after || exit 1
fi

HUB=$(free 19740)
PORT=$HUB python3 "$ROOT/scripts/mock/mock_hub.py" >"$WORK/mock.log" 2>&1 &
MOCK_PID=$!
B=$(free $((HUB + 20)))
( cd "$ROOT/web" && PREVIEW_DIST="$WORK/before" PREVIEW_PORT=$B PERSONA_HUB_URL=http://127.0.0.1:$HUB exec ./node_modules/.bin/vite preview --config "$ROOT/web/e2e/capture/preview.config.mjs" >"$WORK/preview-before.log" 2>&1 ) &
BP=$!
sleep 1
A=$(free $((B + 1)))
( cd "$ROOT/web" && PREVIEW_DIST="$WORK/after" PREVIEW_PORT=$A PERSONA_HUB_URL=http://127.0.0.1:$HUB exec ./node_modules/.bin/vite preview --config "$ROOT/web/e2e/capture/preview.config.mjs" >"$WORK/preview-after.log" 2>&1 ) &
AP=$!
trap 'kill $MOCK_PID $BP $AP 2>/dev/null' EXIT

for _ in $(seq 1 90); do
  curl -sf "http://127.0.0.1:$HUB/api/v1/health" >/dev/null 2>&1 &&
    curl -sf "http://127.0.0.1:$B/" >/dev/null 2>&1 &&
    curl -sf "http://127.0.0.1:$A/" >/dev/null 2>&1 && break
  sleep 1
done
# Another lane's server can answer on a port this one asked for: each listener must be the process just started.
o1=$(lsof -nP -iTCP:$HUB -sTCP:LISTEN -t 2>/dev/null | head -1)
o2=$(lsof -nP -iTCP:$B -sTCP:LISTEN -t 2>/dev/null | head -1)
o3=$(lsof -nP -iTCP:$A -sTCP:LISTEN -t 2>/dev/null | head -1)
if [ "$o1" != "$MOCK_PID" ] || [ "$o2" != "$BP" ] || [ "$o3" != "$AP" ]; then
  echo "SHOTS: FAIL, a server on these ports is not ours (hub $o1/$MOCK_PID, before $o2/$BP, after $o3/$AP)"
  exit 1
fi

fail=0
node "$ROOT/$SHOOT" "http://127.0.0.1:$B" "$OUT" before || fail=1
node "$ROOT/$SHOOT" "http://127.0.0.1:$A" "$OUT" after || fail=1
echo "shots in $OUT"
[ $fail -eq 0 ] && echo "SHOTS: OK" || { echo "SHOTS: FAIL"; exit 1; }

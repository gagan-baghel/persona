#!/usr/bin/env bash
# Local dual-track verification runner (foundation PR 0 of tracking issue #40625,
# historical origin #39657). See docs/operations/dual-track-verification.md.
#
# Runs existing local tools and repository scripts only. It adds no hosted CI,
# never edits .github/workflows/*, never raises a baseline and never modifies
# tracked files. By default every result is attributed to the exact
# `git rev-parse HEAD` of a clean checkout (target `exact-pr-head`). A dirty
# worktree is refused for that target; pass --target working-tree to verify a
# dirty tree, which records a deterministic tree digest and never labels the
# run exact-pr-head. A pass on the temporary pre-merge tree of
# scripts/ci/merge_verify.py or on merged main is a different target and is
# never recorded here.
#
# Note: scripts/ci/merge_verify.py skips a change with no Go candidate and no
# web/ non-Markdown file, so pure Rust changes under native/app-core must be
# checked explicitly with --rust on the exact head.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

usage() {
  cat <<'EOF'
Usage: bash scripts/ci/verify_dual_track.sh [--target <exact-pr-head|working-tree>] <option>...

Local dual-track verification runner for Persona's Core (Track A) and UX
(Track B) verification lanes. Every result is attributed to the
`git rev-parse HEAD` of this checkout, the selected target and (for
working-tree runs) a deterministic tree digest. No hosted GitHub Actions
workflow is added or modified.

Targets:
  exact-pr-head        (default) Verify the exact committed PR HEAD. Requires a
                       clean worktree: staged, unstaged or untracked changes
                       (git status --porcelain) fail closed with exit 1. Commit
                       or stash them, or pass --target working-tree.
  working-tree         Allow a dirty worktree. Records target=working-tree and
                       a deterministic tree digest over HEAD, git status
                       --porcelain, staged and working-tree diffs and the
                       SHA-256 of every untracked file; fails if that digest
                       changes mid-run. Never labeled exact-pr-head.

Options:
  -h, --help           Show this help and exit.
  --docs               Documentation and review-invariant checks:
                       scripts/test/test_doc_paths.py, test_doc_sections.py,
                       test_doc_wire.py, test_doc_go_paths.py and
                       scripts/hooks/sync_review_ux.py --check.
  --go-rapid           Go rapid property tests (`^TestRapid`) in
                       server/internal/assistant/task/permconfirm,
                       server/internal/assistant/rolepipeline,
                       server/internal/extmgr and server/internal/sessionlist.
  --go-bench           Fast Go hot-path benchmark smoke run (`-benchtime=1x`
                       unless BENCHTIME is set) for the benchmarks in
                       server/internal/assistant/task/permconfirm,
                       server/internal/assistant/rolepipeline,
                       server/internal/extmgr and server/internal/sessionlist.
  --rust               Shared Rust core checks: cargo test for the existing
                       persona-core property/fixture targets under
                       native/app-core. The full Rust core lane is
                       scripts/ci/core.sh. merge_verify.py skips pure Rust
                       changes, so run this on the exact head.
  --web-vitals         Web telemetry and startup budget tests
                       (web/src/lib/web-telemetry.test.ts and
                       web/src/startup-preload.test.ts) with the local vitest.
  --formal-existing    Existing formal lanes, unchanged:
                       scripts/ci/upgrade_formal.sh (UnifiedCutover TLA+ and
                       trace refinement), the AGY turnfsm edge drift check,
                       Go TestTraceExport trace validation and TLC normal /
                       crash / deadlock runs, and apple/verify/composer-hold/run.sh.
                       Needs Java, Go and the TLA+ tools jars; a missing tool
                       is a failure, never a pass.
  --formal-permconfirm Local opt-in permconfirm U1 TLA+ model, anti-vacuity
                       gates, mutant matrix and Go JSONL trace refinement
                       (scripts/ci/verify_formal_permconfirm.sh). Needs Java and
                       a pinned tla2tools.jar (TLA2TOOLS_JAR). The lane is
                       local-only and never edits .github/workflows/*.
  --all-fast           --docs, --go-rapid and --web-vitals (the fast local set).
  --changed            Select lanes from paths changed vs BASE_REF (default
                       origin/main) plus staged, unstaged and untracked working
                       tree changes; explicit lane options are also run. Fails
                       closed (exit 1) when BASE_REF cannot be resolved instead
                       of degrading to working-tree files only. Mirrors all
                       .github/workflows/upgrade-formal.yml path triggers to
                       formal-existing and selects formal-permconfirm for
                       spec/formal/permconfirm/** and
                       server/internal/assistant/task/permconfirm/**.

Environment:
  BENCHTIME   benchtime for --go-bench (default 1x)
  BASE_REF    base ref for --changed (default origin/main); a ref that does not
              resolve fails --changed
  TLA_JAR / TLA2TOOLS_JAR   tla2tools.jar for the AGY turnfsm TLC runs and
              --formal-permconfirm
  SKIP_MUTANTS=1   skip the ~1-minute mutant matrix in --formal-permconfirm
  TLA2TOOLS   tla2tools 1.7.4 jar used by apple/verify/composer-hold/run.sh

Examples:
  bash scripts/ci/verify_dual_track.sh --help
  bash scripts/ci/verify_dual_track.sh --docs
  bash scripts/ci/verify_dual_track.sh --all-fast
  bash scripts/ci/verify_dual_track.sh --rust --go-bench
  bash scripts/ci/verify_dual_track.sh --changed
  bash scripts/ci/verify_dual_track.sh --target working-tree --changed
  bash scripts/ci/verify_dual_track.sh --formal-permconfirm

Exit codes: 0 every selected lane passed and the tree stayed stable; 1 a lane
failed, the worktree was dirty for target exact-pr-head, BASE_REF could not be
resolved for --changed, or the tree changed during the run; 2 invalid arguments.
EOF
}

LANES=()
RESULTS=()
TEMP_DIRS=()
select_changed=0
TARGET="exact-pr-head"

register_temp_dir() {
  TEMP_DIRS+=("$1")
}

cleanup_temp_dirs() {
  local d
  for d in ${TEMP_DIRS[@]+"${TEMP_DIRS[@]}"}; do
    if [ -n "$d" ] && [ -d "$d" ]; then
      rm -rf "$d"
    fi
  done
  TEMP_DIRS=()
}

trap cleanup_temp_dirs EXIT
trap 'cleanup_temp_dirs; exit 130' INT
trap 'cleanup_temp_dirs; exit 143' TERM

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

sha256_stdin() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum | awk '{print $1}'
  else
    shasum -a 256 | awk '{print $1}'
  fi
}

status_porcelain_z() {
  git -C "$ROOT" -c core.quotePath=false status --porcelain=v1 -z --untracked-files=all
}

# Fail closed for target exact-pr-head when anything is staged, unstaged or
# untracked. The -z status keeps paths raw and unambiguous.
require_clean_exact_pr_head() {
  local stage="$1" count
  if ! count="$(status_porcelain_z | wc -c | tr -d '[:space:]')"; then
    echo "verify_dual_track: git status failed while checking target=exact-pr-head ($stage)" >&2
    return 1
  fi
  if [ "$count" != "0" ]; then
    echo "verify_dual_track: refusing target=exact-pr-head ($stage): the worktree has staged, unstaged or untracked changes:" >&2
    status_porcelain_z | tr '\0' '\n' >&2 || true
    echo "verify_dual_track: exact-PR-HEAD verification cannot certify a dirty tree; commit or stash these changes, or pass --target working-tree to record a dirty working-tree run with its own tree digest." >&2
    return 1
  fi
  return 0
}

# Deterministic identity of the checkout tree: HEAD, NUL-delimited porcelain
# status, the staged diff against HEAD and the working-tree diffs (all binary
# safe, so an MM index blob cannot collide with another staged state), and the
# SHA-256 of every untracked file, symlink target, space or non-ASCII path.
# Identical trees yield the same digest even when dirty, and an edit to an
# already-dirty or untracked file changes it.
tree_digest() {
  local head_sha="$1" f h
  {
    printf 'head=%s\n' "$head_sha"
    status_porcelain_z
    git -C "$ROOT" --no-pager diff --no-color --no-ext-diff --binary --cached HEAD --
    git -C "$ROOT" --no-pager diff --no-color --no-ext-diff --binary HEAD --
    git -C "$ROOT" --no-pager diff --no-color --no-ext-diff --binary --
    git -C "$ROOT" -c core.quotePath=false ls-files -z --others --exclude-standard | while IFS= read -r -d '' f; do
      [ -n "$f" ] || continue
      if [ -L "$ROOT/$f" ]; then
        printf 'untracked-symlink %s -> %s\n' "$f" "$(readlink "$ROOT/$f" 2>/dev/null || true)"
      elif [ -f "$ROOT/$f" ]; then
        h="$(sha256_file "$ROOT/$f" 2>/dev/null || printf 'unreadable')"
        printf 'untracked %s %s\n' "$f" "$h"
      else
        printf 'untracked-special %s\n' "$f"
      fi
    done
  } | sha256_stdin
}

add_lane() {
  local lane="$1" existing
  if [ "${#LANES[@]}" -gt 0 ]; then
    for existing in "${LANES[@]}"; do
      if [ "$existing" = "$lane" ]; then
        return 0
      fi
    done
  fi
  LANES+=("$lane")
}

lane_docs() {
  python3 scripts/test/test_doc_paths.py || return 1
  python3 scripts/test/test_doc_sections.py || return 1
  python3 scripts/test/test_doc_wire.py || return 1
  python3 scripts/test/test_doc_go_paths.py || return 1
  python3 scripts/hooks/sync_review_ux.py --check || return 1
}

lane_go_rapid() {
  echo "note: running ^TestRapid property tests in permconfirm, rolepipeline, extmgr and sessionlist (tracking issue item A1)."
  go -C server test -count=1 -run '^TestRapid' -timeout 10m \
    ./internal/assistant/task/permconfirm \
    ./internal/assistant/rolepipeline \
    ./internal/extmgr \
    ./internal/sessionlist || return 1
}

lane_go_bench() {
  local benchtime="${BENCHTIME:-1x}"
  echo "note: permconfirm, rolepipeline, extmgr and sessionlist hot-path benchmarks (tracking issue item A3); using -benchtime=$benchtime."
  go -C server test -run '^$' \
    -bench '^Benchmark(ExactLookup|WarmQuery|WarmCounts|WarmDelta|HotPathScalePlaceCounts|MarketChannels|RedactSecrets|StatsLog|StorageCallRead|PagePrepareSamePage|PagePrepareRedraw|EvaluateResolvedPermission|ValidateTaskPermissionStart|Revision|CheckConfirmedReview|FindContinuationDecision|Normalize|Decide|Summary|MergeVerifyRework|StageMessage|APIRoute|AgentFilters|EventSubscribers|OfferedTools|ExtensionAssistantTool)$' \
    -benchmem -benchtime="$benchtime" -timeout 20m \
    ./internal/assistant/task/permconfirm \
    ./internal/assistant/rolepipeline \
    ./internal/extmgr \
    ./internal/sessionlist || return 1
}

lane_rust() {
  cargo test --locked --manifest-path native/app-core/Cargo.toml -p persona-core \
    --test wire_snapshot_properties \
    --test sync_driver \
    --test continuity_fixtures \
    --test stream_chunks_projection \
    --test transport_envelope_production \
    --test transport_fixtures || return 1
}

lane_web_vitals() {
  local vitest="$ROOT/web/node_modules/.bin/vitest"
  if [ ! -x "$vitest" ]; then
    echo "verify_dual_track: missing $vitest; install web dependencies first (npm ci in web/)" >&2
    return 1
  fi
  (cd "$ROOT/web" && ./node_modules/.bin/vitest run src/lib/web-telemetry.test.ts src/startup-preload.test.ts) || return 1
}

lane_formal_existing() {
  echo "== UnifiedCutover TLA+ and Go trace refinement (scripts/ci/upgrade_formal.sh)"
  bash scripts/ci/upgrade_formal.sh || return 1

  echo "== AGY turnfsm edge drift check and Go trace export validation"
  python3 -I -B scripts/ci/agy_trace_check.py edges || return 1
  local trace_dir trace_file
  if ! trace_dir="$(mktemp -d "${TMPDIR:-/tmp}/agy-trace.XXXXXX")"; then
    echo "verify_dual_track: could not create a temporary directory for the AGY turnfsm trace" >&2
    return 1
  fi
  register_temp_dir "$trace_dir"
  trace_file="$trace_dir/trace.jsonl"
  if ! AGY_TRACE_OUT="$trace_file" go -C server test -count=1 -run '^TestTraceExport$' ./internal/node/agentexec/agy/turnfsm/; then
    rm -rf "$trace_dir"
    return 1
  fi
  if [ ! -s "$trace_file" ]; then
    rm -rf "$trace_dir"
    echo "verify_dual_track: AGY turnfsm trace export produced no events" >&2
    return 1
  fi
  if ! python3 -I -B scripts/ci/agy_trace_check.py trace "$trace_file"; then
    rm -rf "$trace_dir"
    return 1
  fi
  rm -rf "$trace_dir"

  echo "== AGY turnfsm TLC runs (normal, crash, deadlock)"
  local jar="${TLA_JAR:-${TLA2TOOLS_JAR:-}}"
  if [ -z "$jar" ]; then
    for candidate in "$ROOT/server/internal/upgrade/spec/build/tla2tools.jar" "/tmp/tla-tools/tla2tools.jar" "$HOME/.cache/tla2tools/1.8.0/tla2tools.jar"; do
      if [ -f "$candidate" ]; then
        jar="$candidate"
        break
      fi
    done
  fi
  if [ -z "$jar" ] || [ ! -f "$jar" ]; then
    echo "verify_dual_track: no tla2tools.jar for AGY turnfsm; set TLA_JAR or let scripts/ci/upgrade_formal.sh fetch the pinned jar" >&2
    return 1
  fi
  case "$jar" in
    /*) ;;
    *) jar="$ROOT/$jar" ;;
  esac
  local meta cfg out
  if ! meta="$(mktemp -d "${TMPDIR:-/tmp}/tla-turnfsm.XXXXXX")"; then
    echo "verify_dual_track: could not create a temporary directory for AGY turnfsm TLC runs" >&2
    return 1
  fi
  register_temp_dir "$meta"
  for cfg in normal crash deadlock; do
    if ! out="$(cd "$ROOT/server/internal/node/agentexec/agy/turnfsm/tla" && java -XX:+UseParallelGC -cp "$jar" tlc2.TLC -workers 1 -metadir "$meta/$cfg" -config "cfg/$cfg.cfg" AgyTurnRecon.tla 2>&1)"; then
      printf '%s\n' "$out" >&2
      rm -rf "$meta"
      echo "verify_dual_track: AGY turnfsm TLC cfg/$cfg.cfg failed" >&2
      return 1
    fi
    if ! printf '%s\n' "$out" | grep -q 'Model checking completed. No error has been found'; then
      printf '%s\n' "$out" >&2
      rm -rf "$meta"
      echo "verify_dual_track: AGY turnfsm TLC cfg/$cfg.cfg did not report a clean pass" >&2
      return 1
    fi
    echo "AGY turnfsm cfg/$cfg.cfg: PASS"
  done
  rm -rf "$meta"

  echo "== Composer hold TLA+ model (apple/verify/composer-hold/run.sh)"
  bash apple/verify/composer-hold/run.sh || return 1
}

lane_formal_permconfirm() {
  echo "== permconfirm U1 TLA+ and Go trace refinement (scripts/ci/verify_formal_permconfirm.sh)"
  bash scripts/ci/verify_formal_permconfirm.sh || return 1
}

select_changed_path() {
  local p="$1"
  [ -n "$p" ] || return 0
  case "$p" in
    docs/*|scripts/hooks/sync_review_ux.py|scripts/test/test_doc_*.py|scripts/ci/verify_dual_track.sh)
      add_lane docs
      ;;
    spec/formal/permconfirm/*|scripts/ci/verify_formal_permconfirm.sh)
      add_lane formal-permconfirm
      ;;
    server/internal/assistant/task/permconfirm/*)
      add_lane go-rapid
      add_lane go-bench
      add_lane formal-permconfirm
      ;;
    server/internal/assistant/rolepipeline/*|server/internal/extmgr/*|server/internal/sessionlist/*)
      add_lane go-rapid
      add_lane go-bench
      ;;
    native/app-core/*)
      add_lane rust
      ;;
    web/*)
      add_lane web-vitals
      ;;
    server/internal/upgrade/*|server/internal/update/*|server/internal/hub/selfupdate*.go|server/internal/hubcli/*|server/internal/managerupdate/*|server/go.mod|server/go.sum|scripts/ci/upgrade_formal.sh|server/internal/node/agentexec/agy/turnfsm/*|server/internal/node/agy*.go|server/internal/node/steerrest/agy_stop*.go|integrations/antigravity/src/turn-*.ts|integrations/antigravity/src/work-progress.ts|*.tla|apple/verify/composer-hold/*|scripts/ci/agy_trace_check.py|scripts/ci/agy_trace_gate.sh|.github/workflows/upgrade-formal.yml)
      add_lane formal-existing
      ;;
    spec/fixtures/*)
      add_lane go-rapid
      add_lane rust
      add_lane web-vitals
      ;;
    schema/*)
      add_lane go-rapid
      add_lane web-vitals
      ;;
  esac
}

select_changed_lanes() {
  local base="${BASE_REF:-origin/main}" p
  if ! git -C "$ROOT" rev-parse --verify --quiet "$base^{commit}" >/dev/null; then
    echo "verify_dual_track: cannot resolve BASE_REF '$base' for --changed." >&2
    echo "verify_dual_track: set BASE_REF=<ref> to a resolvable commit or ref (for example BASE_REF=origin/main after fetching, or BASE_REF=<base-sha>) and retry; refusing to degrade to uncommitted working-tree files only." >&2
    return 1
  fi
  while IFS= read -r -d '' p; do
    select_changed_path "$p"
  done < <(git -C "$ROOT" -c core.quotePath=false diff --name-only -z "$base"...HEAD)
  while IFS= read -r -d '' p; do
    select_changed_path "$p"
  done < <(git -C "$ROOT" -c core.quotePath=false diff --cached --name-only -z)
  while IFS= read -r -d '' p; do
    select_changed_path "$p"
  done < <(git -C "$ROOT" -c core.quotePath=false diff --name-only -z)
  while IFS= read -r -d '' p; do
    select_changed_path "$p"
  done < <(git -C "$ROOT" -c core.quotePath=false ls-files -z --others --exclude-standard)
}

run_lane() {
  local lane="$1" identity="$2" status
  echo
  echo "--- lane: $lane $identity"
  if "lane_${lane//-/_}"; then
    status=PASS
  else
    status=FAIL
  fi
  RESULTS+=("$lane=$status")
  echo "LANE $lane $identity status=$status"
}

while [ $# -gt 0 ]; do
  case "$1" in
    -h|--help)
      usage
      exit 0
      ;;
    --target)
      if [ $# -lt 2 ]; then
        echo "verify_dual_track: --target requires exact-pr-head or working-tree" >&2
        usage >&2
        exit 2
      fi
      TARGET="$2"
      shift
      ;;
    --target=*)
      TARGET="${1#--target=}"
      ;;
    --docs)
      add_lane docs
      ;;
    --go-rapid)
      add_lane go-rapid
      ;;
    --go-bench)
      add_lane go-bench
      ;;
    --rust)
      add_lane rust
      ;;
    --web-vitals)
      add_lane web-vitals
      ;;
    --formal-existing)
      add_lane formal-existing
      ;;
    --formal-permconfirm)
      add_lane formal-permconfirm
      ;;
    --all-fast)
      add_lane docs
      add_lane go-rapid
      add_lane web-vitals
      ;;
    --changed)
      select_changed=1
      ;;
    *)
      echo "verify_dual_track: unknown option: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
  shift
done

case "$TARGET" in
  exact-pr-head|working-tree) ;;
  *)
    echo "verify_dual_track: invalid --target: $TARGET (expected exact-pr-head or working-tree)" >&2
    usage >&2
    exit 2
    ;;
esac

if [ "$TARGET" = "exact-pr-head" ]; then
  if ! require_clean_exact_pr_head "before lane selection"; then
    exit 1
  fi
fi

if [ "$select_changed" -eq 1 ]; then
  select_changed_lanes
fi

if [ "${#LANES[@]}" -eq 0 ]; then
  echo "verify_dual_track: no lanes selected (use --help)" >&2
  exit 2
fi

exact_head="$(git -C "$ROOT" rev-parse HEAD)"
branch="$(git -C "$ROOT" branch --show-current || true)"
[ -n "$branch" ] || branch="detached"
before_digest="$(tree_digest "$exact_head")"
if [ "$TARGET" = "exact-pr-head" ]; then
  if ! require_clean_exact_pr_head "after digest snapshot"; then
    exit 1
  fi
fi

if [ "$TARGET" = "working-tree" ]; then
  identity="target=working-tree sha=$exact_head tree=$before_digest"
  echo "verify_dual_track: $identity branch=$branch root=$ROOT"
  echo "verify_dual_track: working-tree digest=$before_digest covers HEAD, git status --porcelain, staged and working-tree diffs and untracked file SHA-256 hashes"
else
  identity="target=exact-pr-head sha=$exact_head"
  echo "verify_dual_track: $identity branch=$branch root=$ROOT"
fi
echo "verify_dual_track: lanes=${LANES[*]}"
echo "verify_dual_track: zero hosted CI; this runner does not modify any .github/workflows file"

for lane in "${LANES[@]}"; do
  run_lane "$lane" "$identity"
done

after_digest="$(tree_digest "$exact_head")"
tree_status=PASS
if [ "$TARGET" = "exact-pr-head" ]; then
  if ! require_clean_exact_pr_head "after lanes"; then
    tree_status=FAIL
  fi
fi
if [ "$after_digest" != "$before_digest" ]; then
  tree_status=FAIL
  echo "verify_dual_track: working tree changed during verification (digest $before_digest -> $after_digest):" >&2
  status_porcelain_z | tr '\0' '\n' >&2 || true
  echo "verify_dual_track: edits to an already-dirty file, staged blob changes and new or removed untracked files all change the digest; re-run once the tree is stable." >&2
fi

failed=0
echo
echo "== summary ($identity)"
for entry in "${RESULTS[@]}"; do
  name="${entry%%=*}"
  status="${entry##*=}"
  echo "SUMMARY lane=$name $identity status=$status"
  if [ "$status" != "PASS" ]; then
    failed=1
  fi
done
echo "SUMMARY lane=tree-integrity $identity status=$tree_status"
if [ "$tree_status" != "PASS" ]; then
  failed=1
fi
if [ "$failed" -eq 0 ]; then
  echo "RESULT: PASS (${#RESULTS[@]} lane(s), $identity)"
  exit 0
fi
echo "RESULT: FAIL ($identity)"
exit 1

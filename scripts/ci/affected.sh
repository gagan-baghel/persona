#!/bin/bash
# affected.sh — a PR's gate: only the checks its change affects (scripts/ci/affected.py; docs/operations/testing.md,
# "Affected checks"). The full lanes (scripts/ci/full.sh) stay for main after a merge and the nightly run.
#
#   bash scripts/ci/affected.sh                        # against origin/main's merge base
#   CI_AFFECTED_BASE=<ref> bash scripts/ci/affected.sh # against another ref's
#
# The Go packages the change reaches run against a disposable Postgres, as a server shard does, with the repo-wide
# guard tests; their go vet for Linux and Windows and check-fast's plan for everything else in the same diff run
# beside them. A change to what selects or runs the checks runs full.sh instead.
set -euo pipefail
source "$(dirname "$0")/common.sh"
GOFLAGS=$(sh scripts/test/go_trimpath.sh)
export GOFLAGS
# The affected Go tests build their test binaries without DWARF debug information (#26136): TEST_GOFLAGS, not exported,
# so run_full's full.sh and the vet and check-fast beside the tests keep GOFLAGS.
# docs/operations/testing.md, "Test binaries without debug information".
TEST_GOFLAGS=$(sh scripts/test/go_trimpath.sh --test)
base="${CI_AFFECTED_BASE:-origin/main}"
work="$(mktemp -d "${TMPDIR:-/tmp}/persona-affected.XXXXXX")"
container="persona-ci-db-$(basename "$work" | tr '[:upper:]' '[:lower:]' | tr -c 'a-z0-9\n' '-')"
cleanup() {
  docker rm -fv "$container" >/dev/null 2>&1 || true
  rm -rf "${work:?}"
}
trap cleanup EXIT

# Planning uncertainty must narrow nothing: a failed plan, a malformed plan or check-fast's own planning exit (2)
# runs the full lanes instead of continuing with a partial package set. full.sh keeps the complete server-build,
# shards and scripts coverage; the gate's privacy and repository-guard requirements are unchanged.
run_full() {
  echo "affected: $1; running the full lanes so no affected check is skipped" >&2
  trap - EXIT
  cleanup
  exec bash scripts/ci/full.sh
}

if ! ci_run 'Affected plan' 300 python3 scripts/ci/affected.py plan --base "$base"; then
  run_full "the first path plan failed"
fi
if ! python3 scripts/ci/affected.py plan --base "$base" --json > "$work/plan.json"; then
  run_full "the JSON path plan failed"
fi
if ! python3 -c 'import json,sys; p=json.load(open(sys.argv[1])); print(int(p["full"]), int(not p["changed"]), int(bool(p["go_guards"])))' \
    "$work/plan.json" > "$work/state.txt"; then
  run_full "the plan state cannot be read"
fi
read -r full nothing need_guards < "$work/state.txt"
if [ "$full" = 1 ]; then
  run_full "the change cannot be safely narrowed"
elif [ "$full" != 0 ]; then
  run_full "the plan's full flag is invalid"
fi
if [ "$nothing" = 1 ]; then exit 0; fi
if [ "$nothing" != 0 ]; then
  run_full "the plan's empty-change state is invalid"
fi
if ! python3 -c 'import json,sys; sys.stdout.write("".join(p + "\n" for p in json.load(open(sys.argv[1]))["go_packages"]))' \
    "$work/plan.json" > "$work/packages.txt"; then
  run_full "the Go package list cannot be read"
fi
guards=()
if [ "$need_guards" = 1 ]; then
  guards=(--guards)
elif [ "$need_guards" != 0 ]; then
  run_full "the plan's guard state is invalid"
fi
if ! python3 -c 'import json,sys; b=json.load(open(sys.argv[1]))["budgets"]; print(int(b["test_seconds"]), int(b["vet_seconds"]), int(b["vet_workers"]))' \
    "$work/plan.json" > "$work/budgets.txt"; then
  run_full "the outer budget policy is missing from the plan"
fi
read -r test_budget vet_budget vet_workers < "$work/budgets.txt"
for value in "$test_budget" "$vet_budget" "$vet_workers"; do
  case "$value" in ''|*[!0-9]*) run_full "the outer budget values are invalid" ;; esac
done

# check-fast's part runs beside the Go tests; its output follows theirs. Its own heavy-build slots are for parallel
# worktrees on one person's machine: the gate already gives this run its own cores.
PERSONA_HEAVY_SLOTS=0 bash scripts/test/check-fast.sh --base "$base" --no-server-go > "$work/check-fast.log" 2>&1 &
fast_pid=$!

# go vet for Linux and Windows runs beside the tests (it is CPU while they mostly wait); its output follows theirs.
# For a heavy run the plan also caps vet's own package parallelism, so its dependency compilers do not pile on top of
# the shard's warm/listing compiles. A small closure keeps Go's default and is not serialized.
vet_pid=
if [ -s "$work/packages.txt" ]; then
  export AFFECTED_VET_WORKERS="$vet_workers"
  # shellcheck disable=SC2016  # $1 is bash -c's own argument
  (
    set -e
    ci_run 'Go vet (affected packages, Linux)' "$vet_budget" bash -c \
      'cd server || exit; p=(); if [ "${AFFECTED_VET_WORKERS:-0}" -gt 0 ]; then p=(-p "$AFFECTED_VET_WORKERS"); fi; xargs go vet -ldflags= ${p[@]+"${p[@]}"} < "$1"' \
      _ "$work/packages.txt"
    # The packages that build for Windows (go list leaves out one whose files all carry other build constraints).
    (cd server && GOOS=windows GOARCH=amd64 xargs go list -e -f '{{if and (not .Error) .GoFiles}}{{.ImportPath}}{{end}}' \
      < "$work/packages.txt" > "$work/windows.txt")
    if [ -s "$work/windows.txt" ]; then
      ci_run 'Go vet (affected packages, Windows)' "$vet_budget" bash -c \
        'cd server || exit; p=(); if [ "${AFFECTED_VET_WORKERS:-0}" -gt 0 ]; then p=(-p "$AFFECTED_VET_WORKERS"); fi; GOOS=windows GOARCH=amd64 xargs go vet -ldflags= ${p[@]+"${p[@]}"} < "$1"' \
        _ "$work/windows.txt"
    fi
  ) > "$work/vet.log" 2>&1 &
  vet_pid=$!
fi

server_rc=0
if [ -s "$work/packages.txt" ] || [ "$need_guards" = 1 ]; then
  (
    set -e
    ci_run 'Postgres 18 fixture' 180 docker run --detach --name "$container" \
      -e POSTGRES_USER=persona -e POSTGRES_PASSWORD=ci-only -e POSTGRES_DB=persona_test \
      -p 127.0.0.1::5432 postgres:18-alpine \
      -c max_connections=500 -c fsync=off -c synchronous_commit=off -c full_page_writes=off
    ci_run 'Postgres readiness' 90 python3 scripts/ci/postgres.py "$container" "$work/database.json"
    # 'Go vet (affected packages, Linux)' above vets the same packages.txt, test files included, for this GOOS with no
    # build tag, and its failure fails this script (vet_rc). So their go test skips its own vet: --vetted passes
    # -vet=off (PERSONA_GO_TEST_VET=1 keeps it). The guard packages outside packages.txt keep go test's vet.
    # docs/operations/testing.md, "Test steps without go test's vet".
    GOFLAGS="$TEST_GOFLAGS" ci_run 'Affected Go tests with Postgres' "$test_budget" python3 scripts/ci/server-shards.py affected \
      --packages-file "$work/packages.txt" --vetted ${guards[@]+"${guards[@]}"} --database-file "$work/database.json"
  ) || server_rc=$?
fi

vet_rc=0
if [ -n "$vet_pid" ]; then
  wait "$vet_pid" || vet_rc=$?
  cat "$work/vet.log"
fi

fast_rc=0
wait "$fast_pid" || fast_rc=$?
echo "::group::check-fast --no-server-go (exit $fast_rc)"
cat "$work/check-fast.log"
echo "::endgroup::"
if [ "$fast_rc" -eq 0 ]; then echo "PASS check-fast --no-server-go"; else echo "FAIL check-fast --no-server-go (exit $fast_rc)"; fi
# Exit 2 is check-fast's "no plan made" status (usage/base errors included), not a check failure. Re-run everything
# rather than reporting a narrow green/partial result; ordinary check failures keep their own exit code below.
if [ "$fast_rc" -eq 2 ]; then
  run_full "check-fast could not plan the change (exit 2)"
fi
if [ "$server_rc" -ne 0 ]; then exit "$server_rc"; fi
if [ "$vet_rc" -ne 0 ]; then exit "$vet_rc"; fi
exit "$fast_rc"

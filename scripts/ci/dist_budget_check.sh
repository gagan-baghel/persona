#!/usr/bin/env bash
# Run the release-only TestDistBudget gate with the exact command the release
# orchestrator uses before dispatching a beta/stable column. Keeping this in one
# entrypoint means the PR-time gate (.github/workflows/budget-check.yml) and the
# release preflight cannot drift: a packed integrations/ growth that exceeds the
# measured `const budget` fails here with the generated-vs-budget numbers.
#
# The test carries the `releasecheck` build tag on purpose: it measures every
# file Generate writes from integrations/ and is not part of `go test ./...`.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT/server"

# server/go.mod pins go 1.27.1; let the toolchain selector fetch it when the
# installed Go is older (same convention as the release preflight).
export GOTOOLCHAIN="${GOTOOLCHAIN:-auto}"

exec go test -tags releasecheck -count=1 -run '^TestDistBudget$' -v ./internal/runtimepkg

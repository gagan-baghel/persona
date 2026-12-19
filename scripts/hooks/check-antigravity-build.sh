#!/bin/bash
# Check that integrations/antigravity TypeScript sources and compiled lib/*.js committed at <commit> match
# .build-manifest.json and regenerate byte-for-byte with node scripts/build.mjs --check.
# pre-push runs this when pushed commits touch integrations/antigravity TypeScript sources, outputs, or build config.
set -eu
commit="${1:?usage: check-antigravity-build.sh <commit> [base]}"
base="${2:-}"
root="$(cd "$(dirname "$0")/../.." && pwd)"

python3 -B "$root/scripts/hooks/check_antigravity_manifest.py" --root "$root" --commit "$commit"
git -C "$root" cat-file -e "$commit:integrations/antigravity/.build-manifest.json" 2>/dev/null || exit 0

if [ -n "$base" ] && git -C "$root" cat-file -e "$base^{commit}" 2>/dev/null; then
  diff_action="$(python3 -B "$root/scripts/hooks/check_antigravity_manifest.py" --root "$root" --check-diff-requires-build "$base" "$commit" 2>/dev/null || echo "check")"
  if [ "$diff_action" = "skip" ]; then
    exit 0
  fi
fi

install_hint() {
  echo "  Install antigravity build dependencies and regenerate compiled outputs:" >&2
  echo "    cd integrations/antigravity && npm ci --registry=https://registry.npmjs.org/ --no-audit --no-fund && npm run build" >&2
}

if ! command -v node >/dev/null 2>&1; then
  echo "pre-push: these commits change integrations/antigravity TypeScript sources or build outputs, and node is missing." >&2
  install_hint
  exit 1
fi

nm="${PERSONA_ANTIGRAVITY_NODE_MODULES:-$root/integrations/antigravity/node_modules}"
if [ ! -f "$nm/typescript/bin/tsc" ] || [ ! -d "$nm/esbuild" ]; then
  echo "pre-push: these commits change integrations/antigravity TypeScript sources or build outputs, and dependencies are not installed in integrations/antigravity/node_modules." >&2
  install_hint
  exit 1
fi
nm="$(cd "$nm" && pwd -P)"

check_pinned_version() {
  local pkg_name="$1"
  local pkg_json="$2"
  local pinned installed
  pinned="$(git -C "$root" show "$commit:integrations/antigravity/package.json" 2>/dev/null | python3 -c '
import json, sys
try:
    pkg = json.load(sys.stdin)
    print(pkg.get("devDependencies", {}).get(sys.argv[1], ""))
except Exception:
    pass
' "$pkg_name")"
  installed="$(python3 -c '
import json, sys
try:
    pkg = json.load(open(sys.argv[1], encoding="utf-8"))
    print(pkg.get("version", ""))
except Exception:
    pass
' "$pkg_json")"
  if [ -n "$pinned" ] && [ -n "$installed" ] && [ "$pinned" != "$installed" ]; then
    echo "pre-push: integrations/antigravity/node_modules has $pkg_name $installed, expected $pinned." >&2
    install_hint
    exit 1
  fi
}

check_pinned_version "esbuild" "$nm/esbuild/package.json"
check_pinned_version "typescript" "$nm/typescript/package.json"

tmp="$(mktemp -d)"
trap 'rm -rf "${tmp:?}"' EXIT
archive_paths=(integrations/antigravity)
if git -C "$root" cat-file -e "$commit:integrations/runtime-sdk/package.json" 2>/dev/null; then
  archive_paths+=(integrations/runtime-sdk)
fi
if ! git -C "$root" archive --format=tar "$commit" "${archive_paths[@]}" | tar -x -C "$tmp"; then
  echo "pre-push: cannot extract integrations/antigravity sources from $commit" >&2
  exit 1
fi
rm -rf "$tmp/integrations/antigravity/node_modules"
ln -s "$nm" "$tmp/integrations/antigravity/node_modules"
(cd "$tmp/integrations/antigravity" && node scripts/build.mjs --check)

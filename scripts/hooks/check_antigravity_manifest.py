#!/usr/bin/env python3
"""Verify that Antigravity sources and compiled lib/*.js match .build-manifest.json."""
from __future__ import annotations

import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys

PKG_PREFIX = "integrations/antigravity/"
MANIFEST_REL = PKG_PREFIX + ".build-manifest.json"
TSCONFIG_REL = PKG_PREFIX + "tsconfig.json"
BUILD_SCRIPT_REL = PKG_PREFIX + "scripts/build.mjs"
SRC_PREFIX = PKG_PREFIX + "src/"
REMEDIATION_HINT = (
    "  Rebuild and stage compiled outputs:\n"
    "    cd integrations/antigravity && npm ci --registry=https://registry.npmjs.org/ --no-audit --no-fund && npm run build\n"
    "  (skip npm ci if integrations/antigravity/node_modules is already installed)"
)


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


class GitIndexReader:
    def __init__(self, root: Path):
        self.root = root
        raw = subprocess.check_output(
            ["git", "-C", str(root), "ls-files", "-z", "--", PKG_PREFIX.rstrip("/")],
            timeout=30,
        )
        self.paths = [p for p in raw.decode("utf-8", errors="surrogateescape").split("\0") if p]
        self.path_set = set(self.paths)

    def list_under_antigravity(self) -> list[str]:
        return list(self.paths)

    def read_bytes(self, rel_path: str) -> bytes | None:
        if rel_path not in self.path_set:
            return None
        return subprocess.check_output(
            ["git", "-C", str(self.root), "cat-file", "blob", f":{rel_path}"],
            timeout=30,
        )


class GitCommitReader:
    def __init__(self, root: Path, commit: str):
        self.root = root
        self.commit = commit
        raw = subprocess.check_output(
            ["git", "-C", str(root), "ls-tree", "-r", "--name-only", "-z", commit, "--", PKG_PREFIX.rstrip("/")],
            timeout=30,
        )
        self.paths = [p for p in raw.decode("utf-8", errors="surrogateescape").split("\0") if p]
        self.path_set = set(self.paths)

    def list_under_antigravity(self) -> list[str]:
        return list(self.paths)

    def read_bytes(self, rel_path: str) -> bytes | None:
        if rel_path not in self.path_set:
            return None
        return subprocess.check_output(
            ["git", "-C", str(self.root), "cat-file", "blob", f"{self.commit}:{rel_path}"],
            timeout=30,
        )


class WorktreeReader:
    def __init__(self, root: Path):
        self.root = root

    def list_under_antigravity(self) -> list[str]:
        pkg_dir = self.root / "integrations" / "antigravity"
        if not pkg_dir.is_dir():
            return []
        paths: list[str] = []
        for dirpath, dirnames, filenames in os.walk(pkg_dir):
            dirnames[:] = sorted(d for d in dirnames if d != "node_modules")
            for filename in sorted(filenames):
                full_path = Path(dirpath) / filename
                if full_path.is_file():
                    paths.append(full_path.relative_to(self.root).as_posix())
        return sorted(paths)

    def read_bytes(self, rel_path: str) -> bytes | None:
        target = self.root / rel_path
        if not target.is_file():
            return None
        return target.read_bytes()


def verify_manifest(reader: GitIndexReader | GitCommitReader | WorktreeReader) -> list[str]:
    all_paths = reader.list_under_antigravity()
    sources: list[str] = []
    nested_sources: list[str] = []
    type_decls: list[str] = []
    for path in all_paths:
        if not path.startswith(SRC_PREFIX):
            continue
        sub = path[len(SRC_PREFIX) :]
        if sub.endswith(".d.ts"):
            type_decls.append(sub)
            continue
        if not sub.endswith((".ts", ".js")):
            continue
        if "/" in sub:
            nested_sources.append(sub)
        else:
            sources.append(sub)
    sources.sort()
    type_decls.sort()

    manifest_raw = reader.read_bytes(MANIFEST_REL)
    if manifest_raw is None and not sources and not nested_sources and not type_decls:
        return []
    problems: list[str] = []
    if nested_sources:
        for sub in sorted(nested_sources):
            problems.append(f"unsupported nested source {SRC_PREFIX}{sub} (expected a file directly under src/)")
    if manifest_raw is None:
        problems.append(f"missing {MANIFEST_REL} while sources exist under {SRC_PREFIX}")
        return problems

    try:
        manifest = json.loads(manifest_raw.decode("utf-8"))
    except (UnicodeDecodeError, json.JSONDecodeError) as err:
        problems.append(f"invalid JSON in {MANIFEST_REL}: {err}")
        return problems

    version = manifest.get("version") if isinstance(manifest, dict) else None
    if not isinstance(manifest, dict) or isinstance(version, bool) or version != 1:
        problems.append(f"invalid or unsupported manifest version in {MANIFEST_REL}")
        return problems

    tsconfig_bytes = reader.read_bytes(TSCONFIG_REL)
    if tsconfig_bytes is None:
        problems.append(f"missing {TSCONFIG_REL}")
    elif sha256_bytes(tsconfig_bytes) != manifest.get("tsconfigSha256"):
        problems.append(f"{TSCONFIG_REL} changed without rebuilding {MANIFEST_REL}")

    build_bytes = reader.read_bytes(BUILD_SCRIPT_REL)
    if build_bytes is None:
        problems.append(f"missing {BUILD_SCRIPT_REL}")
    elif sha256_bytes(build_bytes) != manifest.get("buildScriptSha256"):
        problems.append(f"{BUILD_SCRIPT_REL} changed without rebuilding {MANIFEST_REL}")

    type_decl_map = manifest.get("typeDeclarations")
    if not isinstance(type_decl_map, dict):
        problems.append(f"invalid typeDeclarations map in {MANIFEST_REL}")
        type_decl_map = {}

    expected_type_keys = {f"src/{sub}" for sub in type_decls}
    for sub in type_decls:
        decl_key = f"src/{sub}"
        decl_repo_path = PKG_PREFIX + decl_key
        if decl_key not in type_decl_map:
            problems.append(f"{decl_repo_path} is missing from {MANIFEST_REL}")
            continue
        decl_bytes = reader.read_bytes(decl_repo_path)
        if decl_bytes is None:
            problems.append(f"unreadable {decl_repo_path}")
        elif sha256_bytes(decl_bytes) != type_decl_map.get(decl_key):
            problems.append(f"{decl_repo_path} was modified after the last build")

    for key in sorted(type_decl_map):
        if key not in expected_type_keys:
            problems.append(f"{MANIFEST_REL} lists missing declaration {PKG_PREFIX}{key}")

    files_map = manifest.get("files")
    if not isinstance(files_map, dict):
        problems.append(f"invalid files map in {MANIFEST_REL}")
        return problems

    expected_src_keys = {f"src/{name}" for name in sources}
    destinations: set[str] = set()
    for name in sources:
        src_key = f"src/{name}"
        src_repo_path = PKG_PREFIX + src_key
        expected_out = f"lib/{name[:-3]}.js"
        if expected_out in destinations:
            problems.append(f"multiple sources build to {expected_out}")
        destinations.add(expected_out)
        entry = files_map.get(src_key)
        if not isinstance(entry, dict):
            problems.append(f"{src_repo_path} is missing from {MANIFEST_REL}")
            continue
        src_bytes = reader.read_bytes(src_repo_path)
        if src_bytes is None:
            problems.append(f"unreadable {src_repo_path}")
        elif sha256_bytes(src_bytes) != entry.get("srcSha256"):
            problems.append(f"{src_repo_path} was modified after the last build")
        out_rel = entry.get("out")
        if out_rel != expected_out:
            problems.append(f"{MANIFEST_REL} maps {src_key} to {out_rel!r}, expected {expected_out!r}")
            continue
        out_repo_path = PKG_PREFIX + out_rel
        out_bytes = reader.read_bytes(out_repo_path)
        if out_bytes is None:
            problems.append(f"missing compiled output {out_repo_path}")
        elif sha256_bytes(out_bytes) != entry.get("outSha256"):
            problems.append(f"{out_repo_path} does not match {MANIFEST_REL} (hand-edited or stale)")

    for key in sorted(files_map):
        if key not in expected_src_keys:
            problems.append(f"{MANIFEST_REL} lists missing source {PKG_PREFIX}{key}")

    return problems


def detect_root(explicit: str | None) -> Path:
    if explicit:
        return Path(explicit).resolve()
    top = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], encoding="utf-8", timeout=10).strip()
    return Path(top).resolve()


def tracked_output_paths(reader: GitCommitReader) -> tuple[bool, set[str]]:
    raw = reader.read_bytes(MANIFEST_REL)
    if raw is None:
        return True, set()
    try:
        manifest = json.loads(raw.decode("utf-8"))
        files_map = manifest.get("files")
    except (UnicodeDecodeError, json.JSONDecodeError, AttributeError):
        return False, set()
    if not isinstance(manifest, dict) or not isinstance(files_map, dict):
        return False, set()
    outputs: set[str] = set()
    for entry in files_map.values():
        if not isinstance(entry, dict) or not isinstance(entry.get("out"), str):
            return False, set()
        outputs.add(PKG_PREFIX + entry["out"])
    return True, outputs


def diff_requires_build_check(root: Path, base: str, commit: str) -> bool:
    """Return True unless diff only touches un-migrated JS/test/doc files outside TS inputs and tracked outputs."""
    build_config_paths = {
        MANIFEST_REL,
        TSCONFIG_REL,
        BUILD_SCRIPT_REL,
        PKG_PREFIX + "package.json",
        PKG_PREFIX + "package-lock.json",
    }
    try:
        raw = subprocess.check_output(
            ["git", "-C", str(root), "diff", "--no-renames", "--name-only", "-z", base, commit, "--", PKG_PREFIX.rstrip("/")],
            timeout=30,
        )
    except subprocess.SubprocessError:
        return True
    changed = [p for p in raw.decode("utf-8", errors="surrogateescape").split("\0") if p]
    if not changed:
        return False
    tracked_outputs: set[str] = set()
    for rev in (base, commit):
        try:
            ok, outs = tracked_output_paths(GitCommitReader(root, rev))
        except subprocess.SubprocessError:
            return True
        if not ok:
            return True
        tracked_outputs.update(outs)
    for path in changed:
        if path.startswith(SRC_PREFIX) or path in build_config_paths or path in tracked_outputs:
            return True
    return False


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", help="Repository root directory")
    parser.add_argument(
        "--check-diff-requires-build",
        nargs=2,
        metavar=("BASE", "COMMIT"),
        help="Print 'check' or 'skip' depending on whether BASE..COMMIT changes TS build inputs or tracked outputs",
    )
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--worktree", action="store_true", help="Read files from working tree (default)")
    mode.add_argument("--staged", action="store_true", help="Read files from git index")
    mode.add_argument("--commit", metavar="REV", help="Read files from git commit/tree")
    args = parser.parse_args(argv)

    root = detect_root(args.root)
    if args.check_diff_requires_build:
        base_rev, head_rev = args.check_diff_requires_build
        print("check" if diff_requires_build_check(root, base_rev, head_rev) else "skip")
        return 0
    if args.staged:
        reader: GitIndexReader | GitCommitReader | WorktreeReader = GitIndexReader(root)
    elif args.commit:
        reader = GitCommitReader(root, args.commit)
    else:
        reader = WorktreeReader(root)

    problems = verify_manifest(reader)
    if not problems:
        return 0
    for problem in problems:
        print(f"antigravity build manifest: {problem}", file=sys.stderr)
    print(REMEDIATION_HINT, file=sys.stderr)
    return 1


if __name__ == "__main__":
    raise SystemExit(main())

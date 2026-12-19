#!/usr/bin/env python3
"""The merge keeps the official voice package record true to the voice code (#28665).

The official voice package (nwverse/persona-extensions, extensions/voice) is a port of server/internal/modules/voice
pinned to a persona revision (its port.json `source`), published on its own cycle under exactly the version
server/internal/modules/voice/official_package.json names at that revision. A hub runs its built-in voice in place of an
installed official package older than the version its own record names (server/internal/extmgr/voice_standin.go), so
the record must say which code each version is: its `digest` is the digest of the files the port takes from persona
(covered() below, the same rule as official_package_test.go), and a change to those files raises its `version`.

This reads the merge as merge-pr.sh would make it, not the change's head: a change branched before the record existed,
or one that keeps a stale digest, is held to the record main has. A change that touches neither the covered files nor
the record merges to the base's, so it passes without a merge. Otherwise the merge's tree comes from
`git merge-tree --write-tree` (git 2.38 and later), or, where git does not have it, from a merge in a throwaway worktree.
It fails when

- the merge's record digest is not the digest of the merge's covered files (TestOfficialPackageRecordsThisCode would
  fail on main once it merges), unless main is already off and the change touches none of them;
- the merge's covered files differ from the base's and its version is not above both the base's and the merge base's.

  python3 scripts/ci/voice_package_record.py --base <sha> [--head <sha>] [--root <repository>]

Without --base, CI_BASE_SHA; with neither there is nothing to compare (a main run) and it passes. Exit codes: 0 pass,
1 the record is wrong for the merge, or the change conflicts with the base (merge the base into it first), 2 the check
could not run (git failed, an unreadable record): its line says what failed.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import traceback

INTERNAL = "server/internal/"
RECORD = INTERNAL + "modules/voice/official_package.json"
MODULE = INTERNAL + "modules/voice/"
PROMPT_DIRS = (INTERNAL + "prompts/voice/", INTERNAL + "prompts/mcp/voice/")
PROMPT_FILES = (INTERNAL + "prompts/shared/mcp_language.md",)
LOCALES = INTERNAL + "i18n/locales/"
LISTED = (MODULE, *PROMPT_DIRS, *PROMPT_FILES, LOCALES)
VERSION = re.compile(r"^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$")
DOC = 'docs/assistant/voice.md, "The official package and this module"'


class CannotRun(Exception):
    pass


def git(root, *args, check=True):
    r = subprocess.run(["git", "-C", str(root), *args], capture_output=True, timeout=120)
    if check and r.returncode != 0:
        raise CannotRun(f"git {' '.join(args)}: {r.stderr.decode(errors='replace').strip()}")
    return r


def covered(path):
    """Whether path (from the repository root) is a file the port takes from persona: the module's production Go files
    and module.json (not tests, voicetest, testdata or the record's own files), the voice prompts and tool descriptions,
    the shared MCP language line, and the voice locale catalogs. The same rule as official_package_test.go."""
    if path.startswith(PROMPT_DIRS) or path in PROMPT_FILES:
        return True
    if path.startswith(LOCALES):
        rest = path[len(LOCALES):].split("/")
        return len(rest) == 2 and rest[1].startswith("voice-") and rest[1].endswith(".json")
    if not path.startswith(MODULE):
        return False
    name = path[len(MODULE):]
    if "/" in name or name.endswith("_test.go") or name.startswith("official_package."):
        return False
    return name.endswith(".go") or name == "module.json"


def digest(root, rev):
    """The record's digest of the covered files at rev (a commit or a tree): sha256 over each one's path under
    server/internal, a NUL, the hex sha256 of its bytes and a newline, in path order."""
    out = git(root, "ls-tree", "-r", "-z", rev, "--", *LISTED).stdout
    entries = []
    for item in out.split(b"\0"):
        if not item:
            continue
        meta, path = item.split(b"\t", 1)
        path = path.decode()
        if meta.split()[1] == b"blob" and covered(path):
            entries.append((path[len(INTERNAL):], meta.split()[2].decode()))
    entries.sort()
    h = hashlib.sha256()
    for rel, blob in entries:
        data = git(root, "cat-file", "blob", blob).stdout
        h.update(f"{rel}\0{hashlib.sha256(data).hexdigest()}\n".encode())
    return "sha256:" + h.hexdigest()


def record_at(root, rev):
    """The record at rev (a commit or a tree), or None where it is not."""
    r = git(root, "cat-file", "-p", f"{rev}:{RECORD}", check=False)
    if r.returncode != 0:
        return None
    try:
        rec = json.loads(r.stdout)
    except json.JSONDecodeError as e:
        raise CannotRun(f"{RECORD} at {rev[:12]}: {e}")
    version = rec.get("version") if isinstance(rec, dict) else None
    if not isinstance(version, str) or not VERSION.match(version):
        raise CannotRun(f"{RECORD} at {rev[:12]}: version {version!r} is not MAJOR.MINOR.PATCH")
    return rec


def key(version):
    return tuple(int(p) for p in version.split("."))


class Conflict(Exception):
    pass


OID = re.compile(r"^[0-9a-f]{40}([0-9a-f]{24})?$")


def merged_tree(root, base, head):
    """The tree merge-pr.sh's merge would have, without touching the work tree: git merge-tree --write-tree (exit 1 is
    a conflict), else, where git has no --write-tree (before 2.38) or it fails otherwise, a merge in a throwaway
    worktree. Conflict when the change does not merge cleanly; CannotRun when git cannot say."""
    r = git(root, "merge-tree", "--write-tree", base, head, check=False)
    first = r.stdout.decode(errors="replace").split("\n", 1)[0].strip()
    if r.returncode == 0 and OID.match(first):
        return first
    if r.returncode == 1 and OID.match(first):
        raise Conflict()
    with tempfile.TemporaryDirectory(prefix="voice-package-record-") as temp:
        tree = Path(temp) / "tree"
        git(root, "worktree", "add", "-q", "--detach", str(tree), base)
        try:
            merged = git(tree, "-c", "user.name=merge-pr", "-c", "user.email=merge-pr@example.com", "merge", "-q",
                         "--no-edit", "--no-ff", head, check=False)
            if merged.returncode != 0:
                if git(tree, "ls-files", "-u", check=False).stdout.strip():
                    raise Conflict()
                raise CannotRun("git merge-tree --write-tree is not available and a worktree merge failed: "
                                + merged.stderr.decode(errors="replace").strip())
            return git(tree, "rev-parse", "HEAD^{tree}").stdout.decode().strip()
        finally:
            git(root, "worktree", "remove", "--force", str(tree), check=False)


def touched(root, merge_base, head):
    """Whether the change (merge base to head) touches a covered file or the record."""
    out = git(root, "diff", "--no-renames", "--name-only", "-z", merge_base, head).stdout
    return any(p == RECORD or covered(p) for p in out.decode().split("\0") if p)


def check(root, base, head):
    """The failures, one line each ([] when the merge passes)."""
    # The worktree fallback has its own HEAD. Pin the refs here for both merge paths.
    base = git(root, "rev-parse", "--verify", "--end-of-options", base + "^{commit}").stdout.decode().strip()
    head = git(root, "rev-parse", "--verify", "--end-of-options", head + "^{commit}").stdout.decode().strip()
    merge_base = git(root, "merge-base", base, head).stdout.decode().strip()
    if not touched(root, merge_base, head):
        return []  # the merge has the base's covered files and record: main's to keep
    try:
        tree = merged_tree(root, base, head)
    except Conflict:
        return ["the change conflicts with the base, so the merged voice package record cannot be read: merge the base "
                "into it first"]
    rec, rec_base, rec_mb = record_at(root, tree), record_at(root, base), record_at(root, merge_base)
    if rec is None:
        return [f"{RECORD} is gone: the hub reads the version that carries its voice code from it ({DOC})"] if rec_base else []
    now, before = digest(root, tree), digest(root, base)
    failures = []
    if rec.get("digest") != now:
        base_off = rec_base is not None and rec_base.get("digest") != before
        if not (base_off and now == before):  # main already off and the change touches none of it: main's own fix
            failures.append(f"{RECORD}: \"digest\" is not the merged voice code's: set it to {now!r} ({DOC})")
    if now != before:
        floors = [r["version"] for r in (rec_base, rec_mb) if r]
        floor = max(floors, key=key) if floors else None
        if floor and key(rec["version"]) <= key(floor):
            failures.append(f"{RECORD}: the change alters the code the official voice package ports but keeps version "
                            f"{rec['version']}: raise it above {floor}. A package is published under exactly the version "
                            f"the record names at its port's source revision, so this code needs a version of its own "
                            f"({DOC})")
    return failures


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("--root", default=str(Path(__file__).resolve().parents[2]))
    ap.add_argument("--base", default=os.environ.get("CI_BASE_SHA", ""))
    ap.add_argument("--head", default="HEAD")
    args = ap.parse_args(argv)
    if not args.base:
        print("voice package record: no base to compare with: nothing to check")
        return 0
    try:
        failures = check(Path(args.root), args.base, args.head)
    except (CannotRun, subprocess.TimeoutExpired) as e:
        print(f"voice package record: could not run: {e}", file=sys.stderr)
        return 2
    except Exception as e:  # a bug, or a state not foreseen: "could not run", never read as "fix the record"
        traceback.print_exc()
        print(f"voice package record: could not run: unexpected {type(e).__name__}: {e}", file=sys.stderr)
        return 2
    for line in failures:
        print(line, file=sys.stderr)
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())

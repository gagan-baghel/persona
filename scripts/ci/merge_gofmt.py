#!/usr/bin/env python3
"""merge_gofmt.py --root <repo> --base <sha> --head <sha> — refuse a merge whose changed Go files are not gofmt-formatted.

scripts/hooks/merge-pr.sh runs it before merging. Only CI's server lane (scripts/ci/server.sh, "Go formatting") checked
formatting, after the merge, so main collected unformatted files nobody saw (#23824). This reads each .go file the PR adds
or changes under server/ and sdk/go/ (what that step reads) as the PR head has it (from Git objects, without a checkout) and runs `gofmt -l` on them, 100 at a time: a few
seconds. Each file gofmt would change, or cannot parse, gets a line and the exit status is 1. A PR that changes no Go file
passes without gofmt; one that does needs gofmt on PATH (it comes with Go, as merge_wire_types.py needs).
"""
import argparse
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile


def git(root, *args):
    return subprocess.run(["git", "-C", str(root), *args], capture_output=True, check=True).stdout


# The trees CI's Go formatting step reads (scripts/ci/server.sh: gofmt.py server sdk/go), testdata included.
ROOTS = (b"server/", b"sdk/go/")


def changed_go_files(root, base, head):
    """The .go files under ROOTS the PR adds or modifies (renames count as added), as paths."""
    out = git(root, "diff", "--no-renames", "--diff-filter=AM", "--name-only", "-z", base + "..." + head)
    return sorted(p.decode() for p in out.split(b"\0") if p.endswith(b".go") and p.startswith(ROOTS))


def check(root, base, head, out=print):
    """Refusal lines for merging head; empty means the Go files the PR changes are formatted."""
    files = changed_go_files(root, base, head)
    if not files:
        out("merge gofmt: the PR changes no Go file; not checked")
        return []
    gofmt = shutil.which("gofmt")
    if gofmt is None:
        return ["merge gofmt: gofmt is not on PATH, so the formatting of the Go files the PR changes cannot be checked; "
                "run merge-pr.sh where Go is installed"]
    lines = []
    with tempfile.TemporaryDirectory(prefix="merge-gofmt-") as temp:
        for name in files:
            path = Path(temp) / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(git(root, "show", head + ":" + name))
        for offset in range(0, len(files), 100):
            batch = files[offset:offset + 100]
            result = subprocess.run([gofmt, "-l", *batch], cwd=temp, capture_output=True, encoding="utf-8", timeout=60)
            lines += ["merge gofmt: needs formatting (run gofmt -w): " + n for n in result.stdout.splitlines()]
            lines += ["merge gofmt: " + e for e in result.stderr.splitlines()]
    if not lines:
        out("merge gofmt: %d changed Go file(s) formatted" % len(files))
    return lines


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    p.add_argument("--root", required=True)
    p.add_argument("--base", required=True)
    p.add_argument("--head", required=True)
    a = p.parse_args(argv)
    lines = check(a.root, a.base, a.head)
    for line in lines:
        print(line, file=sys.stderr)
    return 1 if lines else 0


if __name__ == "__main__":
    sys.exit(main())

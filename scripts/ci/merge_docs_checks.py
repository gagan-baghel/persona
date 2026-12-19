#!/usr/bin/env python3
"""The docs checks on a PR's merge as it will land, run only when the PR changes a doc (#23256).

scripts/hooks/merge-pr.sh runs it before merging:

  python3 scripts/ci/merge_docs_checks.py --root <repository> --base <base sha> --head <head sha>

When the PR changes a Markdown file under docs/, CLAUDE.md or AGENTS.md (anywhere in the tree), this merges the head
onto the base in a throwaway worktree and runs, there, the checks that read the docs as a whole: quoted repository
paths and link targets exist (scripts/test/test_doc_paths.py), quoted section names are headings
(test_doc_sections.py), Go paths in docs resolve (test_doc_go_paths.py), and CLAUDE.md stays within its size
(scripts/ci/claude_md_size_ratchet.py). About 17 seconds; a PR that changes no doc spends nothing. A check the base
already fails is the base's, not the PR's: a check that fails on the merge is run on the base too, and only one that
passes there refuses the merge.

The docs English-only ratchet is not here: scripts/ci/changed_ratchets.py counts it per file on the merge.

Exit codes: 0 the merge may go ahead, 1 a check the PR breaks, 2 the check could not run.
"""
import argparse
from pathlib import Path
import subprocess
import sys
import tempfile

CHECKS = (
    ("doc paths", ["scripts/test/test_doc_paths.py"]),
    ("doc sections", ["scripts/test/test_doc_sections.py"]),
    ("doc Go paths", ["scripts/test/test_doc_go_paths.py"]),
    ("CLAUDE.md size", ["scripts/ci/claude_md_size_ratchet.py"]),
)
TIMEOUT = 300  # seconds for one check; each takes seconds


def changes_docs(paths):
    """Whether any changed path is a doc these checks read."""
    for path in paths:
        name = path.rsplit("/", 1)[-1]
        if (path.startswith("docs/") and path.endswith(".md")) or name in ("CLAUDE.md", "AGENTS.md"):
            return True
    return False


def git(cwd, *args, check=True):
    return subprocess.run(["git", "-C", str(cwd), *args], capture_output=True, encoding="utf-8", check=check, timeout=300)


def run_checks(tree, only=None):
    """{check name: (passed, last output lines)} for each check (or each named in only) that exists in tree."""
    results = {}
    for name, script in CHECKS:
        if (only is not None and name not in only) or not (tree / script[0]).is_file():
            continue
        # UTF-8 mode, so the check prints UTF-8 to this pipe as it is read here: -I ignores PYTHONUTF8, and without it
        # Windows Python writes a pipe in the ANSI code page (#32430).
        r = subprocess.run([sys.executable, "-I", "-X", "utf8", *script], cwd=tree, capture_output=True, encoding="utf-8",
                           errors="replace", timeout=TIMEOUT)
        tail = "\n".join((r.stdout + r.stderr).strip().splitlines()[-12:])
        results[name] = (r.returncode == 0, tail)
    return results


def check(root, base, head, out=print):
    """Refusal lines for merging head onto base; empty means the merge may go ahead."""
    # Resolve refs in the calling checkout for both the merge and the later checkout of the base.
    base = git(root, "rev-parse", "--verify", "--end-of-options", base + "^{commit}").stdout.strip()
    head = git(root, "rev-parse", "--verify", "--end-of-options", head + "^{commit}").stdout.strip()
    changed = git(root, "diff", "--name-only", base + "..." + head).stdout.split()
    if not changes_docs(changed):
        out("merge docs checks: the PR changes no doc; not run")
        return []
    with tempfile.TemporaryDirectory(prefix="merge-docs-checks-") as temp:
        tree = Path(temp) / "tree"
        git(root, "worktree", "add", "-q", "--detach", str(tree), base)
        try:
            merged = git(tree, "-c", "user.name=merge-pr", "-c", "user.email=merge-pr@example.com", "merge", "-q",
                         "--no-edit", head, check=False)
            if merged.returncode != 0:
                return ["merge docs checks: the PR does not merge cleanly onto the base; merge origin/main into it first"]
            on_merge = run_checks(tree)
            failed = [name for name, (passed, _) in on_merge.items() if not passed]
            on_base = {}
            if failed:  # only then the base too: a check it already fails is its own, not the PR's
                git(tree, "checkout", "-q", "--detach", base)
                on_base = run_checks(tree, only=failed)
        finally:
            git(root, "worktree", "remove", "--force", str(tree), check=False)
    lines = []
    for name in failed:
        if not on_base.get(name, (True, ""))[0]:
            out("merge docs checks: {0} already fails on the base; left to its own fix".format(name))
            continue
        lines.append("merge docs checks: {0} fails on the merge:\n{1}".format(name, on_merge[name][1]))
    if not lines:
        out("merge docs checks: {0} checked on the merge".format(", ".join(on_merge) or "no check"))
    return lines


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--root", default=str(Path(__file__).resolve().parents[2]))
    parser.add_argument("--base", required=True)
    parser.add_argument("--head", required=True)
    args = parser.parse_args(argv)
    try:
        lines = check(Path(args.root), args.base, args.head)
    except (subprocess.SubprocessError, OSError) as error:
        print("merge docs checks: could not run: {0}".format(error), file=sys.stderr)
        return 2
    if lines:
        print("\n".join(lines), file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())

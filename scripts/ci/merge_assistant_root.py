#!/usr/bin/env python3
"""Refuse a merge that adds files or Service fields to the assistant root package without allowance rows (#22545).

scripts/hooks/merge-pr.sh runs this with the merge base and the PR head. PRs get no hosted CI, so the root package
ratchet (server/internal/archguard/assistant_root_test.go, TestAssistantRootOnlyShrinks; docs/server/architecture.md
"The assistant root package") is otherwise only run by check-fast, and PRs that skipped it put main over its limits.
This merges the head onto the base in a throwaway worktree and counts the merge against the base, so it names what the
PR adds and holds the lists to the base's.

The base's copy of the ratchet counts it, never the PR's own: a PR could edit the ratchet or a helper it calls, or add
an archguard file whose TestMain exits 0, and so pass its own growth. As changed_ratchets.py does for the domain
records, the files go to a temporary directory and trusted archguard code runs over them: the root package's .go files
and the ratchet's lists, at the base and as the merge leaves them (base/ and merged/, read from Git objects), and
`go test -run '^TestAssistantRootMerge$' ./internal/archguard/ -args -assistant-root-merge <dir>` in the worktree,
checked out at the base again after the merge and holding nothing else. A PR that changes archguard's code is counted
by the base's code all the same, and is told so; its own code counts the merges after it lands. No git hook runs here:
with core.hooksPath set to the repository's scripts/hooks, as docs/operations/testing.md sets it up, git would run the
merge's hooks, the PR's own, which could leave a file the base's go test compiles. A root .go file or a list that is
not a regular file (a symbolic link, say) is refused: Go compiles the file a link points to, but Git holds only the
link's target name, so the base's copy would count that instead.

A base whose ratchet cannot count a merge from outside yet (no archguard file there defines -assistant-root-merge, from
before it could) has the merge counted as before: the merge's own TestAssistantRootOnlyShrinks with CI_BASE_SHA set to
the base, and a merge without that test is not counted. A base whose own copy of this script counts merges from outside
must have the flag: without it the merge could not be checked, never quietly counted by the PR's own copy again.

A PR that changes no root .go file and none of the ratchet's lists or its test file is not counted. The changed paths
are read NUL-separated (git diff -z), so a file name with spaces or non-ASCII letters counts like any other. A failure
that names a gained file, field or lines, a list change, or a count above the merge base's is the PR's and is refused.
Any other failure is the base's, and left to its own fix, only when the base itself fails that same rule on its own
counts and lists, and the merge is no further above that rule's limit than the base is. To know, the base's ratchet
counts the base alone, again with the base's code: TestAssistantRootMerge with base/ and merged/ both the base's (in
the fallback, the base's own TestAssistantRootOnlyShrinks with CI_BASE_SHA set to the base). This runs only when the
merge fails a rule for no such named reason. A failure on a rule the base passes is the merge's: the count did not
rise, so the PR's lists set its limit lower, typically a baseline lowered on an older main that main has grown past
since, or an allowance row removed while its name is still in the tree. The PR is refused and told to drop that
commit, rebase onto the current main and lower again as its last commit (python3 scripts/ci/lower_baselines.py --only
assistant-root). A failure on a rule the base fails too whose RULE line does not say how far it is above its limit
cannot be compared with the base's, and could not be checked. The ratchet needs Go: without it the merge is refused,
never waved through. Exit codes: 0 pass, 1 refused, 2 could not check.
"""
import argparse
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile

sys.path.insert(0, str(Path(__file__).resolve().parent))
import changed_ratchets  # noqa: E402  (its Repository: changed paths with -z, files and blobs at a commit)

GIT_TIMEOUT = 300
GO_TIMEOUT = 900
ROOT_DIR = "server/internal/assistant"
ROOT_GO = re.compile(r"^server/internal/assistant/[^/]+\.go$")
ARCHGUARD = "server/internal/archguard/"
RATCHET_FILES = ("server/internal/archguard/assistant_root_test.go", "server/internal/archguard/testdata/assistant_root.txt",
                 "server/internal/archguard/testdata/assistant_root_pending.txt")
# This script as the base has it: when it counts merges from outside, the base's ratchet must too.
SCRIPT = "scripts/ci/merge_assistant_root.py"
# Git's modes of a regular file; a symbolic link is 120000 and a submodule 160000.
REGULAR = ("100644", "100755")
# No git hook runs: a relative core.hooksPath (scripts/hooks) would run the hooks of the tree git works in, the merge's.
NO_HOOKS = ("-c", "core.hooksPath=" + os.devnull)
TEST = "^TestAssistantRootOnlyShrinks$"
# The base's ratchet counting the merge from outside (assistant_root_test.go, TestAssistantRootMerge).
MERGE_TEST = "^TestAssistantRootMerge$"
MERGE_FLAG = "assistant-root-merge"
DEFINES_MERGE_FLAG = ('"' + MERGE_FLAG + '"').encode()
MERGE_RAN = re.compile(r"(?m)^--- (?:PASS|FAIL): TestAssistantRootMerge ")
# What only a change can cause, as the ratchet words it with a merge base: new names, or edited lists.
CHANGE_MARKERS = (" gained ", " raises ", " adds the allowance ", " moves its cutoff ")
# A count over its limit names the merge base's count too: above it, the PR raised it (a line count names no file).
ROSE = re.compile(r" has (\d+) .*?; (\d+) at the merge base")
# The rule a RULE line names, one per key of the ratchet (assistant-root-files, assistant-root-test-lines, ...).
RULE_NAME = re.compile(r"\bRULE (\S+) ")
# A count over its limit names both, so how far over it is (a stale lowered baseline puts the merge further over).
OVER_LIMIT = re.compile(r" has (\d+) .*?, above its limit (\d+)")
LOWER = "python3 scripts/ci/lower_baselines.py --only assistant-root"


class CheckError(Exception):
    pass


def git(root, *args, check=True):
    result = subprocess.run(["git", *NO_HOOKS, "-C", str(root), *args], capture_output=True, encoding="utf-8",
                            timeout=GIT_TIMEOUT)
    if check and result.returncode != 0:
        raise CheckError("merge assistant root: git {0} failed: {1}".format(" ".join(args), result.stderr.strip()))
    return result


def relevant(paths):
    """The changed paths the ratchet counts or reads."""
    return [p for p in paths if ROOT_GO.match(p) or p in RATCHET_FILES]


def ratchet_code(paths):
    """The changed paths that are archguard's code (its tests and the helpers they share), which the base's copy
    stands in for."""
    return [p for p in paths if p.startswith(ARCHGUARD) and p.endswith(".go")
            and "testdata" not in p[len(ARCHGUARD):].split("/")[:-1]]


def changed_paths(repo, base, head):
    """The paths the PR changes since its merge base with base, each side of a rename, read NUL-separated (any name)."""
    return repo.changed(repo.merge_base(base, head), head)


def counts_merges(repo, base):
    """Whether the base's ratchet counts a merge from outside: an archguard .go file there defines -assistant-root-merge
    (TestAssistantRootMerge), in whichever file it has moved to. A base whose own copy of this script counts merges
    that way but whose ratchet defines no such flag is an error: the merge's own copy, which the PR controls, never
    counts it again without a word."""
    code = [p for p in repo.files_in(base, [ARCHGUARD.rstrip("/")]) if p.endswith(".go")]
    if any(DEFINES_MERGE_FLAG in text for text in repo.blobs(base, code).values()):
        return True
    script = repo.blobs(base, [SCRIPT]).get(SCRIPT)
    if script is not None and DEFINES_MERGE_FLAG in script:
        raise CheckError("merge assistant root: the base's {0} counts merges with the base's ratchet, but no file in "
                         "{1} at the base defines -{2} (TestAssistantRootMerge), so the merge cannot be counted; "
                         "give the ratchet its flag back, or this script its fallback".format(
                             SCRIPT, ARCHGUARD, MERGE_FLAG))
    return False


def irregular(repo, rev):
    """The root package's .go files and the ratchet's lists at rev that are not regular files: Go compiles the file a
    symbolic link points to, but Git holds only the link's target name, which is what the base's copy would count."""
    out = repo.run(["ls-tree", "-z", "--full-tree", rev, "--", ROOT_DIR + "/"] + list(RATCHET_FILES[1:]))
    found = []
    for record in out.decode("utf-8", "surrogateescape").split("\0"):
        if record:
            meta, path = record.split("\t", 1)
            mode, kind = meta.split(" ")[:2]
            if (ROOT_GO.match(path) or path in RATCHET_FILES[1:]) and kind != "tree" and mode not in REGULAR:
                found.append(path)
    return found


def write_side(repo, rev, work, side):
    """Write the root package's .go files and the ratchet's lists at rev to work/side, at their paths from server/, as
    TestAssistantRootMerge reads them."""
    paths = [p for p in repo.files_in(rev, [ROOT_DIR]) if p.endswith(".go")] + list(RATCHET_FILES[1:])
    os.makedirs(os.path.join(work, side, *ROOT_DIR[len("server/"):].split("/")), exist_ok=True)
    for path, data in repo.blobs(rev, paths).items():
        target = os.path.join(work, side, *path[len("server/"):].split("/"))
        os.makedirs(os.path.dirname(target), exist_ok=True)
        with open(target, "wb") as out:
            out.write(data)


def rule_lines(output):
    return [line.strip() for line in output.splitlines() if "RULE " in line and "notice:" not in line]


def rose(line):
    """Whether a RULE line says the count is above the merge base's."""
    match = ROSE.search(line)
    return match is not None and int(match.group(1)) > int(match.group(2))


def adds(line):
    """Whether a RULE line names what the PR adds: a gained name, an edited list, or a count above the merge base's."""
    return any(m in line for m in CHANGE_MARKERS) or rose(line)


def rule_name(line):
    match = RULE_NAME.search(line)
    return match.group(1) if match else ""


def over(line):
    """How far a RULE line's count is above its limit, or None when the line does not say."""
    match = OVER_LIMIT.search(line)
    return int(match.group(1)) - int(match.group(2)) if match else None


def verdict(returncode, output, alone):
    """(refusal lines, note) for the ratchet's run on the merge: refused for what the PR itself adds, and for a failure
    the base does not have on its own. alone() is the base's ratchet's output counting the base alone, called only when
    a failure names nothing the PR adds."""
    if returncode == 0:
        return [], "merge assistant root: the merge keeps the root package within its limits"
    rules = rule_lines(output)
    if not rules:
        return ["merge assistant root: the ratchet failed without a RULE line:\n" + output.strip()[-2000:]], ""
    added = [line for line in rules if adds(line)]
    lowered, worse, own = [], [], []
    rest = [line for line in rules if not adds(line)]
    if rest:
        base_fails = {}
        for line in rule_lines(alone()):
            base_fails.setdefault(rule_name(line), line)
        for line in rest:
            was = base_fails.get(rule_name(line))
            if was is None:
                lowered.append(line)  # the base passes this rule: the merge's lists set its limit lower
                continue
            now_over, was_over = over(line), over(was)
            if now_over is None or was_over is None:
                # Taking it for the base's would pass a merge further over the limit than the base: never guess.
                raise CheckError("merge assistant root: a RULE line on {0}, which the base fails by itself too, does "
                                 "not say how far it is above its limit (\"has N ..., above its limit L\"), so the merge "
                                 "cannot be compared with the base; update this script to the ratchet's wording:\n  "
                                 "merge: {1}\n  base:  {2}".format(rule_name(line), line, was))
            if now_over > was_over:
                worse.append((line, now_over, was_over))
            else:
                own.append(line)
    note = ""
    if own:
        note = ("merge assistant root: the base already fails the ratchet on its own counts and lists" +
                ("" if added or lowered or worse else " and this PR adds nothing to the root package") +
                "; left to its own fix:\n  " + "\n  ".join(own))
    if not (added or lowered or worse):
        return [], note
    lines = added + lowered + [line for line, _, _ in worse]
    if added:
        lines.append("merge assistant root: give the new code a component package, or ask for an allowance in #7891 "
                     "(docs/server/architecture.md \"The assistant root package\")")
    if lowered or worse:
        why = []
        if lowered:
            why.append("the base passes {0} on its own counts and lists, and the merge fails it with no count above "
                       "the merge base's".format(", ".join(sorted({rule_name(line) for line in lowered}))))
        for line, now_over, was_over in worse:
            why.append("the base fails {0} on its own too, but only {1} over its limit, and the merge {2} over "
                       "it".format(rule_name(line), was_over, now_over))
        lines.append("merge assistant root: " + "; ".join(why) + ": the PR's testdata lists set a lower limit than "
                     "the base's, as a baseline lowered on an older main does once main has grown since, or an "
                     "allowance row removed while its name is still in the tree. Drop the commit with the lowered "
                     "baseline or removed allowance row, rebase onto the current main and lower again as the last "
                     "commit (" + LOWER + ")")
    return lines, note


def alone_output(returncode, output):
    """The base's ratchet's output on the base alone; a failure there without a RULE line means it could not count."""
    if returncode != 0 and not rule_lines(output):
        raise CheckError("merge assistant root: the base's ratchet failed on the base alone without a RULE line, so "
                         "what the base fails by itself is unknown:\n" + output.strip()[-2000:])
    return output


def run_ratchet(tree, base):
    """The merge's own TestAssistantRootOnlyShrinks with CI_BASE_SHA, for a base that cannot count a merge from outside."""
    env = dict(os.environ, CI_BASE_SHA=base)
    result = subprocess.run(["go", "test", "-count=1", "-run", TEST, "./internal/archguard/"], cwd=str(Path(tree) / "server"),
                            capture_output=True, encoding="utf-8", errors="replace", timeout=GO_TIMEOUT, env=env)
    return result.returncode, result.stdout + result.stderr


def run_trusted(tree, work):
    """The base's TestAssistantRootMerge over work (write_side's base/ and merged/), run in tree, checked out at the
    base. -v prints the test's own PASS or FAIL line, so a run that tested nothing is told from a pass."""
    result = subprocess.run(["go", "test", "-count=1", "-v", "-run", MERGE_TEST, "./internal/archguard/", "-args",
                             "-" + MERGE_FLAG, str(work)], cwd=str(Path(tree) / "server"), capture_output=True,
                            encoding="utf-8", errors="replace", timeout=GO_TIMEOUT)
    return result.returncode, result.stdout + result.stderr


def at_base(tree, base):
    """Check tree out at base again, holding nothing else: the base's ratchet compiles whatever archguard file is left
    in it, by the merge or by a run of the merge's own ratchet."""
    git(tree, "checkout", "-q", "--detach", base)
    left = git(tree, "status", "--porcelain", "--ignored", "--untracked-files=all").stdout.strip()
    if left:
        raise CheckError("merge assistant root: the worktree is not the base's after the merge, so the base's ratchet "
                         "does not run in it:\n" + left[:2000])


def check(root, base, head, runner=run_ratchet, trusted=run_trusted, out=print):
    """Refusal lines for merging head onto base; empty means the merge may go ahead."""
    repo = changed_ratchets.Repository(root)
    # Keep the path diff, merge and base ratchet on the same commits.
    base = repo.commit(base)
    head = repo.commit(head)
    changed = changed_paths(repo, base, head)
    if not relevant(changed):
        out("merge assistant root: the PR changes no root package file of internal/assistant; not counted")
        return []
    if shutil.which("go") is None:
        return ["merge assistant root: go is not on PATH, so the root package ratchet cannot run; run merge-pr.sh where "
                "Go is installed (source the toolchain first)"]
    from_base = counts_merges(repo, base)
    with tempfile.TemporaryDirectory(prefix="merge-assistant-root-") as temp:
        tree = Path(temp) / "tree"
        git(root, "worktree", "add", "-q", "--detach", str(tree), base)
        try:
            merged = git(tree, "-c", "user.name=merge-pr", "-c", "user.email=merge-pr@example.com", "merge", "-q",
                         "--no-edit", "--no-verify", head, check=False)
            if merged.returncode != 0:
                return ["merge assistant root: the PR does not merge cleanly onto the base; merge origin/main into it first"]
            merge = git(tree, "rev-parse", "HEAD").stdout.strip()
            links = irregular(repo, merge)
            if links:
                return ["merge assistant root: {0} is not a regular file in the merge (a symbolic link, say): Go "
                        "compiles what it points to, but the ratchet counts the root package from Git, where it is "
                        "only a name; make it a regular file".format(path) for path in links]
            if from_base:
                work = Path(temp) / "trees"
                write_side(repo, base, str(work), "base")
                write_side(repo, merge, str(work), "merged")
                at_base(tree, base)
                code = ratchet_code(changed)
                if code:
                    out("merge assistant root: the PR changes archguard's code ({0}); the base's copy of the ratchet "
                        "counts this merge, not the PR's, which counts the merges after it lands".format(", ".join(code)))
                returncode, output = trusted(tree, work)
                if returncode == 0 and not MERGE_RAN.search(output):
                    raise CheckError("merge assistant root: the base's TestAssistantRootMerge did not run:\n" +
                                     output.strip()[-2000:])

                def alone():
                    # The base as its own merge (base/ and merged/ both the base's): what the base fails by itself.
                    solo = Path(temp) / "alone"
                    write_side(repo, base, str(solo), "base")
                    write_side(repo, base, str(solo), "merged")
                    solo_code, text = trusted(tree, solo)
                    if solo_code == 0 and not MERGE_RAN.search(text):
                        raise CheckError("merge assistant root: the base's TestAssistantRootMerge did not run on the "
                                         "base alone:\n" + text.strip()[-2000:])
                    return alone_output(solo_code, text)
            else:
                out("merge assistant root: the base's ratchet cannot count a merge from outside yet (no -{0}); the "
                    "merge's own copy counts it".format(MERGE_FLAG))
                if not (tree / RATCHET_FILES[0]).is_file():
                    out("merge assistant root: the merge has no {0}; not counted".format(RATCHET_FILES[0]))
                    return []
                returncode, output = runner(tree, base)

                def alone():
                    # The base's own ratchet on the base, held to itself as its merge base, in the worktree the merge's
                    # run left as the base's alone. A base without the ratchet fails none of its rules.
                    at_base(tree, base)
                    if not (tree / RATCHET_FILES[0]).is_file():
                        return ""
                    return alone_output(*runner(tree, base))
            lines, note = verdict(returncode, output, alone)
            if note:
                out(note)
            return lines
        finally:
            git(root, "worktree", "remove", "--force", str(tree), check=False)


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--root", default=str(Path(__file__).resolve().parents[2]))
    parser.add_argument("--base", required=True)
    parser.add_argument("--head", required=True)
    args = parser.parse_args(argv)
    try:
        lines = check(args.root, args.base, args.head)
    except (CheckError, changed_ratchets.CheckError, subprocess.TimeoutExpired) as error:
        print(error, file=sys.stderr)
        return 2
    if lines:
        print("\n".join(lines), file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())

#!/usr/bin/env python3
"""Write the deployed-commits file a hub reads to tell what it runs without asking GitHub (#3205, #4867;
docs/assistant/todo-status-sop.md "Without GitHub").

    python3 scripts/deploy/deployed_commits.py --out <file or directory> [--commit <rev>] [--repo <owner>/<name>]
        [--max 3000] [--pr <N>[=<head sha>] ...] [--no-open-prs] [--base origin/main]

The file is the header, "# repo: <owner>/<name>", a "# base: <sha>" line naming the upstream baseline the deployed
commit actually shares with --base (their merge-base; the --base ref itself can have moved past the integration
frozen point, so its tip is not necessarily in the build), then a "# pr: <N> <head sha>" line
for each PR whose head the deployed commit contains, then the deployed commit and its ancestors newest first
("<sha> <subject>", as git log prints them). The base line lets the hub prove a PR merged into upstream main is in a
local integration build even when the merge commit falls outside the listed history window or the integration commit
itself was never pushed: it asks GitHub whether the PR's merge commit is an ancestor of that base. The PR lines are
for a build of a local branch that runs a PR before it is merged upstream. Open PRs are read with the
GitHub CLI when it is installed and signed in (one call; --no-open-prs skips it); --pr names more, with its head or by
number (its head read with gh). A PR counts when the deployed commit contains its head, or every commit of its own (not
on --base, default origin/main) when the PR branch only merged the base since; its line then names its newest own
commit. Any other PR is left out. The commit a line names is listed too when it is older than the history listed, so the
hub, which believes a PR line only for a commit the file lists, can check it.
The file is written under a temporary name and renamed: run it for the commit the hub is built from, with --out next to
the hub's binary or in its state directory.
"""
import argparse
import datetime
import json
import os
import re
import shutil
import subprocess
import sys

HEADER = "# persona deployed commits v1"
NAME = "deployed-commits.txt"
# A "(#N)" in commits written up to 2026-11-07 is the previous tracker's number (CLAUDE.md, "Old issue numbers"): the
# hub would read it as this repository's PR #N, another PR (#4867). Those commits are left out unless --since says so.
SINCE = "2026-11-08T00:00:00+00:00"


def _git_env():
    # Keep every local read-only query off the network on partial clones; Git 2.43.0 still scans
    # promisor packs for missing objects even with this set, so main() avoids cat-file for open PRs.
    return {**os.environ, "GIT_NO_LAZY_FETCH": "1"}


def git(*args, check=True, input=None):
    run = subprocess.run(["git", *args], env=_git_env(), input=input, capture_output=True, text=True)
    if check and run.returncode != 0:
        sys.exit(f"deployed-commits: git {' '.join(args)}: {run.stderr.strip()}")
    return run


REMOTE_RE = re.compile(
    r"^(?:(?:https?|git)://(?:[^/@\s]+@)?github\.com/"
    r"|ssh://(?:[^/@\s]+@)?github\.com(?::[0-9]+)?/"
    r"|(?:[^/:@\s]+@)?github\.com:)"
    r"([^/\s:]+)/([^/\s]+?)(?:\.git)?/?$",
    re.IGNORECASE,
)


def repo_of_remote():
    """owner/name of the origin remote on GitHub ("" when it is not one)."""
    url = git("remote", "get-url", "origin", check=False).stdout.strip()
    m = REMOTE_RE.fullmatch(url)
    return f"{m.group(1)}/{m.group(2)}".lower() if m else ""


def _valid_repo(repo):
    if not re.fullmatch(r"[a-z0-9_.-]+/[a-z0-9_.-]+", repo):
        return False
    owner, name = repo.split("/", 1)
    return owner not in {".", ".."} and name not in {".", ".."}


def parse_since(raw):
    text = raw.strip()
    if text.endswith(("Z", "z")):
        text = text[:-1] + "+00:00"
    try:
        dt = datetime.datetime.fromisoformat(text)
    except ValueError:
        sys.exit(f"deployed-commits: --since {raw}: invalid ISO 8601 timestamp")
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=datetime.timezone.utc)
    return dt.timestamp()


def existing_commits(shas):
    """Return the subset of full SHAs that peel to a local commit via a single cat-file --batch-check call."""
    unique = sorted({sha for sha in shas if re.fullmatch(r"[0-9a-f]{40}", sha)})
    if not unique:
        return set()
    run = git(
        "cat-file",
        "--batch-check=%(objectname) %(objecttype)",
        check=False,
        input="\n".join(f"{sha}^{{commit}}" for sha in unique) + "\n",
    )
    if run.returncode != 0:
        return set()
    lines = run.stdout.splitlines()
    if len(lines) != len(unique):
        return set()
    return {
        sha for sha, line in zip(unique, lines)
        if len(parts := line.split()) == 2 and parts[1] == "commit"
    }


def deployed_by(commit, head, base, ancestors=None, known_commits=None):
    """The commit that shows the deployed commit runs the PR whose head is head: head itself when the deployed commit
    contains it; else, when the PR branch only merged base since, the PR's newest own commit (not on base) once the
    deployed commit contains every one of them; "" when it runs none or only part of it (or this checkout lacks head).

    When ancestors (from git rev-list <commit>) is provided, ancestry hits return immediately without spawning git.
    When known_commits is provided (e.g. ancestors | git rev-list --all, plus batch-checked explicit --pr commits),
    heads absent from it return "" without calling git cat-file -e.
    """
    if ancestors is not None and head in ancestors:
        return head
    if known_commits is not None:
        if head not in known_commits:
            return ""
    elif git("cat-file", "-e", f"{head}^{{commit}}", check=False).returncode != 0:
        return ""
    if ancestors is None and git("merge-base", "--is-ancestor", head, commit, check=False).returncode == 0:
        return head
    if not base:
        return ""
    own = git("rev-list", "--no-merges", head, f"^{base}", check=False).stdout.split()
    missing = git("rev-list", "--no-merges", head, f"^{base}", f"^{commit}", check=False).stdout.split()
    return own[0] if own and not missing else ""


def gh_json(*args):
    """The GitHub CLI's JSON answer, None when it is not installed, not signed in or fails."""
    if not shutil.which("gh"):
        return None
    run = subprocess.run(["gh", *args], capture_output=True, text=True)
    if run.returncode != 0:
        print(f"deployed-commits: gh {args[0]} {args[1]}: {run.stderr.strip()[:200]}", file=sys.stderr)
        return None
    try:
        return json.loads(run.stdout or "null")
    except ValueError:
        return None


def pr_heads(repo, named, open_prs):
    """PR number → head sha: the ones named (by number, read with gh, or with their head) and the open ones."""
    heads = {}
    if open_prs:
        for pr in gh_json("pr", "list", "-R", repo, "--state", "open", "--limit", "1000", "--json", "number,headRefOid") or []:
            if isinstance(pr, dict) and pr.get("number") and pr.get("headRefOid"):
                heads[int(pr["number"])] = str(pr["headRefOid"]).lower()
    for spec in named:
        number, sep, sha = spec.partition("=")
        digits = number[1:] if number.startswith("#") else number
        if not re.fullmatch(r"[1-9][0-9]*", digits):
            sys.exit(f"deployed-commits: --pr {spec}: give <N> or <N>=<head sha>")
        if sep:
            sha = sha.strip().lower()
            if not re.fullmatch(r"[0-9a-f]{40}", sha):
                sys.exit(f"deployed-commits: --pr {spec}: give <N> or <N>=<head sha>")
        else:
            view = gh_json("pr", "view", digits, "-R", repo, "--json", "headRefOid")
            sha = str((view or {}).get("headRefOid", "") if isinstance(view, dict) else "").strip().lower()
            if not sha:
                print(f"deployed-commits: PR #{digits}: its head could not be read, left out", file=sys.stderr)
                continue
        heads[int(digits)] = sha
    return heads


def main():
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("--out", required=True, help=f"the file, or a directory to write {NAME} in")
    ap.add_argument("--commit", default="HEAD", help="the deployed commit (default HEAD)")
    ap.add_argument("--repo", default="", help="owner/name of the PRs (default: the origin remote's)")
    ap.add_argument("--max", type=int, default=3000, help="how many commits of its history to list")
    ap.add_argument("--pr", action="append", default=[], help="a PR the build contains: <N> or <N>=<head sha>")
    ap.add_argument("--no-open-prs", action="store_true", help="do not ask GitHub which open PRs it contains")
    ap.add_argument("--base", default="origin/main", help="the branch PRs go into, to tell a PR's own commits")
    ap.add_argument("--since", default=SINCE, help="leave out commits written before this time (ISO 8601; empty: keep all)")
    a = ap.parse_args()
    commit = git("rev-parse", "--verify", f"{a.commit}^{{commit}}").stdout.strip()
    repo = (a.repo or repo_of_remote()).strip().lower().removesuffix(".git")
    if not _valid_repo(repo):
        sys.exit("deployed-commits: no GitHub repository: give --repo <owner>/<name>")
    since = parse_since(a.since) if a.since else None
    log = []
    for line in git("log", f"--max-count={max(1, a.max)}", "--format=%H %at %s", commit).stdout.splitlines():
        sha, at, subject = (line.split(" ", 2) + [""])[:3]
        if since is None or int(at) >= since or not log:  # the deployed commit itself always comes first
            log.append(f"{sha} {subject}")
    listed = {line.split(" ", 1)[0] for line in log}
    # The upstream ref tip classifies a PR's own commits (rev-list head ^base). The "# base:" proof anchor is different:
    # it must be a commit the deployed build contains, so it is their merge-base. The ref can advance after the batch
    # froze its integration; its tip then is not an ancestor of the deployed commit and cannot be listed or anchored.
    base = git("rev-parse", "--verify", "--quiet", f"{a.base}^{{commit}}", check=False).stdout.strip()
    # The "# base:" proof anchor must itself be in the listed history. A criss-cross history can yield several
    # merge-bases; pick one the log lists, falling back to the first (the hub still verifies containment).
    candidates = git("merge-base", "--all", commit, a.base, check=False).stdout.split() if base else []
    anchor = next((s for s in candidates if s in listed), candidates[0] if candidates else base)
    named_heads = pr_heads(repo, a.pr, False)
    open_heads = pr_heads(repo, [], not a.no_open_prs)
    all_heads = {**open_heads, **named_heads}
    ancestors = set(git("rev-list", commit).stdout.splitlines())
    known_commits = set(ancestors)
    # On partial clones with many promisor packs, Git 2.43.0 stalls even on a single git cat-file --batch-check
    # for missing open-PR heads (with GIT_NO_LAZY_FETCH=1). Gate open PRs strictly on ancestors | rev-list --all;
    # that covers all refs across worktrees and skips only unreferenced/dangling local objects (which cannot come
    # from an unfetched open PR). Explicit --pr arguments not in those sets fall back to one batch-check call.
    if any(re.fullmatch(r"[0-9a-f]{40}", head) and head not in ancestors for head in all_heads.values()):
        all_refs_run = git("rev-list", "--all", check=False)
        if all_refs_run.returncode == 0:
            known_commits.update(all_refs_run.stdout.splitlines())
        unknown_named = [
            head for head in named_heads.values()
            if re.fullmatch(r"[0-9a-f]{40}", head) and head not in known_commits
        ]
        if unknown_named:
            known_commits.update(existing_commits(unknown_named))
    heads = {}
    for n, head in sorted(all_heads.items()):
        if re.fullmatch(r"[0-9a-f]{40}", head) and (sha := deployed_by(commit, head, base, ancestors, known_commits)):
            heads[n] = sha
    for n, sha in heads.items():
        if sha not in listed:  # older than the history listed: listed after it (its subject left out, it could name a
            log.append(f"{sha} (head of PR {n})")  # number), so the hub can check the PR line
            listed.add(sha)
    if anchor and anchor not in listed and anchor in ancestors:
        # The proof anchor is really contained by the deployed commit; keep it in the manifest even when it falls
        # outside the --max window (marker subject matches no PR pattern). Never append an anchor the build lacks:
        # the hub would otherwise read the marker as local proof of a commit that is not in the build.
        log.append(f"{anchor} (upstream base)")
        listed.add(anchor)
    out = os.path.join(a.out, NAME) if os.path.isdir(a.out) else a.out
    base_line = [f"# base: {anchor}"] if anchor else []
    text = "\n".join([HEADER, f"# repo: {repo}", *base_line,
                      *(f"# pr: {n} {sha}" for n, sha in heads.items()), *log]) + "\n"
    with open(out + ".new", "w", encoding="utf-8") as f:
        f.write(text)
    os.replace(out + ".new", out)
    prs = " ".join(f"#{n}" for n in heads) or "none"
    print(f"deployed-commits: {out}: {commit[:9]}, {len(log)} commits, PRs by head: {prs}")


if __name__ == "__main__":
    main()

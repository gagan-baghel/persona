#!/usr/bin/env python3
"""The allowances of the assistant root ratchet: the files and Service fields open PRs add to the root package
server/internal/assistant (docs/server/architecture.md "The assistant root package", #22545).

The ratchet, server/internal/archguard/assistant_root_test.go, holds the root package's counts to
server/internal/archguard/testdata/assistant_root.txt. The PRs open the day it landed keep their room through
assistant_root_pending.txt beside it: one row "<key> <ref> <name>" per file (src_files, test_files) or Service field
(service_fields) a PR adds, ref the PR's number, or issue-N for room an issue reserved. A row raises its key's limit by
one only while its name is in the tree. Rows only come off:

    python3 scripts/test/assistant_root_pending.py pending           # the rows the open PRs need now (gh, git, go)
    python3 scripts/test/assistant_root_pending.py pending --write   # the day the ratchet lands, on --base: both files
    python3 scripts/test/assistant_root_pending.py fold              # what fold --write would change (gh, go)
    python3 scripts/test/assistant_root_pending.py fold --write      # on a checkout of main: rows whose refs closed off

`pending` reads each open PR's head, fetched from origin by its commit (objects only), as name_freezes.py does, and a
draft whose head commit is more than --idle-days old is left out. A PR's files are the root .go files git finds added
between its merge base with --base and its head, or renamed or copied there from outside the root, that --base lacks.
Its fields are the fields declared in type Service
its head has that neither its merge base nor --base has. The archguard test reads them (-assistant-root-names) from the
root files the PR changed, at its head and at its merge base, with the types they lack read from this checkout, so
they are the names the ratchet counts. --write is for the day the ratchet lands (--base lacks the pending file) and
needs the checkout's root package to be --base's: it writes the rows found, keeps the issue-N rows, sets the cutoff to
the highest issue or PR number now, and sets the baseline to the checkout's counts. Run it right before the ratchet
merges: a root file that lands on --base in between is in neither the baseline nor a row, and fails main. Once the
file is on --base, `pending` only reports: a later PR gets a row only on request (#7891), if numbered at most the
cutoff.

`fold` keeps the cutoff and looks at each row's ref: a PR or issue still open keeps the row. Once every ref of a name has closed, the name's
rows come off, and if the tree has the name (its PR merged) the baseline takes it in: one more in the baseline, one row
less, so the limit stays. A name the tree lacks just comes off. Run it on an up-to-date checkout of main and send the
result as a PR of its own. scripts/ci/lower_baselines.py --only assistant-root lowers the numbers afterwards.
"""
import argparse
from datetime import date
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

sys.path.insert(0, str(Path(__file__).resolve().parent))
import name_freezes  # noqa: E402

ROOT = name_freezes.ROOT
ROOT_PKG = "server/internal/assistant/"
TESTDATA = "server/internal/archguard/testdata/"
BASELINE = TESTDATA + "assistant_root.txt"
PENDING = TESTDATA + "assistant_root_pending.txt"
SERVICE = ROOT_PKG + "service.go"
NAMED = ("src_files", "test_files", "service_fields")  # the keys a row can name, in the file's order
GO_NAMES = ["go", "test", "-count=1", "-run", "^TestAssistantRootNames$", "./internal/archguard", "-args"]

HEADER = """\
# Allowances of the assistant root ratchet (docs/server/architecture.md "The assistant root package"): one row
# "<key> <ref> <name>" per file or Service field a PR open the day the ratchet landed adds to server/internal/assistant
# (ref its number), or that an issue reserved (issue-N). A row raises its key's limit by one only while its name is in
# the tree. Rows come off: python3 scripts/test/assistant_root_pending.py fold --write. The only row added later is one
# a PR numbered at most the cutoff (the highest number the day the ratchet landed) was granted on request in #7891.
# Written by `pending --write` on {day}; drafts idle more than {idle} days left out."""

ROW = re.compile(r"^(src_files|test_files|service_fields)\s+([1-9][0-9]*|issue-[1-9][0-9]*)\s+(\S+)"
                 r"(?:\s+(grant-[1-9][0-9]*-[1-9][0-9]*))?\s*(?:#.*)?$")
CUTOFF = re.compile(r"^cutoff\s+([1-9][0-9]*)\s*(?:#.*)?$")
LATEST = "repos/{owner}/{repo}/issues?state=all&sort=created&direction=desc&per_page=1"  # PRs are issues too
COUNT = re.compile(r"(?m)^([a-z_]+)([ \t]+)([0-9]+)")


def in_root(path):
    """The file name of a .go file directly in the root package, else None."""
    if not path.startswith(ROOT_PKG) or not path.endswith(".go"):
        return None
    name = path[len(ROOT_PKG):]
    return None if "/" in name else name


def added_files(name_status):
    """The root .go files `git diff --name-status --find-renames` output adds: added, or renamed or copied into the
    root from outside it (a rename inside the root adds nothing)."""
    out = []
    for line in name_status.splitlines():
        parts = line.split("\t")
        status = parts[0][:1]
        if status == "A" and len(parts) == 2 and in_root(parts[1]):
            out.append(in_root(parts[1]))
        elif status in "RC" and len(parts) == 3 and in_root(parts[2]) and (status == "C" or not in_root(parts[1])):
            out.append(in_root(parts[2]))
    return out


def file_key(name):
    return "test_files" if name.endswith("_test.go") else "src_files"


def read_rows(text):
    """(rows, cutoff, problems): the pending file's rows as (key, ref, name) or (key, ref, name, grant), its cutoff (0 without one) and the lines
    that are neither."""
    rows, cutoff, problems = [], 0, []
    for number, raw in enumerate(text.splitlines(), 1):
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        match, cut = ROW.match(line), CUTOFF.match(line)
        if cut is not None and not cutoff:
            cutoff = int(cut.group(1))
        elif match is None:
            problems.append("line %d is not \"<key> <ref> <name>\" or the one \"cutoff <N>\": %r" % (number, raw))
        else:
            rows.append(tuple(g for g in match.groups() if g is not None))  # a grant is the optional 4th
    return rows, cutoff, problems


def sort_rows(rows):
    return sorted(set(rows), key=lambda r: (NAMED.index(r[0]), r[2], r[1]))


def compose(lead, cutoff, rows):
    """The pending file's text: its leading comment, the cutoff, then the rows, sorted by key, name and ref."""
    body = (["cutoff %d" % cutoff] if cutoff else []) + [" ".join(row) for row in sort_rows(rows)]
    return "\n".join(list(lead) + body) + "\n"


def lead_of(text):
    lead = []
    for raw in text.splitlines():
        if raw.strip() and not raw.strip().startswith("#"):
            break
        lead.append(raw)
    while lead and not lead[-1].strip():
        lead.pop()
    return lead


def read_baseline(text):
    """{key: count} of the baseline's text."""
    return {m.group(1): int(m.group(3)) for m in COUNT.finditer(text)}


def set_baseline(text, counts):
    """The baseline's text with the numbers of counts' keys set, its comments and layout kept."""
    def put(m):
        if m.group(1) not in counts:
            return m.group(0)
        old, new = m.group(3), str(counts[m.group(1)])
        return m.group(1) + m.group(2) + new + " " * max(0, len(old) - len(new))
    return COUNT.sub(put, text)


def fold(rows, baseline, present, still_open):
    """(rows, baseline, report) after a fold. present is {(key, name)} the tree has; still_open says of a ref whether
    its PR or issue is open. A name whose refs have all closed comes off, and the baseline takes it in when the tree
    has it; a name with an open ref keeps the open refs' rows only, so the limit, which counts names, stays."""
    baseline = dict(baseline)
    kept, report = [], []
    by_name = {}
    for row in rows:
        by_name.setdefault((row[0], row[2]), []).append(row)
    for (key, name), group in sorted(by_name.items(), key=lambda kv: (NAMED.index(kv[0][0]), kv[0][1])):
        open_rows = [r for r in group if still_open(r[1])]
        if open_rows:
            kept += open_rows
            report += ["dropped %s (closed; another ref still open)" % " ".join(r[:3]) for r in group if r not in open_rows]
        elif (key, name) in present:
            baseline[key] = baseline.get(key, 0) + 1
            report.append("folded %s %s (%s): in the tree, %s %d" % (key, name, " ".join(r[1] for r in group), key,
                                                                    baseline[key]))
        else:
            report.append("dropped %s %s (%s): closed, not in the tree" % (key, name, " ".join(r[1] for r in group)))
    return sort_rows(kept), baseline, report


def go_names(work, trees):
    """({tree: {(key, name)}}, {key: count} of this checkout): the archguard test's names of each tree ({tree: {file
    name: text}}, written under work) and of the server's own root package."""
    os.makedirs(work, exist_ok=True)
    for tree, files in trees.items():
        os.makedirs(os.path.join(work, tree), exist_ok=True)
        for name, text in files.items():
            Path(work, tree, name).write_text(text)
    name_freezes.run(GO_NAMES + ["-assistant-root-names=" + os.path.abspath(work)], 900, cwd=ROOT / "server")
    names = {}
    for tree in list(trees) + ["self"]:
        path = Path(work, tree + ".names")
        names[tree] = {tuple(line.split(" ", 1)) for line in path.read_text().splitlines()} if path.exists() else None
    counts = {}
    for line in Path(work, "self.counts").read_text().splitlines():
        key, n = line.split()
        counts[key] = int(n)
    return names, counts


def changed_sources(name_status):
    """The paths of the root's non-test .go files `git diff --name-status` output has at the diff's new side."""
    out = []
    for line in name_status.splitlines():
        path = line.split("\t")[-1]
        if line[:1] != "D" and in_root(path) and not path.endswith("_test.go"):
            out.append(path)
    return out


def tree_at(revision, paths):
    """{file name: text} of the paths at revision (one it lacks is left out), with service.go always there."""
    files = {}
    for path in sorted(set(paths) | {SERVICE}):
        text = name_freezes.show(revision, path)
        if text is not None:
            files[in_root(path)] = text
    return files


def pending_rows(base, prs, idle_days, work, log=sys.stderr):
    """(rows, counts): the rows the counted open PRs need against base, and this checkout's counts (this checkout's
    root package is base's: root_drift)."""
    counted = name_freezes.counted(prs, ROOT_PKG, idle_days, log=log)
    name_freezes.fetch(counted)
    at_base = set(name_freezes.run(["git", "ls-tree", "--name-only", base, ROOT_PKG], 60).split())
    at_base = {in_root(p) for p in at_base if in_root(p)}
    rows, trees, touched = [], {}, []
    for pr in counted:
        mb = name_freezes.merge_base(pr.head, base)
        status = name_freezes.run(["git", "diff", "--name-status", "--find-renames", mb, pr.head, "--", ROOT_PKG], 120)
        files = [n for n in added_files(status) if n not in at_base]
        rows += [(file_key(n), str(pr.number), n) for n in files]
        sources = changed_sources(status)
        if sources:
            # Only the files the PR changed; the archguard test reads the types they lack from this checkout.
            trees["%d-head" % pr.number] = tree_at(pr.head, sources)
            trees["%d-base" % pr.number] = tree_at(mb, sources) or {"service.go": "package assistant\n"}
            touched.append(pr.number)
        print("#%d: %d root file(s) added, %d source file(s) changed" % (pr.number, len(files), len(sources)),
              file=log)
    names, counts = go_names(work, trees)
    fields = lambda tree: {n for k, n in names.get(tree) or () if k == "service_fields"}  # noqa: E731
    for number in touched:
        added = fields("%d-head" % number) - fields("%d-base" % number) - fields("self")
        rows += [("service_fields", str(number), n) for n in sorted(added)]
    return sort_rows(rows), counts


def root_drift(base):
    """The root .go files this checkout's working tree has other than base has them: changed, added, gone, or not
    tracked. `pending --write` sets the baseline from the checkout and the rows from base, so they must be one tree."""
    changed = name_freezes.run(["git", "diff", "--name-only", "--no-renames", base, "--", ROOT_PKG], 120).split()
    loose = name_freezes.run(["git", "ls-files", "--others", "--exclude-standard", "--full-name", "--", ROOT_PKG],
                             60).split()
    return sorted({in_root(p) for p in changed + loose if in_root(p)})


def latest_number():
    """The highest issue or PR number now."""
    return int(name_freezes.run(["gh", "api", LATEST, "--jq", ".[0].number"], 60, tries=3).strip())


def issue_open(number):
    out = name_freezes.run(["gh", "issue", "view", str(number), "--json", "state", "--jq", ".state"], 60, tries=3)
    return out.strip() == "OPEN"


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    sub = parser.add_subparsers(dest="command", required=True)
    cmd = sub.add_parser("pending", help="the rows the open PRs need")
    cmd.add_argument("--base", default="origin/main", help="what the PRs' additions are counted against")
    cmd.add_argument("--idle-days", type=int, default=14, help="a draft whose head commit is older is left out")
    cmd.add_argument("--write", action="store_true", help="the day the ratchet lands: rewrite both files")
    cmd = sub.add_parser("fold", help="take landed rows into the baseline, drop closed ones")
    cmd.add_argument("--base", default="origin/main", help="--write needs HEAD to be this commit")
    cmd.add_argument("--write", action="store_true", help="rewrite both files (on a checkout of --base)")
    args = parser.parse_args(argv)
    baseline_path, pending_path = ROOT / BASELINE, ROOT / PENDING
    text = pending_path.read_text() if pending_path.exists() else ""
    listed, cutoff, problems = read_rows(text)
    if problems:
        print("fix %s first:\n%s" % (PENDING, "\n".join(problems)), file=sys.stderr)
        return 1
    with tempfile.TemporaryDirectory(prefix="assistant-root-") as work:
        if args.command == "pending":
            base = name_freezes.run(["git", "rev-parse", "--verify", args.base + "^{commit}"], 60).strip()
            landed = name_freezes.on_base(base, PENDING)
            drift = root_drift(base) if args.write else []
            if drift:
                print("pending --write sets the baseline from this checkout and the rows from %s, but the checkout's "
                      "root package differs from it in %d file(s) (%s): rebase onto %s first" % (
                          args.base, len(drift), ", ".join(drift[:5]) + (" ..." if len(drift) > 5 else ""),
                          args.base), file=sys.stderr)
                return 1
            prs = name_freezes.open_prs([ROOT_PKG])
            rows, counts = pending_rows(base, prs, args.idle_days, os.path.join(work, "trees"))
            reserved = [r for r in listed if r[1].startswith("issue-")]
            rows = sort_rows(rows + reserved)
            print("== %d rows from %d PRs, %d reserved: %s" % (
                len(rows) - len(reserved), len({r[1] for r in rows} - {r[1] for r in reserved}), len(reserved),
                ", ".join("%s %d" % (k, sum(1 for r in rows if r[0] == k)) for k in NAMED)))
            for row in rows:
                print(" ".join(row))
            if not args.write:
                return 0
            if landed:
                print("%s is on %s already: rows only come off now (fold --write); a later PR gets none" % (
                    PENDING, args.base), file=sys.stderr)
                return 1
            cutoff = latest_number()
            pending_path.write_text(compose(HEADER.format(day=date.today().isoformat(), idle=args.idle_days)
                                            .splitlines(), cutoff, rows))
            baseline_path.write_text(set_baseline(baseline_path.read_text(), counts))
            print("%s: %d rows, cutoff %d; %s set to the counts now: %s" % (PENDING, len(rows), cutoff, BASELINE, " ".join(
                "%s %d" % kv for kv in sorted(counts.items()))), file=sys.stderr)
            return 0
        if args.write and name_freezes.run(["git", "rev-parse", "HEAD"], 60).strip() != name_freezes.run(
                ["git", "rev-parse", "--verify", args.base + "^{commit}"], 60).strip():
            print("fold --write takes the names in the working tree as landed: check out %s first" % args.base,
                  file=sys.stderr)
            return 1
        names, _ = go_names(os.path.join(work, "trees"), {})
        open_prs = {pr.number for pr in name_freezes.open_prs([])}
        issues = {}

        def still_open(ref):
            if ref.startswith("issue-"):
                if ref not in issues:
                    issues[ref] = issue_open(int(ref[len("issue-"):]))
                return issues[ref]
            return int(ref) in open_prs

        baseline_text = baseline_path.read_text()
        rows, baseline, report = fold(listed, read_baseline(baseline_text), names["self"], still_open)
        for line in report:
            print(line)
        print("== %d rows kept, %d off" % (len(rows), len(listed) - len(rows)))
        if not args.write or rows == sort_rows(listed):
            return 0
        pending_path.write_text(compose(lead_of(text), cutoff, rows))
        baseline_path.write_text(set_baseline(baseline_text, baseline))
        print("rewrote %s and %s" % (PENDING, BASELINE), file=sys.stderr)
        return 0


if __name__ == "__main__":
    sys.exit(main())

#!/usr/bin/env python3
"""Run archguard once. Only a failing test needs a comparison with the merge base."""
import argparse
from collections import Counter, defaultdict
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile


def failures(root, base, only=()):
    cmd = ["go", "test", "-json", "-count=1", "./internal/archguard/..."]
    if only:
        # Go splits -run at unescaped slashes. Match each subtest component exactly.
        names = sorted({name for _, name in only})
        cmd += ["-run", "|".join("/".join("^" + re.escape(part) + "$" for part in name.split("/"))
                                 for name in names)]
    result = subprocess.run(cmd, cwd=root / "server", env=dict(os.environ, CI_BASE_SHA=base),
                            stdout=subprocess.PIPE, text=True)
    if not result.returncode:
        return {}

    output = defaultdict(list)
    errors = defaultdict(Counter)
    tests, packages = set(), set()
    for line in result.stdout.splitlines():
        event = json.loads(line)
        pkg, test = event.get("Package"), event.get("Test")
        if "Output" in event:
            output[pkg, test].append(event["Output"])
        # Go 1.27 identifies the first line of each error separately from logs,
        # continuations (fix and rerun advice) and timing information.
        if event.get("OutputType") == "error":
            message = re.sub(r"^\s*.*?_test\.go:\d+: ", "", event["Output"]).replace(str(root) + "/", "")
            errors[pkg, test][message] += 1
        if event["Action"] == "fail":
            if test:
                tests.add((pkg, test))
            else:
                packages.add(pkg)
    if not tests or packages != {pkg for pkg, _ in tests}:
        # A build error or an interrupted test run cannot prove a pre-existing failure.
        for lines in output.values():
            print("".join(lines), end="", file=sys.stderr)
        raise RuntimeError("archguard did not report a complete set of named test failures")
    parents = {(pkg, name.rsplit("/", 1)[0]) for pkg, name in tests if "/" in name}
    return {key: (errors[key], "".join(output[key])) for key in tests if key not in parents or errors[key]}


def over_limit(test, message):
    """Match whole count diagnostics. Named additions and baseline edits stay literal."""
    # guardDiagnostic in server/internal/archguard/archguard_test.go cuts at ". FIX " and ". WHY ".
    # Go 1.27 marks only the resulting "Violated: ..." line as OutputType == "error".
    if test == "TestAssistantRootOnlyShrinks":
        match = re.fullmatch(
            r"Violated: RULE assistant-root-((?:test-)?files|fields|(?:src|test)-lines) internal/assistant "
            r"has ([0-9]+) ((?:source|test) (?:files|lines)|Service fields), above its limit ([0-9]+): "
            r"baseline [0-9]+ \+ [0-9]+ allowances in the tree; ([0-9]+) at the merge base\n?", message)
        if match:
            rule, actual, unit, limit, base = match.groups()
            metric = rule, unit, base
    elif test in ("TestRootPackageSizeOnlyShrinks/hub", "TestRootPackageSizeOnlyShrinks/node"):
        pkg = test.split("/")[1]
        match = re.fullmatch(
            rf"Violated: RULE {pkg}-root internal/{pkg} ((?:src|test)_(?:files|lines)) "
            r"is ([0-9]+), above its limit ([0-9]+)\n?", message)
        if match:
            metric, actual, limit = match.groups()
    elif test == "TestAssistantHostWidthOnlyShrinks":
        match = re.fullmatch(
            r"Violated: RULE assistant-host-width internal/assistant/([\w/]+'s Host|platform\.\w+) "
            r"declares ([0-9]+) methods, above the ([0-9]+) it may \(baseline [0-9]+; "
            r"([0-9]+) at the merge base\)\n?", message)
        if match:
            subject, actual, limit, base = match.groups()
            metric = subject, base
    else:
        return None
    if match and int(actual) > int(limit):
        return metric, int(actual), int(limit)


def inherited(test, before, head):
    added = head - before
    if not added:
        return True
    available = defaultdict(list)
    for message in (before - head).elements():
        old = over_limit(test, message)
        if old:
            metric, actual, limit = old
            available[metric].append((limit, actual))
    # Match largest counts first, spending the smallest compatible limit only once.
    needed = [over_limit(test, message) for message in added.elements()]
    if None in needed:
        return False
    for metric, actual, limit in sorted(needed, reverse=True):
        match = min((pair for pair in available[metric] if pair[0] >= limit and pair[1] >= actual), default=None)
        if match is None:
            return False
        available[metric].remove(match)
    return True


def check(root, base):
    head = failures(root, base)
    if not head:
        print("archguard passed on HEAD")
        return 0

    with tempfile.TemporaryDirectory(prefix="archguard-") as temp:
        tree = Path(temp) / "base"
        git = ["git", "-C", str(root), "-c", "core.hooksPath=" + os.devnull, "worktree"]
        subprocess.run([*git, "add", "--quiet", "--detach", str(tree), base], check=True)
        try:
            before = failures(tree, base, head)
        finally:
            subprocess.run([*git, "remove", "--force", str(tree)], check=True)

    new = False
    for key, (errors, log) in sorted(head.items()):
        name = " ".join(key)
        if key in before and inherited(key[1], before[key][0], errors):
            print(f"::warning::{name} already fails on the base")
        else:
            print(f"::error::{name} adds a failure on HEAD")
            new = True
        print(log, end="")
    return int(new)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", required=True)
    args = parser.parse_args()
    try:
        sys.exit(check(Path.cwd(), args.base))
    except (OSError, RuntimeError, subprocess.CalledProcessError, ValueError) as error:
        sys.exit(f"::error::Cannot compare archguard results: {error}")

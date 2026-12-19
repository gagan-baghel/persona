#!/usr/bin/env python3
"""Run Go guard suites once. Only failing tests need a comparison with the merge base."""
import argparse
from collections import Counter, defaultdict
from dataclasses import dataclass
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time


SERVER_MODULE_PREFIX = "github.com/nwverse/persona/server/"


@dataclass(frozen=True)
class Target:
    name: str
    packages: tuple
    run: str = ""
    tags: tuple = ()
    goflags: tuple = ()
    include_continuations: bool = False


ARCHGUARD_TARGET = Target(
    name="archguard",
    packages=("./internal/archguard/...",),
)

CROSS_CUTTING_TARGETS = (
    Target(
        name="whole-guards",
        packages=(
            "./internal/i18n",
            "./internal/lazyre",
            "./internal/tzguard",
            "./internal/hub/storeguard",
            "./plugins",
            "./internal/prompts",
            "./internal/mcptoolgolden",
            "./internal/extension/conformance",
            "./internal/assistant/tooltelemetry",
        ),
        include_continuations=True,
    ),
    Target(
        name="depguard",
        packages=(
            "./cmd/persona-hub",
            "./cmd/persona-manager",
            "./cmd/persona-node",
            "./internal/update",
            "./internal/upgrade",
            "./internal/hubcli",
        ),
        run=(
            "^(TestPersonaHubDoesNotLinkTheManager"
            "|TestPersonaManagerDoesNotLinkTheHub"
            "|TestPersonaNodeDoesNotLinkTheHubOrTheManager"
            "|TestOneBuild"
            "|TestPublishedHubPolicy"
            "|TestBridgePolicy.*"
            "|TestPreflightExportsCompiledDeclaration)$"
        ),
        include_continuations=True,
    ),
    Target(
        name="lark-inventory",
        packages=("./internal/modules/lark",),
        run="^TestLarkMigrationInventory$",
        include_continuations=True,
    ),
    Target(
        name="hub-guards",
        packages=("./internal/hub",),
        run=(
            "^(TestHubAnswersOnlyItsOwnRoutes"
            "|TestHubDoesNotImportTheManager"
            "|TestHubCallsNoModel"
            "|TestHubStoreStaysSmall"
            "|TestTheHubOpensNoneOfTheManagersFiles"
            "|TestGoldenMCPTools"
            "|TestNoWholeListMCPToolGoldens"
            "|TestRouteScopes"
            "|TestEveryExtensionRouteIsBounded)$"
        ),
        goflags=(
            "-gcflags=github.com/nwverse/persona/server/internal/hub=-dwarf=false",
            "-ldflags=-w",
        ),
        include_continuations=True,
    ),
    Target(
        name="assistant-prompt-guards",
        packages=("./internal/assistant",),
        tags=(
            "assistant_shard",
            "assistant_tools_prompts",
            "assistant_supervise",
            "assistant_approvals_asks",
        ),
        run=(
            "^(TestPromptSizeRatchet"
            "|TestSupervisionPolicySizeBudget"
            "|TestOutboundPromptsFitExistingBudget"
            "|TestGoldenSupervisionInstructions"
            "|TestGoldenMCPDiscoveryLanguages"
            "|TestGoldenAssistantClaudeMD"
            "|TestGoldenAssistantClaudeMDLanguage"
            "|TestGoldenMainHandoff"
            "|TestGoldenAssistantViewRepair"
            "|TestGoldenAssistantVisualReplies)$"
        ),
        goflags=(
            "-gcflags=github.com/nwverse/persona/server/internal/assistant=-dwarf=false",
            "-ldflags=-w",
        ),
        include_continuations=True,
    ),
)

SUITES = {
    "archguard": (ARCHGUARD_TARGET,),
    "cross-cutting": CROSS_CUTTING_TARGETS,
}


def _relative_package(pkg):
    if pkg == SERVER_MODULE_PREFIX[:-1]:
        return "."
    if pkg.startswith(SERVER_MODULE_PREFIX):
        return "./" + pkg[len(SERVER_MODULE_PREFIX):]
    return pkg


def _target_packages(root, target, only):
    if not only:
        return list(target.packages)
    # Narrow the base rerun to only the packages that actually failed on HEAD when they map cleanly to directories.
    server_dir = Path(root) / "server"
    narrowed = []
    for pkg in sorted({pkg for pkg, _ in only}):
        rel = _relative_package(pkg)
        if not rel.startswith("./") and rel != ".":
            return list(target.packages)
        pkg_dir = server_dir if rel == "." else server_dir / rel[2:]
        if pkg_dir.is_dir():
            narrowed.append(rel)
    return narrowed


def _exact_run_pattern(only):
    # Go splits -run at unescaped slashes. Match each subtest component exactly.
    names = sorted({name for _, name in only})
    return "|".join("/".join("^" + re.escape(part) + "$" for part in name.split("/"))
                    for name in names)


def failures(root, base, only=(), *, target=None, parallel=0):
    target = target or ARCHGUARD_TARGET
    packages = _target_packages(root, target, only)
    if only and not packages:
        # None of the packages that failed on HEAD exist on the merge base, so every failure is new.
        return {}

    cmd = ["go", "test", "-json", "-count=1", "-trimpath"]
    if parallel > 0:
        cmd += ["-p", str(parallel)]
    if target.tags:
        cmd += ["-tags", ",".join(target.tags)]
    if target.goflags:
        cmd += list(target.goflags)
    cmd += packages
    if only:
        cmd += ["-run", _exact_run_pattern(only)]
    elif target.run:
        cmd += ["-run", target.run]

    result = subprocess.run(cmd, cwd=Path(root) / "server", env=dict(os.environ, CI_BASE_SHA=base),
                            stdout=subprocess.PIPE, text=True)
    if not result.returncode:
        return {}

    output = defaultdict(list)
    errors = defaultdict(Counter)
    tests, packages_failed = set(), set()
    accepted_types = ("error", "error-continue") if target.include_continuations else ("error",)
    root_prefix = str(root) + "/"
    for line in result.stdout.splitlines():
        if not line.startswith("{"):
            continue
        event = json.loads(line)
        pkg, test = event.get("Package"), event.get("Test")
        if "Output" in event:
            output[pkg, test].append(event["Output"])
        # Go 1.27 identifies the first line of each error separately from logs,
        # continuations (fix and rerun advice) and timing information.
        # Non-archguard guards such as TestHardcodedChineseBaseline and TestDefaultIdentityPromptsUnchanged
        # emit a static first line and put each offending file or hash on error-continue lines, so targets
        # with include_continuations=True keep both types.
        if event.get("OutputType") in accepted_types:
            message = re.sub(r"^\s*.*?_test\.go:\d+: ", "", event["Output"]).replace(root_prefix, "")
            errors[pkg, test][message] += 1
        if event["Action"] == "fail":
            if test:
                tests.add((pkg, test))
            else:
                packages_failed.add(pkg)
    if not tests or packages_failed != {pkg for pkg, _ in tests}:
        # A build error or an interrupted test run cannot prove a pre-existing failure.
        for lines in output.values():
            print("".join(lines), end="", file=sys.stderr)
        raise RuntimeError(f"{target.name} did not report a complete set of named test failures")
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
    elif test == "TestPromptSizeRatchet":
        match = re.fullmatch(
            r"(\S+) grew from ([0-9]+) to ([0-9]+) bytes; .*\n?", message)
        if match:
            piece, limit, actual = match.groups()
            metric = ("prompt_size", piece)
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


def _run_target_failures(root, base, target, only=(), parallel=0):
    if target == ARCHGUARD_TARGET and parallel == 0:
        # Preserve the two/three-positional-argument call signature for callers and unit tests patching failures().
        return failures(root, base, only) if only else failures(root, base)
    return failures(root, base, only, target=target, parallel=parallel)


def check(root, base, *, suite="archguard", targets=None, parallel=0):
    selected = tuple(targets) if targets is not None else SUITES[suite]
    head_by_target = []
    for target in selected:
        started = time.monotonic()
        head = _run_target_failures(root, base, target, parallel=parallel)
        elapsed = time.monotonic() - started
        if head:
            head_by_target.append((target, head))
            if suite != "archguard" or len(selected) > 1:
                print(f"[{suite}] {target.name}: {len(head)} failing test(s) on HEAD ({elapsed:.1f}s); comparing with base")
        elif suite != "archguard" or len(selected) > 1:
            print(f"[{suite}] {target.name}: passed on HEAD ({elapsed:.1f}s)")

    if not head_by_target:
        if suite == "archguard" and targets is None:
            print("archguard passed on HEAD")
        else:
            print(f"{suite} passed on HEAD")
        return 0

    before_by_target = {}
    with tempfile.TemporaryDirectory(prefix=f"{suite}-") as temp:
        tree = Path(temp) / "base"
        git = ["git", "-C", str(root), "-c", "core.hooksPath=" + os.devnull, "worktree"]
        subprocess.run([*git, "add", "--quiet", "--detach", str(tree), base], check=True)
        try:
            for target, head in head_by_target:
                before_by_target[target.name] = _run_target_failures(tree, base, target, head, parallel=parallel)
        finally:
            subprocess.run([*git, "remove", "--force", str(tree)], check=True)

    new = False
    for target, head in head_by_target:
        before = before_by_target[target.name]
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
    parser.add_argument("--suite", choices=tuple(SUITES), default="archguard")
    parser.add_argument("--parallel", type=int, default=0,
                        help="optional go test -p value (0 leaves Go's default)")
    args = parser.parse_args()
    try:
        sys.exit(check(Path.cwd(), args.base, suite=args.suite, parallel=args.parallel))
    except (OSError, RuntimeError, subprocess.CalledProcessError, ValueError) as error:
        sys.exit(f"::error::Cannot compare {args.suite} results: {error}")

#!/usr/bin/env python3
"""Pass a UI test run's result bundle only when every test in it ran and passed: skips are not passes (#24082).

A UI test class that does not find its mock hub (its environment variable, `UITestHub`) skips every test, and
xcodebuild still ends with TEST SUCCEEDED. This reads the bundle and refuses that run, naming each skipped test.
`--allow-skip Class/test` lets a test skip on purpose (one that needs another fixture than this run's).

    apple_ui_result.py <bundle.xcresult> [--allow-skip Class/test ...]

Last line: apple-ui: PASS|FAIL <bundle>: …; exit 0 only on PASS.
"""
import argparse
from pathlib import Path
import sys

# The repository's strict xcresulttool test-tree reader, as scripts/ci/apple_result.py uses it. Only the trusted
# repository directory is added, so this also works under python -I.
sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "app"))
from perf_report import statuses  # noqa: E402


def verdict(found, allowed):
    """(ok, line) for {test id: result}; `allowed` holds ids that may skip ("Class/test()")."""
    if not found:
        return False, "no test ran"
    failed = sorted(t for t, r in found.items() if r == "Failed")
    skipped = sorted(t for t, r in found.items() if r == "Skipped" and t not in allowed)
    other = sorted(t for t, r in found.items() if r not in ("Passed", "Failed", "Skipped", "Expected Failure"))
    passed = sum(1 for r in found.values() if r == "Passed")
    problems = []
    if failed:
        problems.append(f"{len(failed)} failed: " + ", ".join(failed))
    if skipped:
        problems.append(f"{len(skipped)} skipped (skips are not passes; a class without its hub variable skips "
                        "every test): " + ", ".join(skipped))
    if other:
        problems.append(f"{len(other)} with no result: " + ", ".join(other))
    if problems:
        return False, "; ".join(problems)
    allowed_skips = sum(1 for t, r in found.items() if r == "Skipped")
    return True, f"{passed} passed" + (f", {allowed_skips} allowed to skip" if allowed_skips else "") + ", none skipped otherwise"


def normalize(test):
    return test.removesuffix("()") + "()"


def main(argv=None, runner=None):
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("bundle", type=Path)
    parser.add_argument("--allow-skip", action="append", default=[], metavar="Class/test")
    args = parser.parse_args(argv)
    found, state = statuses(args.bundle, runner)
    if state.get("status") != "ok":
        print(f"apple-ui: FAIL {args.bundle.name}: could not read the bundle: {state.get('error') or state.get('stderr', '')}")
        return 1
    ok, line = verdict(found, {normalize(t) for t in args.allow_skip})
    print(f"apple-ui: {'PASS' if ok else 'FAIL'} {args.bundle.name}: {line}")
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())

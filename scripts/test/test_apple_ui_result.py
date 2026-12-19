#!/usr/bin/env python3
"""scripts/ci/apple_ui_result.py: a UI test run passes only when every test ran and passed (#24082)."""
import contextlib
import io
import json
from pathlib import Path
import subprocess
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ci"))
import apple_ui_result  # noqa: E402


def bundle(results):
    """A fake xcresulttool for one bundle: {"Class/test()": "Passed" | "Failed" | "Skipped" | …}."""
    cases = [{"nodeType": "Test Case", "nodeIdentifier": t, "result": r} for t, r in results.items()]
    tree = {"testNodes": [{"nodeType": "Test Plan", "children": [{"nodeType": "Unit test bundle", "children": cases}]}]}

    def runner(command, **_):
        return subprocess.CompletedProcess(command, 0, stdout=json.dumps(tree), stderr="")
    return runner


def run(results, *extra):
    out = io.StringIO()
    with contextlib.redirect_stdout(out):
        code = apple_ui_result.main(["Run.xcresult", *extra], runner=bundle(results))
    return code, out.getvalue().strip().splitlines()[-1]


class AppleUIResultTests(unittest.TestCase):
    def test_every_test_passed_passes(self):
        code, line = run({"AgentsListTests/testA()": "Passed", "AgentsListTests/testB()": "Passed"})
        self.assertEqual(code, 0, line)
        self.assertTrue(line.startswith("apple-ui: PASS Run.xcresult: 2 passed"), line)

    def test_a_class_that_skipped_everything_fails(self):
        # The case #24082 is about: the wrong hub variable, every test skipped, and xcodebuild says TEST SUCCEEDED.
        code, line = run({"AgentsListTests/testA()": "Skipped", "AgentsListTests/testB()": "Skipped"})
        self.assertEqual(code, 1, line)
        self.assertIn("2 skipped", line)
        self.assertIn("AgentsListTests/testA()", line)

    def test_one_skip_among_passes_fails(self):
        code, line = run({"A/testA()": "Passed", "A/testB()": "Skipped"})
        self.assertEqual(code, 1, line)
        self.assertIn("1 skipped", line)

    def test_an_allowed_skip_passes_and_is_counted(self):
        code, line = run({"A/testA()": "Passed", "A/testB()": "Skipped"}, "--allow-skip", "A/testB")
        self.assertEqual(code, 0, line)
        self.assertIn("1 allowed to skip", line)

    def test_a_failure_fails(self):
        code, line = run({"A/testA()": "Failed", "A/testB()": "Passed"})
        self.assertEqual(code, 1, line)
        self.assertIn("1 failed: A/testA()", line)

    def test_no_test_at_all_fails(self):
        # The shared reader refuses a bundle with no test cases before the verdict sees it.
        code, line = run({})
        self.assertEqual(code, 1, line)
        self.assertIn("no test cases", line)

    def test_an_unreadable_bundle_fails(self):
        def broken(command, **_):
            return subprocess.CompletedProcess(command, 64, stdout="", stderr="no such bundle")
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            code = apple_ui_result.main(["Gone.xcresult"], runner=broken)
        self.assertEqual(code, 1)
        self.assertIn("apple-ui: FAIL Gone.xcresult: could not read the bundle", out.getvalue())


if __name__ == "__main__":
    unittest.main()

#!/usr/bin/env python3
"""The module e2e gate's console-error allowlist must cover the expected 409s of the computer-less test hub.

The gate's test hub writes ``"machines": []`` and runs with ``PERSONA_LOCAL_NODE=0``, so computer-bound assistant
resources answer 409: ``/api/v1/assistant/memory`` (the long-standing exemption) and ``GET /api/v1/skills``
(``serveSkills`` answers ``409 hub-skills.no_assistant_machine``; the contract is pinned by
``server/internal/hub/skills_test.go``). The web renders both refusals as an in-page state (the memory panel and
``SkillsGroup``'s failed row with Retry), but Chrome still logs ``Failed to load resource ... 409``, which
``web/e2e/module-gate.mjs`` counts unless ``IGNORE_CONSOLE`` filters the line. This test pins the narrow patterns to
the exact console lines the browser records (#22032).

  python3 scripts/test/test_module_e2e_console.py
"""
import importlib.util
import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
GATE = ROOT / "scripts" / "ci" / "module-e2e.py"

_spec = importlib.util.spec_from_file_location("module_e2e_gate", GATE)
gate = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(gate)


def console_line(path, status=409, port=43127):
    # The exact shape web/e2e/module-gate.mjs pushes: `console: ${m.text()} @ ${m.location()?.url}`.
    return (f"console: Failed to load resource: the server responded with a status of {status} (Conflict) "
            f"@ http://127.0.0.1:{port}{path}")


class ModuleE2EConsoleIgnoreTest(unittest.TestCase):
    def test_skills_409_is_ignored_for_test_hub(self):
        line = console_line("/api/v1/skills")
        self.assertTrue(
            any(re.search(pattern, line) for pattern in gate.IGNORE_CONSOLE["test"]),
            f"the computer-less hub's /api/v1/skills 409 must be exempted: {line}",
        )

    def test_memory_409_still_ignored(self):
        line = console_line("/api/v1/assistant/memory?view=cards")
        self.assertTrue(any(re.search(pattern, line) for pattern in gate.IGNORE_CONSOLE["test"]))

    def test_unrelated_409_is_not_blanket_ignored(self):
        # The exemption stays narrow: an unexpected 409 on another endpoint still fails the gate.
        line = console_line("/api/v1/some-other-resource")
        self.assertFalse(any(re.search(pattern, line) for pattern in gate.IGNORE_CONSOLE["test"]))

    def test_patterns_compile(self):
        # module-gate.mjs compiles every pattern with `new RegExp(p)`; the patterns here are a compatible subset.
        for patterns in gate.IGNORE_CONSOLE.values():
            for pattern in patterns:
                re.compile(pattern)


if __name__ == "__main__":
    unittest.main()

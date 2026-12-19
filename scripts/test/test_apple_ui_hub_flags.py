#!/usr/bin/env python3
"""A UI test class that reads two or more hub variables of its own declares each one's mock flags (#26548).

Each such variable is a scripts/mock/mock_hub.py started with its own MOCK_* flags. A run that starts the mocks itself
(the nightly UI run) can serve the class only when every variable says which: through `UITestHub.url("<VAR>",
flags: "<MOCK_* flags>")` (no flags: the plain mock), or a `"<VAR>": "<flags>"` entry in a table a helper reads (the
classes' `hubFlags`). Not counted: PERSONA_MOCK_HUB (the shared default), a variable's _CONTROL beside its _HUB (one mock
and its control port), and a class that only takes screenshots (its setUp skips unless a *_SHOTS switch is set). A
variable no mock can serve says so in its file: `// hub-undeclared: <VAR> <why>`.

    python3 scripts/test/test_apple_ui_hub_flags.py
"""
from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parents[2]
UI_TESTS = ROOT / "apple" / "PersonaUITests"
HUB = re.compile(r'"(PERSONA_[A-Z0-9_]+_(?:HUB|CONTROL))"')
CALL = re.compile(r'UITestHub\.url\(\s*"(PERSONA_[A-Z0-9_]+)"')
TABLE = re.compile(r'"(PERSONA_[A-Z0-9_]+_(?:HUB|CONTROL))"\s*:\s*"')
MARK = re.compile(r"//\s*hub-undeclared:\s*(PERSONA_[A-Z0-9_]+)")
SHOTS_ONLY = re.compile(r"override\s+func\s+setUp\w*\([^)]*\)[^{]*\{(?:[^\n]*\n){0,6}?[^\n]*XCTSkip\([^)\n]*(?:screenshots only|_SHOTS)")


def undeclared(text):
    """The hub variables a UI test file reads without declaring their flags (empty when it needs none)."""
    marked = set(MARK.findall(text))
    code = "\n".join(line for line in text.splitlines() if not line.lstrip().startswith("//"))
    read = set(HUB.findall(code)) - {"PERSONA_MOCK_HUB"}
    if len({re.sub(r"_(?:HUB|CONTROL)$", "", name) for name in read}) < 2 or SHOTS_ONLY.search(code):
        return []
    declared = set(CALL.findall(code)) | set(TABLE.findall(code))
    return sorted(name for name in read - declared - marked
                  if not (name.endswith("_CONTROL") and name[:-len("_CONTROL")] + "_HUB" in read))


class RepositoryTests(unittest.TestCase):
    def test_every_ui_test_class_declares_its_hubs_flags(self):
        missing = {path.relative_to(ROOT).as_posix(): names for path in sorted(UI_TESTS.rglob("*.swift"))
                   if (names := undeclared(path.read_text(errors="replace")))}
        self.assertEqual({}, missing, "these UI tests read two or more hub variables of their own without saying which "
                         "mock each needs: read each through UITestHub.url(\"<VAR>\", flags: \"<MOCK_* flags>\") or a "
                         "\"<VAR>\": \"<flags>\" table entry (scripts/test/test_apple_ui_hub_flags.py)")


class RuleTests(unittest.TestCase):
    TWO = 'let a = env["PERSONA_A_HUB"]\nlet b = env["PERSONA_B_HUB"]\n'

    def test_two_undeclared_hubs_are_named(self):
        self.assertEqual(undeclared(self.TWO), ["PERSONA_A_HUB", "PERSONA_B_HUB"])

    def test_a_call_or_a_table_entry_declares_a_hub(self):
        text = ('let a = try UITestHub.url("PERSONA_A_HUB", flags: "MOCK_X=1")\n'
                'private static let hubFlags = ["PERSONA_B_HUB": ""]\nlet b = try hub("PERSONA_B_HUB")\n')
        self.assertEqual(undeclared(text), [])
        self.assertEqual(undeclared('let a = try UITestHub.url("PERSONA_A_HUB")\nlet b = env["PERSONA_B_HUB"]\n'),
                         ["PERSONA_B_HUB"])

    def test_one_hub_of_its_own_the_shared_one_or_a_control_port_needs_nothing(self):
        self.assertEqual(undeclared('let a = env["PERSONA_A_HUB"]\nlet m = env["PERSONA_MOCK_HUB"]\n'), [])
        self.assertEqual(undeclared('let a = env["PERSONA_A_HUB"]\nlet c = env["PERSONA_A_CONTROL"]\n'), [])

    def test_a_comment_is_not_a_read_and_a_mark_excuses_one_hub(self):
        self.assertEqual(undeclared('/// "PERSONA_A_HUB" and "PERSONA_B_HUB"\n'), [])
        self.assertEqual(undeclared('// hub-undeclared: PERSONA_B_HUB no mock serves it\n' + self.TWO), ["PERSONA_A_HUB"])

    def test_a_screenshots_only_class_needs_nothing(self):
        text = ('override func setUpWithError() throws {\n    guard env["PERSONA_X_SHOTS"] == "1" else {\n'
                '        throw XCTSkip("screenshots only")\n    }\n}\n' + self.TWO)
        self.assertEqual(undeclared(text), [])


if __name__ == "__main__":
    unittest.main()

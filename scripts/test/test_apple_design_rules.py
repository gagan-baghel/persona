#!/usr/bin/env python3
"""Apple design-system and UI-test rules, read from the Swift sources so they run on any machine (#22564).

Hard rules (no baseline; main has none):
  direct-glass       `.glassEffect(` and `.buttonStyle(.glass…)` only in the design system's own files (GLASS_FILES):
                     pages go through `.surface(…)` and `.themedButton(…)` (docs/design/DESIGN_SYSTEM.md 1.2 rule 5).
  app-style-branch   no `switch AppStyle.current` and no `AppStyle.current ==` / `!=` outside apple/Shared/Design: a
                     style's differences live in its `ComponentSpec`, read through `StyleSpec.current`.
  unpinned-launch    every UI-test launch pins a style: `launchPinned()`, or a file that passes `-ui.style` itself; a
                     `.launch()` of another app (`XCUIApplication(bundleIdentifier:)`) has no style to pin. The same scan
                     as PersonaTests' `UITestStyleTests`, without a Mac.

Ratchets (per-file counts in apple_design_rules_baseline.json may stay or fall, never rise; a file with no entry starts
at zero):
  secure-field       `SecureField(` outside `apple/Persona/DesignSystem/SecretEntry.swift`: tokens and keys use
                     `SecretField` (docs/lessons/ios.md, "SecureField").
  app-style-read     `AppStyle.current` outside apple/Shared/Design and apple/Persona/DesignSystem: pages read
                     `StyleSpec.current`; only design-system components choose BeautifulUI's.
  launch-persona     `.launchPersona(` in the UI tests: launch with `launchPinned()`, which also pins the screenshot
                     banner (`UITestStyle.swift`).

Comments are ignored. This is a portable count ratchet (docs/operations/testing.md, "Count ratchets"):
  python3 scripts/test/test_apple_design_rules.py            run the check (unittest)
  python3 scripts/test/test_apple_design_rules.py --update   lower the baseline to the current counts
  python3 scripts/test/test_apple_design_rules.py --list     print every finding, file:line rule
"""
from collections import Counter
import functools
import json
from pathlib import Path
import re
import sys
import unittest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts" / "i18n"))
import apple_comments  # noqa: E402

BASELINE = Path(__file__).resolve().with_name("apple_design_rules_baseline.json")

GLASS_FILES = {
    "apple/Persona/DesignSystem/Styling.swift",
    "apple/Persona/DesignSystem/SystemCompat.swift",
    "apple/Vision/Compat/SwiftUICompat.swift",
}
SECRET_ENTRY = "apple/Persona/DesignSystem/SecretEntry.swift"
STYLE_HOME = ("apple/Shared/Design/",)
DESIGN_LAYER = ("apple/Shared/Design/", "apple/Persona/DesignSystem/")
UI_TESTS = "apple/PersonaUITests/"
UI_TEST_STYLE = "apple/PersonaUITests/UITestStyle.swift"

GLASS = re.compile(r"\.\s*glassEffect\s*\(|\bbuttonStyle\s*\(\s*\.glass(?:Prominent)?\b")
STYLE_BRANCH = re.compile(r"\bswitch\s+AppStyle\s*\.\s*current\b|\bAppStyle\s*\.\s*current\s*(?:==|!=|~=)")
STYLE_READ = re.compile(r"\bAppStyle\s*\.\s*current\b")
SECURE_FIELD = re.compile(r"\bSecureField\s*\(")
LAUNCH_PERSONA = re.compile(r"\.\s*launchPersona\s*\(")
LAUNCH = re.compile(r"\.\s*(?:launch|launchPersona)\s*\(\s*\)")
OTHER_APP = re.compile(r"\blet\s+(\w+)\s*=\s*XCUIApplication\s*\(\s*bundleIdentifier\s*:")

HARD = ("direct-glass", "app-style-branch", "unpinned-launch")
RATCHETED = ("secure-field", "app-style-read", "launch-persona")


def blank_comments(src):
    """The source with its comments blanked out, lines kept."""
    out = list(src)
    for start, end in apple_comments.c_comments(src):
        for i in range(start, end):
            if out[i] != "\n":
                out[i] = " "
    return "".join(out)


def findings(rel, src):
    """(rule, line) for each finding in one Swift file at `rel` (a path under the repository root, with `/`)."""
    code = blank_comments(src)

    def lines(pattern):
        return [code.count("\n", 0, m.start()) + 1 for m in pattern.finditer(code)]

    found = []
    if rel.startswith(UI_TESTS) or is_test(rel):
        return ui_test_findings(rel, src, code, lines) if rel.startswith(UI_TESTS) else []
    if rel not in GLASS_FILES:
        found += [("direct-glass", n) for n in lines(GLASS)]
    if not rel.startswith(STYLE_HOME):
        found += [("app-style-branch", n) for n in lines(STYLE_BRANCH)]
    if not rel.startswith(DESIGN_LAYER):
        found += [("app-style-read", n) for n in lines(STYLE_READ)]
    if rel != SECRET_ENTRY:
        found += [("secure-field", n) for n in lines(SECURE_FIELD)]
    return sorted(found, key=lambda x: (x[1], x[0]))


def is_test(rel):
    """A test target or test tooling: the app-code rules do not apply (it ships nothing)."""
    return any(part.endswith("Tests") or part == "verify" for part in rel.split("/")[1:-1])


def ui_test_findings(rel, src, code, lines):
    if rel == UI_TEST_STYLE:
        return []
    found = [("launch-persona", n) for n in lines(LAUNCH_PERSONA)]
    if '"-ui.style"' not in src:
        others = OTHER_APP.findall(code)
        rows = code.splitlines()
        for n in lines(LAUNCH):
            if not any(re.search(rf"\b{re.escape(o)}\s*\.\s*launch\s*\(", rows[n - 1]) for o in others):
                found.append(("unpinned-launch", n))
    return sorted(found, key=lambda x: (x[1], x[0]))


def swift_files():
    for path in apple_comments.sources():
        p = Path(path)
        if p.suffix == ".swift":
            yield p.relative_to(ROOT).as_posix()


@functools.lru_cache(maxsize=1)
def scan():
    """({file: {rule: count}} for the ratcheted rules, [hard findings], [every finding as text])."""
    counts, hard, sites = {}, [], []
    for rel in swift_files():
        found = findings(rel, (ROOT / rel).read_text(encoding="utf-8", errors="replace"))
        ratcheted = Counter(rule for rule, _ in found if rule in RATCHETED)
        if ratcheted:
            counts[rel] = dict(sorted(ratcheted.items()))
        hard += [f"{rel}:{line} {rule}" for rule, line in found if rule in HARD]
        sites += [f"{rel}:{line} {rule}" for rule, line in found]
    return dict(sorted(counts.items())), tuple(hard), tuple(sites)


def load_baseline():
    return json.loads(BASELINE.read_text(encoding="utf-8")) if BASELINE.exists() else {}


def grown(counts, baseline):
    """Lines describing each file over its baseline."""
    out = []
    for f in sorted(counts):
        for rule, n in sorted(counts[f].items()):
            w = baseline.get(f, {}).get(rule, 0)
            if n > w:
                out.append(f"{f}: {rule} {w} -> {n}")
    return out


def update():
    counts, _, _ = scan()
    up = grown(counts, load_baseline())
    if up:
        print("refusing to raise the baseline (take the new uses out):")
        print("\n".join(up))
        return 1
    BASELINE.write_text(json.dumps(counts, indent=1, ensure_ascii=False) + "\n", encoding="utf-8")
    totals = Counter()
    for rules in counts.values():
        totals.update(rules)
    print("apple design rules baseline: " + ", ".join(f"{r} {totals[r]}" for r in RATCHETED))
    return 0


MESSAGES = {
    "direct-glass": "go through `.surface(…)` / `.themedButton(…)`; glass is drawn only in the design system's files",
    "app-style-branch": "read the style's differences from `StyleSpec.current` (its ComponentSpec), never branch on AppStyle",
    "unpinned-launch": "launch with `app.launchPinned()` (or pass `-ui.style` in a test about one style)",
    "secure-field": "use `SecretField` (apple/Persona/DesignSystem/SecretEntry.swift), never `SecureField`",
    "app-style-read": "read `StyleSpec.current`; only design-system components choose by AppStyle",
    "launch-persona": "launch with `app.launchPinned()`, not `launchPersona()`",
}


class AppleDesignRuleTests(unittest.TestCase):
    def test_hard_rules_hold(self):
        _, hard, _ = scan()
        self.assertEqual(list(hard), [], "\n".join(f"{r}: {m}" for r, m in MESSAGES.items() if r in HARD))

    def test_no_file_grows_its_counts(self):
        counts, _, _ = scan()
        self.assertEqual(grown(counts, load_baseline()), [],
                         "\n".join(f"{r}: {m}" for r, m in MESSAGES.items() if r in RATCHETED))

    def test_allowed_files_exist(self):
        for rel in sorted(GLASS_FILES | {SECRET_ENTRY, UI_TEST_STYLE}):
            self.assertTrue((ROOT / rel).is_file(), f"{rel} moved: update the allow-list in this file")

    def test_glass(self):
        page = "apple/Persona/Views/X.swift"
        self.assertEqual(findings(page, "content.glassEffect(.clear, in: shape)"), [("direct-glass", 1)])
        self.assertEqual(findings(page, "x\nButton(\"a\") {}.buttonStyle(.glassProminent)"), [("direct-glass", 2)])
        self.assertEqual(findings(page, "Button(\"a\") {}.buttonStyle(.glass)"), [("direct-glass", 1)])
        self.assertEqual(findings(page, "// .glassEffect(.clear)\nButton(\"a\") {}.themedButton()"), [])
        self.assertEqual(findings(page, "Button(\"a\") {}.buttonStyle(.glassy)"), [])
        self.assertEqual(findings("apple/Persona/DesignSystem/Styling.swift", "content.glassEffect(glass, in: s)"), [])

    def test_app_style(self):
        page = "apple/Persona/Views/X.swift"
        self.assertEqual(findings(page, "switch AppStyle.current {"),
                         [("app-style-branch", 1), ("app-style-read", 1)])
        self.assertEqual(findings(page, "if AppStyle.current == .clay {}"),
                         [("app-style-branch", 1), ("app-style-read", 1)])
        self.assertEqual(findings(page, "let b = AppStyle.current.usesBeautifulUI"), [("app-style-read", 1)])
        self.assertEqual(findings(page, "let s = StyleSpec.current.radius // AppStyle.current"), [])
        self.assertEqual(findings("apple/Persona/DesignSystem/Toasts.swift", "if AppStyle.current.usesBeautifulUI {}"), [])
        self.assertEqual(findings("apple/Persona/DesignSystem/Toasts.swift", "if AppStyle.current != .glass {}"),
                         [("app-style-branch", 1)])
        self.assertEqual(findings("apple/Shared/Design/Theme.swift", "switch AppStyle.current {"), [])

    def test_secure_field(self):
        self.assertEqual(findings("apple/Persona/Views/X.swift", "SecureField(\"Key\", text: $k)"), [("secure-field", 1)])
        self.assertEqual(findings(SECRET_ENTRY, "SecureField(title, text: $text)"), [])
        self.assertEqual(findings("apple/Persona/Views/X.swift", "SecretField(\"Key\", text: $k)"), [])

    def test_ui_test_launches(self):
        t = "apple/PersonaUITests/XTests.swift"
        self.assertEqual(findings(t, "app.launchPinned()"), [])
        self.assertEqual(findings(t, "app.launch()"), [("unpinned-launch", 1)])
        self.assertEqual(findings(t, "app.launchPersona()"), [("launch-persona", 1), ("unpinned-launch", 1)])
        self.assertEqual(findings(t, 'app.launchArguments += ["-ui.style", "clay"]\napp.launchPersona()'),
                         [("launch-persona", 2)])
        self.assertEqual(findings(t, 'let settings = XCUIApplication(bundleIdentifier: "com.apple.Preferences")\n'
                                     "settings.launch()"), [])
        self.assertEqual(findings(t, "// app.launch()\napp.launchPinned(navigation: false)"), [])
        self.assertEqual(findings(UI_TEST_STYLE, "launchPersona(navigation: navigation)\nlaunch()"), [])
        self.assertEqual(findings("apple/Persona/App/X.swift", "app.launch()"), [])
        self.assertEqual(findings("apple/PersonaTests/XTests.swift", "SecureField(\"k\", text: $k)\nAppStyle.current"), [])

    def test_grown(self):
        self.assertEqual(grown({"a": {"x": 2}}, {"a": {"x": 1}}), ["a: x 1 -> 2"])
        self.assertEqual(grown({"b": {"x": 1}}, {}), ["b: x 0 -> 1"])
        self.assertEqual(grown({}, {"a": {"x": 1}}), [])
        self.assertEqual(grown({"a": {"x": 1}}, {"a": {"x": 3}}), [])


if __name__ == "__main__":
    if sys.argv[1:] == ["--update"]:
        sys.exit(update())
    if sys.argv[1:] == ["--list"]:
        print("\n".join(scan()[2]))
        sys.exit(0)
    unittest.main()

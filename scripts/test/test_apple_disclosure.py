#!/usr/bin/env python3
"""The iPhone app folds one way (docs/design/DESIGN_SYSTEM.md 3.10.1, #23900, #28185): the shared fold in
apple/Persona/DesignSystem/Disclosure.swift. `DisclosureButton` / `DisclosureLabel` / `FoldToggle` say one of four
kinds' words (Show Full Text, Show All N, Details, Original), and `DisclosureSection` is a header that names its
section, in place of the system `DisclosureGroup`.

This reports, in apple/Persona, the two shapes a hand-written fold takes:

- the system `DisclosureGroup`;
- a control's visible words switching between an open and a closed word with its state
  (`open ? "Show Less" : "Show All"`, `expanded ? "Collapse" : "Expand"`).

It goes by shape, with no list of places, so it leaves alone what 3.10.1 says the iPhone's fold rules don't cover:

- a VoiceOver action, label or hint (`.accessibility…`) that names what a shared chevron does;
- a way to unfold that is a cell of a grid (a `LazyVGrid`, `LazyHGrid` or `Grid` in the same type);
- a summary row that previews its items' names and a control that goes somewhere first: neither switches its
  words with a state;
- controls that are not folds: Expand All / Collapse All, Later, an info button, and a filter's bare Show / Hide
  (Unread's "N agent-introduced hidden · Show").

It does not look at chevrons (which way they point is the design system's and the screenshots' job). It is a report,
not a merge gate: run it with the other Apple checks. If it ever turns main red for a reason that has nothing to do
with folding, fix it on the spot or delete it.

  python3 scripts/test/test_apple_disclosure.py
"""
from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parents[2]
APP = ROOT / "apple" / "Persona"
SHARED = APP / "DesignSystem" / "Disclosure.swift"
HOW = ("fold with the shared fold in apple/Persona/DesignSystem/Disclosure.swift (DESIGN_SYSTEM.md 3.10.1): "
       "DisclosureButton / DisclosureLabel / FoldToggle with a DisclosureKind for the words, or DisclosureSection "
       "for a header that names its section")

GROUP = re.compile(r"\bDisclosureGroup\s*[({]")
# A fold's own words, as a literal or a localized key (a key may end in a " [Context]" note).
WORD = (r"(?:Show (?:All|More|Less|Fewer|First|Full Text)(?: \\\([^)]*\))?(?: [A-Z][A-Za-z]*)?"
        r"|Show \\\([^)]*\) More|\\\([^)]*\) More|Expand|Collapse"
        r"|Details|View Details|Show Details|Hide Details|See All|See More|See Less|Read More|Read Less)"
        r"(?: \[[^\]\"]*\])?")
LITERAL = r'(?:String\(localized:\s*)?"' + WORD + r'"'
SWITCH = re.compile(r"\?\s*" + LITERAL + r"[^:?\n]{0,60}?:\s*" + LITERAL)
GRID = re.compile(r"\b(?:LazyVGrid|LazyHGrid|Grid)\s*\(")
TYPE = re.compile(r"^(?:\s*(?:@\w+\s+)*(?:private |fileprivate |public |internal )?(?:final )?"
                  r"(?:struct|class|enum|extension|actor)\s)")
BLOCK = re.compile(r"/\*.*?\*/", re.S)


def without_comment(line: str) -> str:
    """The line up to a `//` that is not inside a string literal."""
    quoted = False
    i = 0
    while i < len(line):
        c = line[i]
        if c == "\\" and quoted:
            i += 2
            continue
        if c == '"':
            quoted = not quoted
        elif not quoted and line.startswith("//", i):
            return line[:i]
        i += 1
    return line


def code_lines(text: str) -> list[str]:
    """The lines with comments blanked (block comments keep their line breaks), so a doc comment naming a fold is fine."""
    text = BLOCK.sub(lambda m: "\n" * m.group(0).count("\n"), text)
    return [without_comment(line) for line in text.splitlines()]


def type_spans(lines: list[str]) -> list[tuple[int, int]]:
    """Each top-level type's lines (start, end), a type starting at a declaration in the first column."""
    starts = [i for i, line in enumerate(lines) if TYPE.match(line) and not line[:1].isspace()]
    return [(s, (starts[k + 1] if k + 1 < len(starts) else len(lines))) for k, s in enumerate(starts)]


def in_grid(lines: list[str], index: int) -> bool:
    """Whether the line is in a type that lays out a grid: a fold there is a cell of it."""
    for start, end in type_spans(lines):
        if start <= index < end:
            return any(GRID.search(line) for line in lines[start:end])
    return False


def offenders_in(text: str, name: str) -> list[str]:
    lines = code_lines(text)
    found = []
    for i, line in enumerate(lines):
        if GROUP.search(line):
            found.append(f"{name}:{i + 1}: the system DisclosureGroup")
        for m in SWITCH.finditer(line):
            if ".accessibility" in line[:m.start()]:
                continue
            if in_grid(lines, i):
                continue
            found.append(f"{name}:{i + 1}: words switching with the fold's state")
    return found


def offenders() -> list[str]:
    found = []
    for path in sorted(APP.rglob("*.swift")):
        if path == SHARED:
            continue
        found += offenders_in(path.read_text(encoding="utf-8"), path.relative_to(ROOT).as_posix())
    return found


class AppleDisclosureTest(unittest.TestCase):
    def test_the_app_folds_with_the_shared_fold(self):
        self.assertEqual(offenders(), [], HOW)

    def test_a_hand_written_fold_is_caught(self):
        def caught(swift):
            return offenders_in(swift, "x.swift")

        self.assertTrue(caught('Text(open ? String(localized: "Show Less") : String(localized: "Show All"))'))
        self.assertTrue(caught('Text(expanded ? "Collapse" : "Expand")'))
        self.assertTrue(caught('Text(all ? String(localized: "Show Less [Notes]") : String(localized: "Show \\(n) More"))'))
        self.assertTrue(caught('DisclosureGroup(isExpanded: $open) {'))
        self.assertTrue(caught('            DisclosureGroup("Source") {'))

    def test_what_3_10_1_leaves_out_is_not_caught(self):
        def caught(swift):
            return offenders_in(swift, "x.swift")

        self.assertFalse(caught('DisclosureSection(isExpanded: $open) {'))
        self.assertFalse(caught('DisclosureButton(kind: .details, open: open, identifier: "x") { open.toggle() }'))
        self.assertFalse(caught('.accessibilityAction(named: open ? String(localized: "Collapse") : String(localized: "Expand")) {'))
        self.assertFalse(caught('.accessibilityLabel(open ? "Collapse" : "Expand")'))
        self.assertFalse(caught('Label(all ? "Collapse All" : "Expand All", systemImage: icon)'))
        self.assertFalse(caught('Text(later ? "Later" : "Now")'))
        self.assertFalse(caught('Button(showing ? String(localized: "Hide") : String(localized: "Show")) {'))
        self.assertFalse(caught('// Text(open ? "Show Less" : "Show All")'))
        self.assertFalse(caught('/// a fold that says "Show All" / "Show Less"'))
        grid = ("struct Shelf: View {\n"
                "    var body: some View {\n"
                "        LazyVGrid(columns: columns) {\n"
                '            Text(isExpanded ? String(localized: "Collapse") : String(localized: "Expand"))\n'
                "        }\n"
                "    }\n"
                "}\n")
        self.assertFalse(caught(grid))
        row = grid.replace("LazyVGrid(columns: columns)", "VStack")
        self.assertTrue(caught(row))

    def test_a_url_is_not_a_comment(self):
        self.assertEqual(without_comment('let u = "https://example.com" // note'), 'let u = "https://example.com" ')


if __name__ == "__main__":
    unittest.main()

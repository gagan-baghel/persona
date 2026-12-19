"""Validate docs/feature-map.md without introducing a second metadata format.

A doc is cited by its section, `docs/x.md` ("Section"), resolved as scripts/test/test_doc_sections.py resolves quoted
section names; never by line number. Line numbers in the large docs moved every day while the map kept them: on
2026-12-06, 70 of the map's 127 doc anchors pointed at other text, and this test only noticed the one that fell on a
blank line.
"""
import ast
import json
from pathlib import Path
import re
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import test_doc_sections  # noqa: E402

ROOT = Path(__file__).resolve().parents[2]
DOC = ROOT / "docs/feature-map.md"
HEADER = [
    "Subsystem", "Capability", "Public entry", "Implementation", "Code",
    "Test evidence", "Deployment", "Known gap", "Next step",
]
# A code anchor: `path:Symbol` (see symbol_count). A line number (`path:12`, `path:12-14`) is refused: it moves.
REF = re.compile(r"^([A-Za-z0-9_+@./-]+\.[A-Za-z0-9]+):(.+)$")
LINE = re.compile(r"\d+(?:-\d+)?")
STATUS = {
    3: {"merged"},
    5: {"NOT_RUN", "PASS", "FAIL"},
    6: {"NOT_RUN", "deployed", "N/A"},
}


def cells(line):
    return [part.strip() for part in line.strip().strip("|").split("|")]


# A doc section, as the map writes it: `docs/x.md` ("Section").
DOC_SECTION = re.compile(r'`([A-Za-z0-9_+@./-]+\.md)` \("([^"]+)"\)')
# A doc cited by line, in backticks or in prose ("docs/x.md:19-21"): refused (name its section).
DOC_LINE = re.compile(r"(?<![A-Za-z0-9_+@./-])([A-Za-z0-9_+@./-]+\.md):(\d+(?:-\d+)?)")


# A code anchor names a declaration, per language: `path:Name`, `path:Type.Method` (a Go method; a method inside a class
# elsewhere), or for a JavaScript/TypeScript test `path:test("title")`. It must name exactly one declaration in the file.
def _patterns(ext, name):
    n = re.escape(name)
    if ext == "go":
        return [rf"^func\s+{n}\s*[\[(]", rf"^type\s+{n}\b", rf"^(?:var|const)\s+{n}\b", rf"^\t{n}\s+(?:=|[\w*\[])"]
    if ext == "py":
        return [rf"^\s*(?:async\s+)?def\s+{n}\b", rf"^\s*class\s+{n}\b", rf"^{n}\s*="]
    if ext in ("kt", "kts"):
        return [rf"\bfun\s+(?:<[^>]*>\s*)?(?:[\w.<>, ?*]+\.)?{n}\s*\(", rf"\b(?:class|object|interface)\s+{n}\b",
                rf"\b(?:val|var)\s+{n}\b"]
    if ext == "swift":
        return [rf"\bfunc\s+{n}\b", rf"\b(?:class|struct|enum|protocol|actor)\s+{n}\b", rf"\b(?:let|var)\s+{n}\b",
                rf"\bcase\s+{n}\b"]
    if ext == "rs":
        return [rf"\bfn\s+{n}\b", rf"\b(?:struct|enum|trait|mod)\s+{n}\b"]
    if ext == "sh":
        return [rf"^(?:function\s+)?{n}\s*\(\)"]
    if ext in ("ts", "tsx", "js", "mjs", "cjs", "ets"):
        return [rf"\bfunction\*?\s+{n}\b", rf"\bclass\s+{n}\b", rf"^(?:export\s+)?(?:const|let|var)\s+{n}\b",
                rf"\b(?:interface|type|enum|struct)\s+{n}\b",
                rf"^\s+(?:(?:public|private|protected|static|async|override|get|set)\s+)*{n}\s*(?:<[^>]*>)?\([^;]*\{{\s*$"]
    return []


def _key_paths(text, ext):
    """Each key of a YAML (by indentation) or JSON (by nesting) file, as its dotted path from the top."""
    paths = []
    if ext == "json":
        def walk(value, prefix):
            if isinstance(value, dict):
                for key, child in value.items():
                    paths.append(prefix + key)
                    walk(child, prefix + key + ".")
        try:
            walk(json.loads(text), "")
        except ValueError:
            pass
        return paths
    stack = []
    for line in text.splitlines():
        m = re.match(r"^(\s*)(?:- )?([\w.-]+):(?:\s|$)", line)
        if not m or line.lstrip().startswith("#"):
            continue
        indent = len(m.group(1))
        while stack and stack[-1][0] >= indent:
            stack.pop()
        stack.append((indent, m.group(2)))
        paths.append(".".join(key for _, key in stack))
    return paths


def symbol_count(path, text, symbol):
    """How many declarations in text (the file at path) the anchor symbol names."""
    ext = path.rsplit(".", 1)[-1]
    if ext in ("yaml", "yml", "json"):
        return _key_paths(text, ext).count(symbol)
    title = re.fullmatch(r'(?:test|it|describe)\("(.+)"\)', symbol)
    if title:
        return len(re.findall(r"\b(?:test|it|describe)\s*\(\s*(['\"`])" + re.escape(title[1]) + r"\1", text))
    if ext == "go" and "." in symbol:
        typ, method = symbol.split(".", 1)
        return len(re.findall(rf"^func\s+\(\s*\w*\s*\*?{re.escape(typ)}(?:\[[^\]]*\])?\s*\)\s*{re.escape(method)}\s*[\[(]",
                              text, re.M))
    if "." in symbol:  # Container.member: the container once, then the member once after it
        container, member = symbol.rsplit(".", 1)
        starts = [m.end() for p in _patterns(ext, container) for m in re.finditer(p, text, re.M)]
        if len(starts) != 1:
            return 0 if not starts else len(starts)
        return sum(len(re.findall(p, text[starts[0]:], re.M)) for p in _patterns(ext, member))
    return sum(len(re.findall(p, text, re.M)) for p in _patterns(ext, symbol))


def doc_sections(text):
    return DOC_SECTION.findall(text)


def references(text):
    for token in re.findall(r"`([^`]+)`", text):
        match = REF.fullmatch(token)
        if match and "/" in match[1]:
            yield match[1], match[2]


def has_python_test(text, path, anchor):
    class_name, method_name = anchor.split(".")
    return any(
        isinstance(node, ast.ClassDef)
        and node.name == class_name
        and any(
            isinstance(method, (ast.FunctionDef, ast.AsyncFunctionDef)) and method.name == method_name
            for method in node.body
        )
        for node in ast.parse(text, filename=path).body
    )


def feature_rows(lines):
    rows = []
    number = 0
    while number < len(lines):
        if cells(lines[number]) != HEADER:
            number += 1
            continue
        header = number + 1
        number += 2  # Skip the header and its Markdown delimiter.
        while number < len(lines) and lines[number].startswith("|"):
            rows.append((header, number + 1, cells(lines[number])))
            number += 1
    return rows


def validate(root, doc):
    errors = []
    lines = doc.read_text(encoding="utf-8").splitlines()
    rows = feature_rows(lines)
    if not rows:
        return ["no Feature Map rows found"]
    seen = set()
    for header, number, row in rows:
        where = f"docs/feature-map.md:{number}"
        if len(row) != len(HEADER):
            errors.append(f"{where}: expected {len(HEADER)} columns, found {len(row)}")
            continue
        if any(not value for value in row):
            errors.append(f"{where}: empty required cell")
        key = (row[0], row[1])
        if key in seen:
            errors.append(f"{where}: duplicate feature {key[0]} / {key[1]}")
        seen.add(key)
        for index, allowed in STATUS.items():
            status = row[index].split(" ", 1)[0]
            if status not in allowed:
                errors.append(f"{where}: {HEADER[index]} has invalid status {status!r}")
        if not any(not path.endswith(".md") for path, _ in references(row[4])):
            errors.append(f"{where}: Code needs a `file:Symbol` reference")
        if not list(references(row[5])) and not doc_sections(row[5]):
            errors.append(f"{where}: Test evidence needs a `file:Symbol` reference (a test) or a doc section")
        if number == header + 2 and len(cells(lines[header])) != len(HEADER):
            errors.append(f"{where}: malformed table delimiter")
    checked = set()
    for number, line in enumerate(lines, 1):
        for path, line_number in DOC_LINE.findall(line):
            errors.append(f"docs/feature-map.md:{number}: {path}:{line_number} cites a doc by line, which moves; "
                          f"name its section: `{path}` (\"Section\")")
        for path, name in doc_sections(line):
            if (path, name) in checked:
                continue
            checked.add((path, name))
            source = root / path
            if path.startswith("/") or ".." in Path(path).parts or not source.is_file():
                errors.append(f"docs/feature-map.md:{number}: missing doc {path}")
                continue
            names, leads = test_doc_sections.targets(source.read_text(encoding="utf-8", errors="replace"))
            if not test_doc_sections.resolves(test_doc_sections.normalize(name), names, leads):
                errors.append(f"docs/feature-map.md:{number}: {path} has no section \"{name}\"")
        for path, anchor in references(line):
            if (path, anchor) in checked or path.endswith(".md"):  # a doc's line number is refused above
                continue
            checked.add((path, anchor))
            if path.startswith("/") or ".." in Path(path).parts:
                errors.append(f"docs/feature-map.md:{number}: {path} is not repository-relative")
                continue
            source = root / path
            if not source.is_file():
                errors.append(f"docs/feature-map.md:{number}: missing file {path}")
                continue
            if LINE.fullmatch(anchor):
                errors.append(f"docs/feature-map.md:{number}: {path}:{anchor} cites code by line, which moves; "
                              f"name its declaration: `{path}:Name` (a Go method as Type.Method)")
                continue
            text = source.read_text(encoding="utf-8", errors="replace")
            found = symbol_count(path, text, anchor)
            if found == 0 and source.suffix == ".py" and "." in anchor and has_python_test(text, path, anchor):
                found = 1
            if found != 1:
                errors.append(f"docs/feature-map.md:{number}: {path}:{anchor} names "
                              + ("no declaration there" if not found else f"{found} declarations; make it unique"))
        for path, anchor in re.findall(r"(?<![`A-Za-z0-9_+@./-])([A-Za-z0-9_+@./-]+\.(?:go|py|ts|tsx|js|mjs|kt|swift|rs|sh)):(\d+(?:-\d+)?)\b", line):
            errors.append(f"docs/feature-map.md:{number}: {path}:{anchor} cites code by line, which moves; name its declaration")
    return errors


class FeatureMapTests(unittest.TestCase):
    def test_repository_feature_map(self):
        self.assertEqual([], validate(ROOT, DOC))

    def test_python_test_reference_survives_line_insertions(self):
        header = "| " + " | ".join(HEADER) + " |\n" + "| " + " | ".join(["---"] * len(HEADER)) + " |\n"
        anchor = "scripts/test_pairing.py:PairingTests.test_exact_pair"
        row = (
            "| Hub | Pairing | Pair | merged — code | `server/pair.go:Pair` | "
            f"NOT_RUN — `{anchor}` | NOT_RUN — no environment | Gap | Next |\n"
        )
        definition = "class PairingTests:\n    def test_exact_pair(self):\n        pass\n"
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "server").mkdir()
            (root / "server/pair.go").write_text("func Pair() {}\n", encoding="utf-8")
            (root / "scripts").mkdir()
            source = root / "scripts/test_pairing.py"
            doc = root / "feature-map.md"
            doc.write_text(header + row, encoding="utf-8")

            source.write_text(definition, encoding="utf-8")
            self.assertEqual([], validate(root, doc))
            source.write_text("# An unrelated edit\n\n" + definition, encoding="utf-8")
            self.assertEqual([], validate(root, doc))
            source.write_text(definition.replace("PairingTests", "OtherTests"), encoding="utf-8")
            self.assertEqual([f"docs/feature-map.md:3: {anchor} names no declaration there"], validate(root, doc))

    def test_fixture_checks(self):
        header = "| " + " | ".join(HEADER) + " |\n" + "| " + " | ".join(["---"] * len(HEADER)) + " |\n"
        row = "| Hub | Pairing | `POST /api/v1/pair` | merged — code | `server/pair.go:Pair` | NOT_RUN — `server/pair_test.go:TestPair` | NOT_RUN — no environment | Gap | Next |\n"
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "server").mkdir()
            (root / "server/pair.go").write_text("func Pair() {}\n", encoding="utf-8")
            (root / "server/pair_test.go").write_text("package hub\nfunc TestPair() {}\n", encoding="utf-8")
            doc = root / "feature-map.md"
            doc.write_text(header + row, encoding="utf-8")
            self.assertEqual([], validate(root, doc))
            doc.write_text(header + row.replace("merged —", "unknown —"), encoding="utf-8")
            self.assertTrue(any("invalid status" in error for error in validate(root, doc)))
            doc.write_text(header + row.replace("server/pair.go:Pair", "server/missing.go:Pair"), encoding="utf-8")
            self.assertTrue(any("missing file" in error for error in validate(root, doc)))
            doc.write_text(header + row.replace("server/pair_test.go:TestPair", "server/pair_test.go:TestUnpair"), encoding="utf-8")
            self.assertTrue(any("names no declaration there" in error for error in validate(root, doc)))
            doc.write_text(header + row.replace("server/pair.go:Pair", "/tmp/pair.go:Pair"), encoding="utf-8")
            self.assertTrue(any("not repository-relative" in error for error in validate(root, doc)))
            for line in ("1", "1-2"):
                doc.write_text(header + row.replace("server/pair.go:Pair", f"server/pair.go:{line}"), encoding="utf-8")
                self.assertTrue(any(f"server/pair.go:{line} cites code by line" in e for e in validate(root, doc)))

    def test_a_code_anchor_names_exactly_one_declaration(self):
        files = {
            "server/hub.go": "package hub\n\ntype Hub struct{}\n\nfunc (h *Hub) Start() {}\nfunc (h Hub) Stop() {}\n"
                             "func New() *Hub { return nil }\n\nfunc (o *Other) Start() {}\n",
            "web/src/sw.ts": "export function onPush(e) {\n  handle(e);\n}\nexport const cache = 1;\nclass Box {\n  open(a) {\n  }\n}\n"
                             "test(\"pushes once\", () => {});\n",
            "scripts/w.py": "class Watcher:\n    def poll(self):\n        pass\n\ndef main():\n    pass\n",
            "app/Model.swift": "final class Model {\n    func load() {}\n    func load(id: Int) {}\n}\n",
            "app/Entries.kt": "fun EntryProviderScope<NavKey>.voiceEntries() {}\nclass Repo {\n    fun read() {}\n}\n",
            "deploy/compose.yaml": "services:\n  hub:\n    image: x\n  postgres:\n    image: y\nvolumes:\n  postgres:\n",
        }
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for path, text in files.items():
                (root / path).parent.mkdir(parents=True, exist_ok=True)
                (root / path).write_text(text, encoding="utf-8")
            for path, symbol, want in (
                ("server/hub.go", "Hub", 1), ("server/hub.go", "Hub.Start", 1), ("server/hub.go", "Hub.Stop", 1),
                ("server/hub.go", "New", 1), ("server/hub.go", "Start", 0), ("server/hub.go", "Hub.Close", 0),
                ("web/src/sw.ts", "onPush", 1), ("web/src/sw.ts", "cache", 1), ("web/src/sw.ts", "Box.open", 1),
                ("web/src/sw.ts", "handle", 0), ("web/src/sw.ts", 'test("pushes once")', 1),
                ("scripts/w.py", "Watcher.poll", 1), ("scripts/w.py", "main", 1),
                ("app/Model.swift", "Model.load", 2), ("app/Entries.kt", "voiceEntries", 1), ("app/Entries.kt", "Repo.read", 1),
                ("deploy/compose.yaml", "services.hub", 1), ("deploy/compose.yaml", "services.postgres", 1),
                ("deploy/compose.yaml", "postgres", 0),
            ):
                text = (root / path).read_text(encoding="utf-8")
                self.assertEqual(want, symbol_count(path, text, symbol), (path, symbol))

    def test_a_doc_is_cited_by_section_not_line(self):
        header = "| " + " | ".join(HEADER) + " |\n" + "| " + " | ".join(["---"] * len(HEADER)) + " |\n"
        row = ("| Hub | Pairing | Pair | merged — code.<br>Guide: GUIDE | `server/pair.go:Pair` | "
               "NOT_RUN — `server/pair_test.go:TestPair` | NOT_RUN — no environment | GAP | Next |\n")
        guide = "# Hub\n\nIntro.\n\n## Pairing (#12)\n\nA code is good for five minutes.\n"
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "server").mkdir()
            (root / "server/pair.go").write_text("func Pair() {}\n", encoding="utf-8")
            (root / "server/pair_test.go").write_text("package hub\nfunc TestPair() {}\n", encoding="utf-8")
            (root / "docs").mkdir()
            (root / "docs/hub.md").write_text(guide, encoding="utf-8")
            doc = root / "feature-map.md"

            def check(guide_ref, gap="Gap"):
                doc.write_text(header + row.replace("GUIDE", guide_ref).replace("GAP", gap), encoding="utf-8")
                return validate(root, doc)

            self.assertEqual([], check('`docs/hub.md` ("Pairing")'))
            # The section survives lines added above it; a line number would not.
            (root / "docs/hub.md").write_text("# Hub\n\nMore intro.\n" + guide[5:], encoding="utf-8")
            self.assertEqual([], check('`docs/hub.md` ("Pairing")'))
            self.assertEqual(['docs/feature-map.md:3: docs/hub.md has no section "Unpairing"'],
                             check('`docs/hub.md` ("Unpairing")'))
            for cited, line in (("`docs/hub.md:7`", "7"), ("docs/hub.md:6-7", "6-7")):
                errors = check('`docs/hub.md` ("Pairing")', gap=f"See {cited}")
                self.assertEqual(1, len(errors), errors)
                self.assertIn(f"docs/hub.md:{line} cites a doc by line", errors[0])


if __name__ == "__main__":
    unittest.main()

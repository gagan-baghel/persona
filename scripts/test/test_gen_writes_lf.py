"""The code generators under scripts/gen write LF line ends, as UTF-8, on every OS (#32508).

Python's text mode turns "\\n" into "\\r\\n" on Windows, and reads and writes in the ANSI code page unless it runs in UTF-8
mode. A generator that wrote with write_text(text, encoding="utf-8") handed a Windows developer Go files with CRLF line
ends (new_domain_slice.py, new_component.py), and one that piped its source to gofmt in text mode gave gofmt CRLF and
read its answer in the code page. This scans every Python file under scripts/gen for text written without newline=
(write_text(), open() and Path.open() in a writing mode, text-mode temporary files and TextIOWrapper()), for input
piped to a command in text mode, and, with the merge gate's own scan (test_gate_text_encoding.py), for text read or
written in the locale's encoding.
"""
import ast
from pathlib import Path
import sys
import unittest

ROOT = Path(__file__).resolve().parents[2]
GEN = ROOT / "scripts" / "gen"
sys.path.insert(0, str(Path(__file__).resolve().parent))
from test_gate_text_encoding import (OTHER_OPENS, SUBPROCESS_CALLS, TEMPORARY_FILES, is_true,  # noqa: E402
                                     keyword, misses)


def writing(mode):
    """True for a text mode that writes, False for a binary or read-only one, None when it is computed."""
    if not (isinstance(mode, ast.Constant) and isinstance(mode.value, str)):
        return None
    return "b" not in mode.value and any(c in mode.value for c in "wax+")


def translated_write(call):
    """What the call writes with the platform's line ends, or None."""
    if any(k.arg == "newline" for k in call.keywords):
        return None
    func = call.func
    name = func.id if isinstance(func, ast.Name) else func.attr if isinstance(func, ast.Attribute) else None
    owner = func.value.id if isinstance(func, ast.Attribute) and isinstance(func.value, ast.Name) else None
    if name == "write_text" and isinstance(func, ast.Attribute) and len(call.args) < 4:
        return "write_text()"
    if name == "open" and (isinstance(func, ast.Name) or owner == "io"):
        mode = call.args[1] if len(call.args) > 1 else keyword(call, "mode")
        found = False if mode is None else writing(mode)
        if found is None:
            return "open() with a computed mode"
        return "open() in a writing text mode" if found and len(call.args) < 6 else None
    if name == "open" and isinstance(func, ast.Attribute) and owner not in OTHER_OPENS:
        mode = call.args[0] if call.args else keyword(call, "mode")
        found = False if mode is None else writing(mode)
        return ".open() in a writing text mode" if found and len(call.args) < 5 else None
    if name in TEMPORARY_FILES:
        mode = call.args[0] if call.args else keyword(call, "mode")
        return "tempfile." + name + "() in text mode" if mode is not None and writing(mode) is not False else None
    if name == "TextIOWrapper" and len(call.args) < 4:
        return "TextIOWrapper()"
    if name in SUBPROCESS_CALLS and owner == "subprocess" and keyword(call, "input") is not None:
        if any(is_true(keyword(call, k)) for k in ("text", "universal_newlines", "encoding", "errors")):
            return "subprocess." + name + "() piping input= in text mode"
    return None


def crlf_writes(source, label):
    """'label:line: what' for each call in the Python source that writes the platform's line ends."""
    found = []
    for node in ast.walk(ast.parse(source)):
        if isinstance(node, ast.Call):
            what = translated_write(node)
            if what:
                found.append((node.lineno, "{0}:{1}: {2}".format(label, node.lineno, what)))
    return [text for _, text in sorted(found)]


class GeneratorsWriteLfTests(unittest.TestCase):
    def test_the_generators_write_lf_as_utf8(self):
        files = sorted(GEN.rglob("*.py"))
        self.assertIn(GEN / "new_domain_slice.py", files)
        self.assertIn(GEN / "wiregen" / "go.py", files)
        found = []
        for path in files:
            label = path.relative_to(ROOT).as_posix()
            source = path.read_text(encoding="utf-8")
            found += crlf_writes(source, label) + misses(source, label)
        self.assertEqual([], found, 'these write CRLF or use the locale\'s encoding on Windows: pass newline="\\n" '
                                    '(or write bytes) and encoding="utf-8"')

    def test_what_counts_as_a_translated_write(self):
        cases = [  # (source, reported)
            ('p.write_text(s)', True), ('p.write_text(s, encoding="utf-8")', True),
            ('p.write_text(s, encoding="utf-8", newline="\\n")', False), ('p.write_text(s, "utf-8", None, "")', False),
            ('p.write_bytes(b)', False), ('p.read_text(encoding="utf-8")', False),
            ('open(p, "w", encoding="utf-8")', True), ('open(p, "a")', True), ('open(p, "r+")', True),
            ('open(p, "w", encoding="utf-8", newline="\\n")', False), ('open(p, "wb")', False), ('open(p)', False),
            ('open(p, encoding="utf-8")', False), ('open(p, mode)', True), ('io.open(p, "x")', True),
            ('path.open("w", encoding="utf-8")', True), ('path.open("w", newline="")', False),
            ('path.open("rb")', False), ('path.open()', False), ('tarfile.open(p, "w")', False),
            ('NamedTemporaryFile(mode="w", encoding="utf-8")', True), ('tempfile.NamedTemporaryFile()', False),
            ('NamedTemporaryFile(mode="w", encoding="utf-8", newline="\\n")', False),
            ('io.TextIOWrapper(b, encoding="utf-8")', True), ('io.TextIOWrapper(b, encoding="utf-8", newline="")', False),
            ('subprocess.run(a, input=s, text=True)', True), ('subprocess.run(a, input=s, encoding="utf-8")', True),
            ('subprocess.run(a, input=s.encode("utf-8"))', False), ('subprocess.run(a, encoding="utf-8")', False),
        ]
        for source, reported in cases:
            with self.subTest(source=source):
                self.assertEqual(reported, bool(crlf_writes(source, "x.py")))


if __name__ == "__main__":
    unittest.main()

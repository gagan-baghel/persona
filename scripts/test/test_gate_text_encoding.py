"""The Python that merge-pr.sh runs reads and writes text as UTF-8, whatever the locale (#32430).

Windows Python reads and writes text in the ANSI code page unless it runs in UTF-8 mode, and merge_docs_checks.py runs
its checks with -I, which ignores PYTHONUTF8. On a machine whose code page is GBK, privacy_check.py could not read a PR
body with a curly quote in it, and test_doc_sections.py wrote its fixtures in GBK and read them back as UTF-8. This
scans the gate's Python for text I/O that takes the locale's encoding: open() and Path.open() in text mode,
read_text(), write_text(), text-mode subprocess calls and temporary files, each without encoding=.

The gate's Python is every script merge-pr.sh names and the Python in its heredocs, the checks merge_docs_checks.py
runs, the repository modules those import, and the tests of each (test_<name>.py beside it, in scripts/test or in
scripts/ci). A new gate script joins by being named in merge-pr.sh.
"""
import ast
from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parents[2]
MERGE_PR = "scripts/hooks/merge-pr.sh"
DOCS_CHECKS = "scripts/ci/merge_docs_checks.py"
# Where the gate's scripts put their imports on sys.path, besides their own directory.
IMPORT_DIRS = ("scripts", "scripts/ci", "scripts/test", "scripts/hooks", "scripts/operations")
TEST_DIRS = ("scripts/test", "scripts/ci")

SUBPROCESS_CALLS = {"run", "check_output", "Popen", "call", "check_call", "getoutput", "getstatusoutput"}
TEMPORARY_FILES = {"NamedTemporaryFile", "TemporaryFile", "SpooledTemporaryFile"}
# Modules whose open() is not a text file's (binary by default, or not a file at all).
OTHER_OPENS = {"gzip", "bz2", "lzma", "tarfile", "zipfile", "os", "webbrowser", "shelve", "dbm", "wave", "codecs"}
MODE = re.compile(r"[rwxabt+U]{1,4}")
HEREDOC = re.compile(r"<<'PY'[^\n]*\n(.*?)^PY$", re.S | re.M)
INLINE = re.compile(r"python3 (?:-[A-Za-z] )*-c '([^']*)'")


def keyword(call, name):
    return next((k.value for k in call.keywords if k.arg == name), None)


def is_true(node):
    return node is not None and not (isinstance(node, ast.Constant) and not node.value)


def text_mode(mode):
    """True for a text mode, False for a binary one, None when it is computed."""
    if mode is None:
        return True
    if isinstance(mode, ast.Constant) and isinstance(mode.value, str):
        return "b" not in mode.value
    return None


def locale_io(call, subprocess_names=frozenset()):
    """What the call reads or writes in the locale's encoding, or None."""
    if any(k.arg == "encoding" for k in call.keywords):
        return None
    func = call.func
    name = func.id if isinstance(func, ast.Name) else func.attr if isinstance(func, ast.Attribute) else None
    owner = func.value.id if isinstance(func, ast.Attribute) and isinstance(func.value, ast.Name) else None
    if name == "open" and (isinstance(func, ast.Name) or owner == "io"):
        mode = call.args[1] if len(call.args) > 1 else keyword(call, "mode")
        text = text_mode(mode)
        if text is None:
            return "open() with a computed mode"
        return "open() in text mode" if text and len(call.args) < 4 else None
    if name == "open" and isinstance(func, ast.Attribute) and owner not in OTHER_OPENS:
        mode = call.args[0] if call.args else keyword(call, "mode")
        if mode is None or (isinstance(mode, ast.Constant) and isinstance(mode.value, str)
                            and MODE.fullmatch(mode.value) and "b" not in mode.value):
            return ".open() in text mode" if len(call.args) < 3 else None
        return None
    if name == "read_text" and isinstance(func, ast.Attribute) and not call.args:
        return "read_text()"
    if name == "write_text" and isinstance(func, ast.Attribute) and len(call.args) < 2:
        return "write_text()"
    if name in SUBPROCESS_CALLS and (owner == "subprocess" or (isinstance(func, ast.Name) and name in subprocess_names)):
        if name in ("getoutput", "getstatusoutput"):
            return "subprocess." + name + "()"
        if is_true(keyword(call, "text")) or is_true(keyword(call, "universal_newlines")) or keyword(call, "errors"):
            return "subprocess." + name + "() in text mode"
        return None
    if name in TEMPORARY_FILES:
        mode = call.args[0] if call.args else keyword(call, "mode")
        return "tempfile." + name + "() in text mode" if mode is not None and text_mode(mode) is not False else None
    if name == "popen" and owner == "os":
        return "os.popen()"
    if name == "TextIOWrapper" and len(call.args) < 2:
        return "TextIOWrapper()"
    return None


def misses(source, label, first_line=1):
    """'label:line: what' for each call in the Python source that reads or writes text in the locale's encoding."""
    tree = ast.parse(source)
    from_subprocess = {alias.asname or alias.name for node in ast.walk(tree)
                       if isinstance(node, ast.ImportFrom) and node.module == "subprocess" for alias in node.names}
    found = []
    for node in ast.walk(tree):
        if isinstance(node, ast.Call):
            what = locale_io(node, from_subprocess)
            if what:
                found.append((node.lineno + first_line - 1, "{0}:{1}: {2}".format(label, node.lineno + first_line - 1, what)))
    return [text for _, text in sorted(found)]


def heredocs(shell):
    """(first line, source) of each Python program in a shell script: <<'PY' heredocs and python3 -c '…'."""
    for pattern in (HEREDOC, INLINE):
        for match in pattern.finditer(shell):
            yield shell.count("\n", 0, match.start(1)) + 1, match.group(1)


def module_files(path, root=ROOT):
    """The repository files the Python file imports, resolved against its own directory and IMPORT_DIRS."""
    tree = ast.parse(path.read_text(encoding="utf-8"))
    names = []
    for node in ast.walk(tree):
        if isinstance(node, ast.Import):
            names += [alias.name for alias in node.names]
        elif isinstance(node, ast.ImportFrom) and node.module and not node.level:
            names += [node.module] + [node.module + "." + alias.name for alias in node.names]
        elif isinstance(node, ast.ImportFrom) and node.level:
            names += [node.module] if node.module else []
            names += [".".join(filter(None, [node.module, alias.name])) for alias in node.names]
    found = set()
    for name in names:
        for directory in (path.parent, *(root / d for d in IMPORT_DIRS)):
            target = directory.joinpath(*name.split("."))
            hit = next((f for f in (target.with_suffix(".py"), target / "__init__.py") if f.is_file()), None)
            if hit:
                found.add(hit)
                break
    return found


def test_files(path, root=ROOT):
    """The tests of one gate file: test_<name>.py beside it or in TEST_DIRS (with the package's name for a module
    inside one, as scripts/ci/test_ui_governance_registry.py tests scripts/ci/ui_governance/registry.py)."""
    stem = path.stem.replace("-", "_") + ("_sh" if path.suffix == ".sh" else "")
    names = {"test_" + stem + ".py"}
    if (path.parent / "__init__.py").is_file():
        names.add("test_" + path.parent.name + "_" + stem + ".py")
    return {directory / name for directory in (path.parent, *(root / d for d in TEST_DIRS)) for name in names
            if (directory / name).is_file() and directory / name != path}


def gate_files(root=ROOT):
    """Every Python file the gate runs or imports, and their tests, relative to root."""
    shell = (root / MERGE_PR).read_text(encoding="utf-8")
    named = set(re.findall(r"scripts/[\w./-]+\.py", shell))
    checks = ast.parse((root / DOCS_CHECKS).read_text(encoding="utf-8"))
    for node in ast.walk(checks):
        if isinstance(node, ast.Assign) and any(isinstance(t, ast.Name) and t.id == "CHECKS" for t in node.targets):
            named.update(script for _, command in ast.literal_eval(node.value) for script in command[:1])
    files, queue = set(), [root / name for name in named]
    while queue:
        path = queue.pop()
        if path in files or not path.is_file():
            continue
        files.add(path)
        queue.extend(module_files(path, root) - files)
    tests = set(test_files(root / MERGE_PR, root))
    for path in files:
        tests |= test_files(path, root)
    return sorted({p.relative_to(root).as_posix() for p in files | tests})


class GateTextEncodingTests(unittest.TestCase):
    def test_the_gate_reads_and_writes_text_as_utf8(self):
        found = []
        for name in gate_files():
            found += misses((ROOT / name).read_text(encoding="utf-8"), name)
        for line, source in heredocs((ROOT / MERGE_PR).read_text(encoding="utf-8")):
            found += misses(source, MERGE_PR, line)
        self.assertEqual([], found, 'these take the locale\'s encoding (the ANSI code page on Windows): pass '
                                    'encoding="utf-8" (and errors="replace" for output that is only shown)')

    def test_the_gate_files_include_its_scripts_their_modules_and_tests(self):
        files = gate_files()
        for name in ("scripts/privacy_check.py", "scripts/test/test_privacy_check.py", "scripts/hooks/pr_text_check.py",
                     "scripts/ci/changed_ratchets.py", "scripts/ci/sleep_ratchet.py", "scripts/ci/ui_governance/registry.py",
                     "scripts/ci/test_ui_governance_registry.py", "scripts/test/test_doc_sections.py",
                     "scripts/ci/claude_md_size_ratchet.py", "scripts/test/test_merge_pr_sh.py",
                     "scripts/hooks/core-change-check.py", "scripts/test/test_core_change_check.py"):
            self.assertIn(name, files)
        self.assertTrue(list(heredocs((ROOT / MERGE_PR).read_text(encoding="utf-8"))))

    def test_what_counts_as_locale_text_io(self):
        cases = [  # (source, reported)
            ('open(p)', True), ('open(p, "w")', True), ('open(p, "rb")', False), ('open(p, encoding="utf-8")', False),
            ('open(p, mode)', True), ('io.open(p, "a")', True), ('open(p, "r", -1, "utf-8")', False),
            ('path.open()', True), ('path.open("a")', True), ('path.open("rb")', False),
            ('path.open(encoding="utf-8")', False), ('archive.open("member.txt")', False), ('gzip.open(p)', False),
            ('p.read_text()', True), ('p.read_text(errors="replace")', True), ('p.read_text("utf-8")', False),
            ('p.read_bytes()', False), ('p.write_text(s)', True), ('p.write_text(s, encoding="utf-8")', False),
            ('p.write_text(s, "utf-8")', False),
            ('subprocess.run(a, text=True)', True), ('subprocess.run(a, universal_newlines=True)', True),
            ('subprocess.run(a, errors="replace")', True), ('subprocess.run(a, encoding="utf-8")', False),
            ('subprocess.run(a, capture_output=True)', False), ('subprocess.run(a, text=False)', False),
            ('subprocess.check_output(a, text=True)', True), ('subprocess.Popen(a, text=True)', True),
            ('subprocess.getoutput("ls")', True), ('os.popen("ls")', True), ('run(a, text=True)', False),
            ('tempfile.NamedTemporaryFile("w")', True), ('tempfile.NamedTemporaryFile()', False),
            ('tempfile.NamedTemporaryFile("w", encoding="utf-8")', False), ('io.TextIOWrapper(b)', True),
        ]
        for source, reported in cases:
            with self.subTest(source=source):
                self.assertEqual(reported, bool(misses(source, "x.py")))
        self.assertEqual(["x.py:2: subprocess.run() in text mode"],
                         misses("from subprocess import run\nrun(a, text=True)\n", "x.py"))
        self.assertEqual(["merge-pr.sh:3: open() in text mode"],
                         [m for line, source in heredocs("a\npython3 - <<'PY' || true\nopen(p)\nPY\n")
                          for m in misses(source, "merge-pr.sh", line)])
        self.assertEqual(["merge-pr.sh:1: open() in text mode"],
                         [m for line, source in heredocs("python3 -c 'open(p)' x\n")
                          for m in misses(source, "merge-pr.sh", line)])


if __name__ == "__main__":
    unittest.main()

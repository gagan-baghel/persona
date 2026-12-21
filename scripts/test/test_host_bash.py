"""scripts/host_bash.py: the bash repository scripts start, Git Bash on Windows and never WSL's (#32453), and the guard
that keeps every Python file under scripts/ starting bash through it."""
import os
from pathlib import Path
import re
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import host_bash  # noqa: E402

# A list, tuple or call that starts with the program "bash", and shutil.which("bash"): on Windows both reach WSL's
# System32\bash.exe (CreateProcess searches System32 before PATH; outside Git Bash PATH lists System32 first too).
BARE_START = re.compile(r"""[\[(]\s*(['"])bash\1\s*,""")
WHICH = re.compile(r"""which\(\s*(['"])bash\1\s*\)""")
# Lines that name bash without starting it, by file: the exact line, stripped.
NOT_A_START = {
    # Fenced code block languages.
    "scripts/mock/test_code_bar_mock.py": {'self.assertEqual([lang for lang, _ in blocks], ["bash", "python"])'},
    "scripts/mock/test_put_in_terminal_mock.py": {'self.assertEqual(list(blocks), ["bash", "console", "zsh", "python"])'},
    # A stub's file name and body in a fake PATH (the macOS simulator suites).
    "scripts/test/test_apple_readiness.py": {'("bash", "#!/bin/sh\\nexec /bin/bash \\"$@\\"\\n"),'},
    # Tool names linked into a fake PATH; bash itself is host_bash.bash_path().
    "scripts/test/test_check_fast.py": {
        'for tool in ("bash", "python3", "timeout", "gtimeout", "git", "mktemp", "rm", "dirname", "basename", "find",'},
}
# The resolver itself, and this file's own patterns and samples.
UNCHECKED = {"scripts/host_bash.py", "scripts/test/test_host_bash.py"}


def bare_starts(text):
    """(line number, stripped line) of each line that starts bash by name or asks shutil.which for it."""
    return [(number, line.strip()) for number, line in enumerate(text.splitlines(), 1)
            if BARE_START.search(line) or WHICH.search(line)]


def files(directory, *names):
    for name in names:
        path = Path(directory, name)
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(b"")
    return Path(directory)


class FindBashTests(unittest.TestCase):
    """The choice mirrors the Android build's NativeHost.bash() (#32380); see its NativeHostTest."""

    def test_macos_and_linux_run_plain_bash(self):
        class NoEnvironment(dict):
            def items(self):
                raise AssertionError("no environment is read off Windows")
        self.assertEqual("bash", host_bash.find_bash(NoEnvironment(), windows=False))

    def test_windows_finds_git_bash_beside_the_git_on_path(self):
        with tempfile.TemporaryDirectory() as directory:
            git = files(directory, "Git/cmd/git.exe", "Git/bin/git.exe", "Git/mingw64/bin/git.exe",
                        "Git/bin/bash.exe", "Git/usr/bin/bash.exe") / "Git"
            expected = os.path.abspath(git / "bin/bash.exe")
            # Git for Windows' installer puts cmd\ on PATH; Git Bash's own PATH has mingw64\bin first, then usr\bin.
            for entries in ([Path(directory, "elsewhere"), git / "cmd"], [git / "mingw64/bin", git / "usr/bin"],
                            [git / "bin"], ['"%s"' % (git / "cmd")]):
                with self.subTest(path=entries):
                    environ = {"Path": ";".join(map(str, entries))}  # Windows spells it Path
                    self.assertEqual(expected, host_bash.find_bash(environ, windows=True))

    def test_windows_never_takes_wsls_bash(self):
        with tempfile.TemporaryDirectory() as directory:
            system = files(directory, "Windows/System32/bash.exe", "Windows/System32/wsl.exe") / "Windows/System32"
            program_files = files(directory, "Program Files/Git/bin/bash.exe") / "Program Files"
            environ = {"PATH": str(system), "ProgramFiles": str(program_files)}
            self.assertEqual(os.path.abspath(program_files / "Git/bin/bash.exe"),
                             host_bash.find_bash(environ, windows=True))
            with self.assertRaises(host_bash.BashNotFound):
                host_bash.find_bash({"PATH": str(system)}, windows=True)

    def test_windows_falls_back_to_the_default_install_and_honours_persona_bash(self):
        with tempfile.TemporaryDirectory() as directory:
            native = files(directory, "Program Files/Git/bin/bash.exe") / "Program Files"
            x86 = files(directory, "Program Files (x86)/Git/bin/bash.exe") / "Program Files (x86)"
            environ = {"PATH": "", "ProgramFiles": str(x86), "ProgramW6432": str(native)}
            # A 32-bit Python sees the x86 directory as ProgramFiles; ProgramW6432 names the 64-bit one first.
            self.assertEqual(os.path.abspath(native / "Git/bin/bash.exe"), host_bash.find_bash(environ, windows=True))
            chosen = files(directory, "tools/bash.exe") / "tools/bash.exe"
            self.assertEqual(os.path.abspath(chosen),
                             host_bash.find_bash(dict(environ, PERSONA_BASH=str(chosen)), windows=True))
            with self.assertRaisesRegex(host_bash.BashNotFound, "PERSONA_BASH is .*, which is not a file"):
                host_bash.find_bash(dict(environ, PERSONA_BASH=str(Path(directory, "missing.exe"))), windows=True)
            # Blank is unset.
            self.assertEqual(os.path.abspath(native / "Git/bin/bash.exe"),
                             host_bash.find_bash(dict(environ, PERSONA_BASH="  "), windows=True))

    def test_windows_without_git_bash_says_what_to_install(self):
        with tempfile.TemporaryDirectory() as directory:
            # A git.exe without a Git Bash beside it (MinGit has none) is passed over, not run in its place.
            files(directory, "MinGit/cmd/git.exe", "MinGit/usr/bin/sh.exe")
            environ = {"PATH": str(Path(directory, "MinGit/cmd")), "ProgramFiles": directory}
            with self.assertRaisesRegex(host_bash.BashNotFound, "install Git for Windows, or set PERSONA_BASH"):
                host_bash.find_bash(environ, windows=True)

    def test_this_computer(self):
        if not host_bash.WINDOWS:
            self.assertEqual("bash", host_bash.bash())
            return
        if not host_bash.available():
            self.skipTest("no Git Bash on this Windows computer")
        program = Path(host_bash.bash())
        self.assertTrue(program.is_absolute(), program)
        self.assertEqual("bash.exe", program.name.lower())
        self.assertNotIn(Path(os.environ.get("SystemRoot", r"C:\Windows")).resolve(), program.resolve().parents)
        self.assertEqual(host_bash.bash(), host_bash.bash_path())


class BareBashGuardTests(unittest.TestCase):
    def test_the_guard_sees_a_bare_bash_start(self):
        for line in ('subprocess.run(["bash", "-c", script])', "run(['bash', str(SCRIPT)], env=env)",
                     'self.run_raw("bash", "-c", "exit 0")', 'BASH = shutil.which("bash") or "/bin/bash"',
                     "@unittest.skipUnless(shutil.which('bash'), 'needs bash')", '( "bash" , "-n", path)'):
            with self.subTest(line=line):
                self.assertEqual([(1, line)], bare_starts(line))
        for line in ('subprocess.run([host_bash.bash(), "-c", script])', 'BASH = host_bash.bash_path() or "/bin/bash"',
                     'printf "bash" > out', '["bash"]', 'shell = "zsh" if zsh else "bash"', 'run(["bashful", "-c"])'):
            with self.subTest(line=line):
                self.assertEqual([], bare_starts(line))

    def test_python_under_scripts_starts_bash_through_host_bash(self):
        found, seen = [], set()
        for path in sorted(ROOT.joinpath("scripts").rglob("*.py")):
            relative = path.relative_to(ROOT).as_posix()
            if relative in UNCHECKED or "node_modules" in path.parts:
                continue
            for number, line in bare_starts(path.read_text(encoding="utf-8", errors="replace")):
                if line in NOT_A_START.get(relative, ()):
                    seen.add((relative, line))
                else:
                    found.append("%s:%d: %s" % (relative, number, line))
        self.assertEqual([], found, "start bash as host_bash.bash() (or host_bash.bash_path() for an absolute path): "
                                    "a bare bash is WSL's on Windows (scripts/host_bash.py, #32453)")
        stale = {(path, line) for path, lines in NOT_A_START.items() for line in lines} - seen
        self.assertEqual(set(), stale, "NOT_A_START names lines that are gone")


if __name__ == "__main__":
    unittest.main()

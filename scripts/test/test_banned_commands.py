"""Executable scripts and workflows never run the commands the shared machines forbid (#22564).

Several Agents share the Macs and the dev machines (docs/lessons/common.md, "Most common pitfalls"):

- simulators are made and booted only by scripts/app/sim-boot.sh (shared slim profiles, the per-Mac cap, reuse), so
  `simctl create` / `simctl boot` and `xcodebuild -destination 'platform=…,name=…'` (which boots whatever simulator
  has that name, someone else's included) appear nowhere else;
- a mock hub is stopped by its port, never `pkill -f mock_hub`, which kills every other Agent's mock too.

This scans the tracked shell scripts, Makefiles and GitHub workflows (comment lines skipped), and the argument lists
Python and JavaScript pass to subprocess (`["xcrun", "simctl", "boot", …]`). Tests that assert on these strings and
fixtures that show them as transcript data are not commands and are not scanned. The allowlist holds the only
scripts that own a simulator's whole life: sim-boot.sh itself and the hosted Apple CI helpers that make a throwaway
Vision Pro simulator on a fresh runner. Adding to it needs the same reason.
"""
import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
ALLOWED = {
    "scripts/app/sim-boot.sh": "the one place simulators are made and booted",
    "scripts/ci/apple.sh": "hosted CI: makes, boots and deletes its own Vision Pro simulator on a fresh runner",
    "scripts/ci/vision_pairing.sh": "hosted CI: makes, boots and deletes its own pairing simulators on a fresh runner",
}
SHELL_SUFFIXES = (".sh", ".bash", ".zsh")
SUBPROCESS_SUFFIXES = (".py", ".mjs", ".js", ".cjs", ".ts")
TEXT_RULES = (
    (re.compile(r"\bsimctl\s+(?:create|boot)\b"), "make and boot simulators with scripts/app/sim-boot.sh"),
    (re.compile(r"""-destination\s+(?:'[^'\n]*|"[^"\n]*|\S*)\bname="""),
     "pass -destination 'id=<udid>' for a simulator from scripts/app/sim-boot.sh, never name="),
    (re.compile(r"\bpkill\b[^\n|;&]*\s-[a-z0-9]*f[a-z]*\b[^\n|;&]*mock_hub"),
     "stop a mock hub by its port (lsof -ti :<port>), never pkill -f mock_hub"),
)
LIST_RULES = (
    (re.compile(r"[\"']simctl[\"']\s*,\s*[\"'](?:create|boot)[\"']"),
     "make and boot simulators with scripts/app/sim-boot.sh"),
    (re.compile(r"[\"']pkill[\"'][^\n]*[\"']-[a-z0-9]*f[a-z]*[\"'][^\n]*mock_hub"),
     "stop a mock hub by its port, never pkill -f mock_hub"),
)
ENV = {key: value for key, value in os.environ.items() if not key.startswith("GIT_")}


def is_test(name):
    path = Path(name)
    return ("test" in path.parts or "tests" in path.parts or path.name.startswith("test_")
            or re.search(r"[._-]test\.[^.]+$|\.spec\.[^.]+$", path.name) is not None
            or "Tests" in "/".join(path.parts) or "Fixtures" in path.parts)


def kind(name):
    """'text' for shells, Makefiles and workflows, 'list' for subprocess callers, None when not scanned."""
    if name in ALLOWED or name.startswith("docs/") or is_test(name):
        return None
    path = Path(name)
    if path.suffix in SHELL_SUFFIXES or path.name in ("Makefile", "makefile") or path.name.endswith(".mk"):
        return "text"
    if name.startswith(".github/workflows/") and path.suffix in (".yml", ".yaml"):
        return "text"
    if name.startswith(".github/actions/") and path.name in ("action.yml", "action.yaml"):
        return "text"
    if path.suffix in SUBPROCESS_SUFFIXES:
        return "list"
    return None


def line_findings(line, how):
    if how == "text":
        if line.lstrip().startswith("#"):
            return []
        rules = TEXT_RULES
    else:
        rules = LIST_RULES
    return [fix for pattern, fix in rules if pattern.search(line)]


def findings(root=ROOT):
    listed = subprocess.run(["git", "ls-files", "-z"], cwd=root, env=ENV, check=True, capture_output=True,
                            text=True).stdout
    found = []
    for name in sorted(n for n in listed.split("\0") if n):
        how = kind(name)
        path = Path(root) / name
        if how is None or not path.is_file() or path.is_symlink():
            continue
        for number, line in enumerate(path.read_text(encoding="utf-8", errors="replace").splitlines(), 1):
            found += [f"{name}:{number}: {fix}" for fix in line_findings(line, how)]
    return found


class BannedCommandTests(unittest.TestCase):
    def test_this_checkout_runs_no_banned_command(self):
        self.assertEqual([], findings())

    def test_allowlisted_scripts_exist(self):
        for name in ALLOWED:
            with self.subTest(name=name):
                self.assertTrue((ROOT / name).is_file(), f"{name} is gone; drop it from ALLOWED")

    def test_shell_lines(self):
        bad = ("xcrun simctl boot \"$UDID\"", "  xcrun simctl create Foo $type $runtime",
               "xcodebuild test -destination 'platform=iOS Simulator,name=iPhone 17'",
               "xcodebuild -destination \"platform=iOS Simulator,OS=26.0,name=$NAME\" build",
               "pkill -f mock_hub.py", "pkill -9 -f 'python3 scripts/mock/mock_hub.py'", "ssh mac 'pkill -lf mock_hub'")
        good = ("# never simctl boot here; sim-boot.sh does", "xcrun simctl bootstatus \"$UDID\" -b",
                "xcrun simctl shutdown \"$UDID\"", "xcodebuild -destination \"id=$UDID\" test",
                "kill $(lsof -ti :8787)", "pkill -x PersonaLink", "scripts/app/sim-boot.sh --profile default")
        for line in bad:
            with self.subTest(line=line):
                self.assertEqual(1, len(line_findings(line, "text")))
        for line in good:
            with self.subTest(line=line):
                self.assertEqual([], line_findings(line, "text"))

    def test_subprocess_lists(self):
        self.assertEqual(1, len(line_findings('subprocess.run(["xcrun", "simctl", "boot", udid])', "list")))
        self.assertEqual(1, len(line_findings("run(['pkill', '-f', 'mock_hub.py'])", "list")))
        self.assertEqual(1, len(line_findings("spawn('pkill', ['-f', 'scripts/mock/mock_hub.py'])", "list")))
        self.assertEqual([], line_findings('subprocess.run(["xcrun", "simctl", "bootstatus", udid, "-b"])', "list"))
        # A transcript fixture that shows a command is data, not a call.
        self.assertEqual([], line_findings("{\"command\": \"xcodebuild -destination 'name=iPhone 17'\"}", "list"))

    def test_what_is_scanned(self):
        self.assertEqual("text", kind("scripts/app/shots.sh"))
        self.assertEqual("text", kind(".github/workflows/apple.yml"))
        self.assertEqual("list", kind("scripts/ci/apple_readiness_watch.py"))
        for name in ("scripts/app/sim-boot.sh", "scripts/test/test_sim_boot.py", "docs/operations/testing.md",
                     "web/src/a.test.ts", "apple/PersonaUITests/Fixtures/hub.py", "README.md"):
            with self.subTest(name=name):
                self.assertIsNone(kind(name))

    def test_a_tree_with_a_banned_command_fails(self):
        with tempfile.TemporaryDirectory(prefix="banned-commands-") as directory:
            root = Path(directory)
            files = {"scripts/app/shots.sh": "#!/bin/sh\n# simctl boot is sim-boot.sh's job\nxcrun simctl boot \"$1\"\n",
                     "scripts/app/sim-boot.sh": "xcrun simctl boot \"$1\"\n",
                     "scripts/test/test_x.py": "assert 'simctl boot' in calls\n"}
            for name, text in files.items():
                (root / name).parent.mkdir(parents=True, exist_ok=True)
                (root / name).write_text(text, encoding="utf-8")
            for command in (["git", "init", "-q"], ["git", "add", "-A"]):
                subprocess.run(command, cwd=root, env=ENV, check=True, capture_output=True)
            self.assertEqual(["scripts/app/shots.sh:3: make and boot simulators with scripts/app/sim-boot.sh"],
                             findings(root))


if __name__ == "__main__":
    unittest.main()

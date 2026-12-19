"""The mock hub, its fixture modules and its tests read and write text as UTF-8, whatever the locale (#32454).

Windows Python reads and writes text in the ANSI code page unless it runs in UTF-8 mode, and the mock suites launch
mock_hub.py with -I, which ignores PYTHONUTF8. On a GBK (cp936) machine, fixture reads like health_strength_ui.py
failed with UnicodeDecodeError, and piped stdout/stderr (such as mock_hub.py --help, which contains '›') failed with
UnicodeEncodeError.

This reuses the AST scanner in test_gate_text_encoding.py to check every Python file under scripts/mock/ and every
mock test under scripts/test/, and verifies at runtime that mock_hub.py reconfigures stdio to UTF-8 even when started
on GBK-encoded pipes under -I, and that fixture readers do not depend on the locale's default encoding.
"""
import os
from pathlib import Path
import subprocess
import sys
import unittest

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
sys.path.insert(0, str(HERE))
import test_gate_text_encoding as gate_encoding  # noqa: E402

MOCK_HUB = ROOT / "scripts" / "mock" / "mock_hub.py"


def mock_files(root=ROOT):
    """Every Python file under scripts/mock/ plus mock suites under scripts/test/, relative to root."""
    files = set((root / "scripts" / "mock").rglob("*.py"))
    files.update((root / "scripts" / "test").glob("*mock*.py"))
    return sorted(p.relative_to(root).as_posix() for p in files if p.is_file())


def run_mock_hub_on_gbk_stdio(argv, env=None):
    """Run mock_hub.py as __main__ under python -I after wrapping stdout and stderr in GBK."""
    driver = (
        "import io, runpy, sys\n"
        "sys.stdout = io.TextIOWrapper(sys.stdout.buffer, encoding='gbk')\n"
        "sys.stderr = io.TextIOWrapper(sys.stderr.buffer, encoding='gbk')\n"
        "hub = sys.argv[1]\n"
        "sys.argv = [hub] + sys.argv[2:]\n"
        "runpy.run_path(hub, run_name='__main__')\n"
    )
    run_env = {k: v for k, v in (os.environ if env is None else env).items() if not k.startswith("MOCK_")}
    if env is not None:
        run_env.update({k: v for k, v in env.items() if k.startswith("MOCK_")})
    return subprocess.run(
        [sys.executable, "-I", "-c", driver, str(MOCK_HUB), *argv],
        cwd=str(ROOT),
        env=run_env,
        capture_output=True,
        timeout=60,
    )


class MockTextEncodingTests(unittest.TestCase):
    def test_mock_modules_and_tests_read_and_write_text_as_utf8(self):
        found = []
        for name in mock_files():
            found += gate_encoding.misses((ROOT / name).read_text(encoding="utf-8"), name)
        self.assertEqual(
            [],
            found,
            'these take the locale\'s encoding (the ANSI code page on Windows): pass '
            'encoding="utf-8" (and errors="replace" for logs that are only shown)',
        )

    def test_mock_files_cover_hub_fixtures_and_mock_tests(self):
        files = mock_files()
        for name in (
            "scripts/mock/mock_hub.py",
            "scripts/mock/health_strength_ui.py",
            "scripts/mock/health_intake_ui.py",
            "scripts/mock/assistant_rich_ui_hub.py",
            "scripts/mock/assistant_views_hub.py",
            "scripts/mock/make_demo_data.py",
            "scripts/mock/message_sources_hub.py",
            "scripts/mock/messaging_avatar_hub.py",
            "scripts/mock/mock_hub_switches.py",
            "scripts/mock/mock_scenarios.py",
            "scripts/mock/test_inbox_many_mock.py",
            "scripts/mock/test_inbox_showcase_flag_mock.py",
            "scripts/test/test_mock_churn.py",
            "scripts/test/test_mock_health_intake.py",
            "scripts/test/test_mock_text_encoding.py",
        ):
            self.assertIn(name, files)

    def test_mock_hub_help_writes_utf8_on_gbk_stdio(self):
        result = run_mock_hub_on_gbk_stdio(["--help"])
        stderr = result.stderr.decode("utf-8", errors="replace")
        self.assertEqual(result.returncode, 0, stderr[-2000:])
        stdout = result.stdout.decode("utf-8")
        self.assertIn("›", stdout)
        self.assertIn("MOCK_INBOX_MANY=", stdout)
        self.assertIn("MOCK_INBOX_SHOWCASE=1", stdout)

    def test_mock_hub_stderr_writes_utf8_on_gbk_stdio(self):
        result = run_mock_hub_on_gbk_stdio(["--tls-port", "99999"])
        self.assertNotEqual(result.returncode, 0)
        stderr = result.stderr.decode("utf-8")
        self.assertIn("0–65535", stderr)
        self.assertIn("必须", stderr)

    def test_health_fixtures_read_without_locale_encoding(self):
        probe = (
            "import sys\n"
            "sys.path.insert(0, sys.argv[1])\n"
            "import health_intake_ui, health_strength_ui\n"
            "assert health_strength_ui.fixtures()\n"
            "assert health_intake_ui.pages()\n"
        )
        mock_dir = str(ROOT / "scripts" / "mock")
        warn_run = subprocess.run(
            [sys.executable, "-I", "-X", "warn_default_encoding", "-W", "error::EncodingWarning", "-c", probe, mock_dir],
            cwd=str(ROOT),
            capture_output=True,
            encoding="utf-8",
            errors="replace",
            timeout=60,
        )
        self.assertEqual(warn_run.returncode, 0, warn_run.stderr[-2000:])

        if os.name == "posix":
            ascii_env = dict(os.environ, LC_ALL="C", PYTHONCOERCECLOCALE="0")
            ascii_run = subprocess.run(
                [sys.executable, "-X", "utf8=0", "-c", probe, mock_dir],
                cwd=str(ROOT),
                env=ascii_env,
                capture_output=True,
                encoding="utf-8",
                errors="replace",
                timeout=60,
            )
            self.assertEqual(ascii_run.returncode, 0, ascii_run.stderr[-2000:])

    def test_importing_mock_hub_does_not_reconfigure_caller_stdio(self):
        probe = (
            "import io, runpy, sys\n"
            "sys.stdout = io.TextIOWrapper(sys.stdout.buffer, encoding='gbk')\n"
            "sys.stderr = io.TextIOWrapper(sys.stderr.buffer, encoding='gbk')\n"
            "runpy.run_path(sys.argv[1])\n"
            "assert sys.stdout.encoding.lower() == 'gbk', sys.stdout.encoding\n"
            "assert sys.stderr.encoding.lower() == 'gbk', sys.stderr.encoding\n"
        )
        clean = {k: v for k, v in os.environ.items() if not k.startswith("MOCK_")}
        result = subprocess.run(
            [sys.executable, "-I", "-c", probe, str(MOCK_HUB)],
            cwd=str(ROOT),
            env=clean,
            capture_output=True,
            encoding="utf-8",
            errors="replace",
            timeout=60,
        )
        self.assertEqual(result.returncode, 0, result.stderr[-2000:])


if __name__ == "__main__":
    unittest.main()

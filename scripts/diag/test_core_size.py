#!/usr/bin/env python3
"""Tests of core_size.py's line counts (the builds are left to the script's own runs)."""
import errno
import importlib.util
import io
import os
import stat
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("core_size", Path(__file__).with_name("core_size.py"))
core_size = importlib.util.module_from_spec(spec)
spec.loader.exec_module(core_size)


def _unlink_readonly(path: Path) -> None:
    """Clear the read-only bit before unlinking so Windows can remove read-only git objects (0444)."""
    path.chmod(path.stat().st_mode | stat.S_IWRITE)
    path.unlink()


class CoreSizeTests(unittest.TestCase):
    def test_line_counts_do_not_require_unrelated_blobs(self):
        local_vars = ("GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR",
                      "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES")
        env = {key: value for key, value in os.environ.items() if key not in local_vars}
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, env, clear=True):
            root = Path(directory)

            def git(*args):
                return subprocess.check_output(
                    ["git", "-C", directory, "-c", "user.name=Fixture",
                     "-c", "user.email=fixture@example.com", "-c", "core.hooksPath=/dev/null", *args],
                    timeout=10,
                ).strip()

            git("init", "-q")
            server = root / "server"
            server.mkdir()
            (server / "notes.txt").write_text("unrelated archive data\n")
            git("add", "server")
            git("commit", "-qm", "notes only")
            with patch.object(core_size, "ROOT", root):
                empty = {"core_lines": 0, "core_test_lines": 0, "modules": {}}
                self.assertEqual(core_size.count("HEAD"), empty)

                (server / "main.go").write_text("package main\n")
                (server / "main_test.go").write_text("package main\n")
                git("add", "server")
                git("commit", "-qm", "add Go sources")
                # A count-only run must not attempt to load the unrelated blob.
                asset = git("rev-parse", "HEAD:server/notes.txt").decode()
                _unlink_readonly(root / ".git" / "objects" / asset[:2] / asset[2:])
                self.assertEqual(core_size.count("HEAD"), dict(empty, core_lines=1, core_test_lines=1))

    def test_unlink_readonly_clears_readonly_bit_before_unlink(self):
        real_unlink = os.unlink

        def windows_like_unlink(path, *, dir_fd=None):
            st = (
                os.stat(path, follow_symlinks=False)
                if dir_fd is None
                else os.stat(path, dir_fd=dir_fd, follow_symlinks=False)
            )
            if not stat.S_ISLNK(st.st_mode) and not (st.st_mode & stat.S_IWRITE):
                raise PermissionError(errno.EACCES, "Access is denied", os.fspath(path))
            if dir_fd is None:
                return real_unlink(path)
            return real_unlink(path, dir_fd=dir_fd)

        with tempfile.TemporaryDirectory() as directory:
            target = Path(directory) / "loose-object"
            target.write_bytes(b"blob")
            target.chmod(0o444)
            self.assertEqual(target.stat().st_mode & stat.S_IWRITE, 0)
            with patch.object(os, "unlink", side_effect=windows_like_unlink):
                _unlink_readonly(target)
            self.assertFalse(target.exists())
            with self.assertRaises(FileNotFoundError):
                _unlink_readonly(Path(directory) / "missing-object")

    def test_counts_core_and_each_module_apart(self):
        r = core_size.count("HEAD")
        self.assertGreater(r["core_lines"], 100000)
        self.assertGreater(r["core_test_lines"], 0)
        modules = {p.parent.name for p in (core_size.ROOT / "server/internal/modules").glob("*/module.json")}
        self.assertTrue(modules)
        self.assertLessEqual(modules, set(r["modules"]))
        for mid in modules:
            self.assertGreater(r["modules"][mid]["lines"], 0, mid)

    def test_lines_counts_final_line_without_newline_and_loose_modules_file_is_core(self):
        self.assertEqual(core_size.lines(b""), 0)
        self.assertEqual(core_size.lines(b"package main"), 1)
        self.assertEqual(core_size.lines(b"package main\nfunc main() {}"), 2)
        self.assertEqual(core_size.lines(b"package main\n"), 1)

        local_vars = ("GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR",
                      "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES")
        env = {key: value for key, value in os.environ.items() if key not in local_vars}
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, env, clear=True):
            root = Path(directory)

            def git(*args):
                return subprocess.check_output(
                    ["git", "-C", directory, "-c", "user.name=Fixture",
                     "-c", "user.email=fixture@example.com", "-c", "core.hooksPath=/dev/null", *args],
                    timeout=10,
                )

            git("init", "-q")
            (root / "server/internal/modules/alpha").mkdir(parents=True)
            (root / "server/main.go").write_bytes(b"package main\nfunc main() {}")
            (root / "server/internal/modules/doc.go").write_bytes(b"package modules")
            (root / "server/internal/modules/alpha/alpha.go").write_bytes(b"package alpha\n")
            (root / "server/internal/modules/alpha/alpha_test.go").write_bytes(b"package alpha")
            git("add", "server")
            git("commit", "-qm", "go sources without trailing newlines")
            with patch.object(core_size, "ROOT", root):
                self.assertEqual(
                    core_size.count("HEAD"),
                    {
                        "core_lines": 3,
                        "core_test_lines": 0,
                        "modules": {"alpha": {"lines": 1, "test_lines": 1}},
                    },
                )

    def test_ref_validation_rejects_flag_like_or_unknown_refs_cleanly(self):
        for bad_ref in ("", "   ", "-q", "--quiet", "HEAD\nother"):
            with self.subTest(ref=bad_ref):
                with self.assertRaises(ValueError):
                    core_size.count(bad_ref)
                with self.assertRaises(ValueError):
                    core_size.sizes(bad_ref)

        script = Path(__file__).with_name("core_size.py")
        for cli_ref in ("-- --quiet", "nonexistent-ref-deadbeef"):
            args = [sys.executable, str(script), "--no-build", *cli_ref.split()]
            res = subprocess.run(args, capture_output=True, text=True, timeout=15)
            self.assertNotEqual(res.returncode, 0)
            self.assertNotIn("Traceback", res.stderr)

    def test_sizes_closes_and_waits_for_archive_when_tar_fails(self):
        class FakeArchive:
            def __init__(self):
                self.stdout = io.BytesIO(b"tar-data")
                self.returncode = 0
                self.killed = False
                self.waited = False

            def kill(self):
                self.killed = True
                self.returncode = -9

            def wait(self):
                self.waited = True
                return self.returncode

            def __enter__(self):
                return self

            def __exit__(self, exc_type, exc, tb):
                self.stdout.close()
                self.wait()

        fake = FakeArchive()
        with patch.object(core_size.subprocess, "Popen", return_value=fake), \
                patch.object(core_size.subprocess, "run",
                             side_effect=subprocess.CalledProcessError(2, ["tar"])):
            with self.assertRaises(subprocess.CalledProcessError):
                core_size.sizes("HEAD")
        self.assertTrue(fake.killed)
        self.assertTrue(fake.waited)
        self.assertTrue(fake.stdout.closed)


if __name__ == "__main__":
    unittest.main()

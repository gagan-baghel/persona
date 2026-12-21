#!/usr/bin/env python3
"""repository_symlinks reads a symlink from git only where git wrote a stand-in for it (#32941)."""
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import repository_symlinks  # noqa: E402

TARGET = "persona_config.py"


def git(root, *args, data=None):
    return subprocess.run(["git", "-C", str(root), *args], input=data, capture_output=True, check=True,
                          timeout=30).stdout.decode().strip()


def can_symlink(directory):
    try:
        os.symlink(TARGET, Path(directory) / "probe")
    except OSError:  # Windows without Developer Mode or an administrator
        return False
    os.unlink(Path(directory) / "probe")
    return True


class RepositorySymlinksTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix="repository-symlinks-")
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name) / "repo"
        git(Path(directory.name), "init", "-q", str(self.root))
        self.link = self.root / "scripts" / "alias.py"
        self.link.parent.mkdir()

    def record_symlink(self, symlinks):
        """Stage scripts/alias.py as a symlink to TARGET and check it out with core.symlinks set to `symlinks`."""
        git(self.root, "config", "core.symlinks", symlinks)
        blob = git(self.root, "hash-object", "-w", "--stdin", data=TARGET.encode())
        git(self.root, "update-index", "--add", "--cacheinfo", "120000," + blob + ",scripts/alias.py")
        git(self.root, "checkout-index", "-f", "--", "scripts/alias.py")

    def test_a_stand_in_reads_as_the_symlink_git_records(self):
        self.record_symlink("false")
        self.assertFalse(self.link.is_symlink())
        self.assertEqual(self.link.read_text(), TARGET)  # what Git for Windows writes by default
        self.assertEqual(repository_symlinks.checkout_stand_ins(self.root), {"scripts/alias.py": TARGET})
        self.assertTrue(repository_symlinks.is_stand_in(self.link))
        self.assertEqual(repository_symlinks.readlink(self.link), TARGET)

    def test_a_changed_stand_in_is_an_ordinary_file(self):
        self.record_symlink("false")
        self.link.write_text("print('replaced')\n")
        self.assertEqual(repository_symlinks.checkout_stand_ins(self.root), {})
        self.assertFalse(repository_symlinks.is_stand_in(self.link))
        with self.assertRaises(OSError):
            repository_symlinks.readlink(self.link)

    def test_a_file_recorded_as_a_regular_file_is_no_stand_in(self):
        git(self.root, "config", "core.symlinks", "false")
        self.link.write_text(TARGET)
        git(self.root, "add", "scripts/alias.py")
        self.assertEqual(repository_symlinks.checkout_stand_ins(self.root), {})
        with self.assertRaises(OSError):
            repository_symlinks.readlink(self.link)

    def test_where_git_makes_symlinks_only_the_work_tree_counts(self):
        # The index says symlink and the file holds the target, but git would have made a real symlink here: a plain
        # file is a replaced symlink, as before (#32941 must not hide that on macOS and Linux).
        git(self.root, "config", "core.symlinks", "true")
        self.link.write_text(TARGET)
        blob = git(self.root, "hash-object", "-w", "--stdin", data=TARGET.encode())
        git(self.root, "update-index", "--add", "--cacheinfo", "120000," + blob + ",scripts/alias.py")
        self.assertEqual(repository_symlinks.checkout_stand_ins(self.root), {})
        self.assertFalse(repository_symlinks.is_stand_in(self.link))
        with self.assertRaises(OSError):
            repository_symlinks.readlink(self.link)

    def test_a_real_symlink_reads_from_the_work_tree(self):
        if not can_symlink(self.root):
            self.skipTest("this account cannot make symlinks")
        self.record_symlink("true")
        self.assertTrue(self.link.is_symlink())
        self.assertEqual(repository_symlinks.checkout_stand_ins(self.root), {})
        self.assertFalse(repository_symlinks.is_stand_in(self.link))
        self.assertEqual(repository_symlinks.readlink(self.link), TARGET)

    def test_outside_a_repository_there_are_no_stand_ins(self):
        outside = self.root.parent / "plain"
        outside.mkdir()
        (outside / "file.py").write_text(TARGET)
        self.assertEqual(repository_symlinks.checkout_stand_ins(outside), {})
        self.assertFalse(repository_symlinks.is_stand_in(outside / "file.py"))


if __name__ == "__main__":
    unittest.main()

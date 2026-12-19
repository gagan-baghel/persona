#!/usr/bin/env python3
"""file_modes says what this system really reports (#32939): run here, on macOS, Linux and Windows alike."""
import os
from pathlib import Path
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import file_modes  # noqa: E402


class FileModesTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix="file-modes-")
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)

    def test_the_rule_is_posix_file_mode_everywhere_but_windows(self):
        self.assertEqual(file_modes.POSIX_FILE_MODE, os.name != "nt")

    def test_reported_bits_are_what_stat_reports_after_chmod_and_open(self):
        for mode in (0o600, 0o640, 0o644, 0o400, 0o444, 0o755, 0o700, 0o500):
            with self.subTest(mode=oct(mode)):
                made = self.root / ("made-%o" % mode)
                os.close(os.open(made, os.O_WRONLY | os.O_CREAT | os.O_EXCL, mode))
                os.chmod(made, mode)  # os.open's mode passes the umask; chmod does not
                file_modes.assert_mode(self, made, mode)
                with self.subTest(kind="folder"):
                    folder = self.root / ("folder-%o" % mode)
                    folder.mkdir()
                    folder.chmod(mode)
                    try:
                        file_modes.assert_mode(self, folder, mode)
                    finally:
                        folder.chmod(0o700)
                with self.subTest(kind="program"):
                    program = self.root / ("program-%o.exe" % mode)
                    program.write_bytes(b"")
                    program.chmod(mode)
                    file_modes.assert_mode(self, program, mode)
                    program.chmod(0o600)
                made.chmod(0o600)  # a read-only file is one Windows won't delete with the folder

    def test_a_different_mode_still_fails(self):
        path = self.root / "secret"
        path.write_bytes(b"")
        path.chmod(0o400)
        with self.assertRaises(AssertionError):
            file_modes.assert_mode(self, path, 0o600)  # read-only is the one bit Windows keeps
        path.chmod(0o600)
        if file_modes.POSIX_FILE_MODE:
            with self.assertRaises(AssertionError):
                file_modes.assert_mode(self, path, 0o644)

    def test_umask_is_what_os_umask_reads_back(self):
        previous = os.umask(0o022)
        try:
            for mask in (0o002, 0o022, 0o077, 0o222, 0o244, 0o700, 0o777):
                with self.subTest(mask=oct(mask)):
                    os.umask(mask)
                    self.assertEqual(os.umask(mask), file_modes.umask(mask))
        finally:
            os.umask(previous)

    def test_stat_bits_follow_the_permission_bits_and_the_kind(self):
        self.assertEqual(file_modes.reported(0o600), 0o600 if file_modes.POSIX_FILE_MODE else 0o666)
        self.assertEqual(file_modes.reported(0o700, directory=True), 0o700 if file_modes.POSIX_FILE_MODE else 0o777)
        self.assertEqual(file_modes.reported(0o444), 0o444)
        self.assertEqual(file_modes.reported(0o555, directory=True), 0o555)
        self.assertEqual(file_modes.reported(0o755, program=True), 0o755 if file_modes.POSIX_FILE_MODE else 0o777)


if __name__ == "__main__":
    unittest.main()

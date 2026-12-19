import os
from pathlib import Path
import struct
import subprocess
import sys
import tempfile
import unittest
import zlib

import android_shots_diff as shots


class ScreenshotComparisonTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.before = Path(temp.name) / "before"
        self.after = Path(temp.name) / "after"
        self.before.mkdir()
        self.after.mkdir()

    def compare(self, *args):
        script = Path(shots.__file__).resolve()
        return subprocess.run([sys.executable, "-I", "-B", str(script), str(self.before), str(self.after), *args],
                              capture_output=True, text=True, timeout=5)

    def test_identical_unreadable_pair_does_not_pass(self):
        for directory in (self.before, self.after):
            (directory / "broken.png").write_bytes(b"not a screenshot")
            shots.write_png(directory / "valid.png", 1, 1, b"\x00\x11\x22\xff")
        result = self.compare()
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertIn("读不了  broken.png", result.stdout)
        self.assertIn("相同  valid.png", result.stdout)

    def test_failed_input_read_does_not_abort_other_pairs(self):
        (self.before / "broken.png").symlink_to("missing")
        shots.write_png(self.after / "broken.png", 1, 1, b"\x00\x11\x22\xff")
        for directory in (self.before, self.after):
            shots.write_png(directory / "valid.png", 1, 1, b"\x00\x11\x22\xff")
        result = self.compare()
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertIn("相同  valid.png", result.stdout)

    def test_valid_pairs_keep_equality_and_difference_statuses(self):
        for directory in (self.before, self.after):
            shots.write_png(directory / "frame.png", 1, 1, b"\x00\x11\x22\xff")
        self.assertEqual(self.compare().returncode, 0)
        shots.write_png(self.after / "frame.png", 1, 1, b"\x33\x11\x22\xff")
        result = self.compare()
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn("不同  frame.png", result.stdout)

    def test_diff_directory_cannot_alias_an_input(self):
        before = self.before / "frame.png"
        after = self.after / "frame.png"
        shots.write_png(before, 1, 1, b"\x00\x00\x00\xff")
        shots.write_png(after, 1, 1, b"\xff\xff\xff\xff")
        originals = before.read_bytes(), after.read_bytes()
        alias = self.before.parent / "alias"
        alias.symlink_to(self.after, target_is_directory=True)
        for target in (self.before, self.after, alias):
            with self.subTest(target=target.name):
                result = self.compare("--diff", str(target))
                self.assertEqual(result.returncode, 2, result.stderr)
                self.assertEqual((before.read_bytes(), after.read_bytes()), originals)

    def test_diff_replaces_link_without_writing_through_it(self):
        before = self.before / "frame.png"
        after = self.after / "frame.png"
        shots.write_png(before, 1, 1, b"\x00\x00\x00\xff")
        shots.write_png(after, 1, 1, b"\xff\xff\xff\xff")
        originals = before.read_bytes(), after.read_bytes()
        for link in ("hard", "symbolic"):
            with self.subTest(link=link):
                destination = self.before.parent / link
                destination.mkdir()
                output = destination / "frame.png"
                if link == "hard":
                    os.link(before, output)
                else:
                    output.symlink_to(after)
                result = self.compare("--diff", str(destination))
                self.assertEqual(result.returncode, 1, result.stderr)
                self.assertEqual((before.read_bytes(), after.read_bytes()), originals)
                self.assertFalse(output.is_symlink())
                self.assertEqual(shots.decode_png(output.read_bytes()).rgba, shots.MAGENTA)
                self.assertEqual(list(destination.iterdir()), [output])

    @staticmethod
    def _chunk(kind, body):
        return struct.pack(">I", len(body)) + kind + body + struct.pack(">I", zlib.crc32(kind + body) & 0xFFFFFFFF)

    def test_corrupted_crc_missing_iend_and_zero_dimensions_fail_closed(self):
        valid_path = self.before.parent / "sample.png"
        shots.write_png(valid_path, 1, 1, b"\x11\x22\x33\xff")
        valid = valid_path.read_bytes()
        bad_crc = valid[:-13] + bytes([valid[-13] ^ 0xFF]) + valid[-12:]
        no_iend = valid[:-12]
        trailing = valid + b"\x00"
        zero_width = (shots.PNG_SIGNATURE
                      + self._chunk(b"IHDR", struct.pack(">IIBBBBB", 0, 1, 8, 6, 0, 0, 0))
                      + self._chunk(b"IDAT", zlib.compress(b"\x00"))
                      + self._chunk(b"IEND", b""))
        for label, broken in (("bad_crc", bad_crc), ("no_iend", no_iend),
                              ("trailing", trailing), ("zero_width", zero_width)):
            with self.subTest(case=label):
                with self.assertRaises(ValueError):
                    shots.decode_png(broken)
                for directory in (self.before, self.after):
                    (directory / "broken.png").write_bytes(broken)
                result = self.compare()
                self.assertEqual(result.returncode, 2)

    def test_truncated_mid_scanline_idat_reports_unreadable_without_traceback(self):
        truncated = (shots.PNG_SIGNATURE
                     + self._chunk(b"IHDR", struct.pack(">IIBBBBB", 2, 1, 8, 6, 0, 0, 0))
                     + self._chunk(b"IDAT", zlib.compress(b"\x00\x11\x22"))
                     + self._chunk(b"IEND", b""))
        (self.before / "a_trunc.png").write_bytes(truncated)
        shots.write_png(self.after / "a_trunc.png", 2, 1, b"\x00\x11\x22\xff\x33\x44\x55\xff")
        for directory in (self.before, self.after):
            shots.write_png(directory / "z_valid.png", 1, 1, b"\x00\x11\x22\xff")
        result = self.compare()
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertNotIn("Traceback", result.stderr)
        self.assertIn("读不了  a_trunc.png", result.stdout)
        self.assertIn("相同  z_valid.png", result.stdout)

        gif_bytes = (b"GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff"
                     b"!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;")
        with self.assertRaises(ValueError):
            shots.load(gif_bytes)

    def test_invalid_tolerance_and_empty_ignore_glob_exit_with_argument_error(self):
        for directory in (self.before, self.after):
            shots.write_png(directory / "frame.png", 1, 1, b"\x00\x11\x22\xff")
        for bad_args in (("--tolerance", "-1"), ("--tolerance", "256"), ("--ignore", "=0,0,1,1")):
            with self.subTest(args=bad_args):
                result = self.compare(*bad_args)
                self.assertEqual(result.returncode, 2)


if __name__ == "__main__":
    unittest.main()

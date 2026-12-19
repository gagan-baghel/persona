#!/usr/bin/env python3
"""Regression tests for scripts/release/check_bundle_strings.py."""
import io
import plistlib
import subprocess
import sys
import tempfile
import unittest
from contextlib import redirect_stdout
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_bundle_strings  # noqa: E402


def _write_plist(path: Path, payload) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(plistlib.dumps(payload, fmt=plistlib.FMT_XML))


def _fake_plutil(cmd, **kwargs):
    assert cmd[:4] == ["plutil", "-convert", "xml1", "-o"]
    return subprocess.CompletedProcess(cmd, 0, stdout=Path(cmd[-1]).read_bytes(), stderr=b"")


class CheckBundleStringsTest(unittest.TestCase):
    def test_walks_nested_watch_app_watch_extension_and_extensions_dir(self):
        with tempfile.TemporaryDirectory() as tmp:
            app = Path(tmp) / "Persona.app"
            _write_plist(app / "Info.plist", {"NSFaceIDUsageDescription": "Unlock Persona with Face ID."})
            watch_app = app / "Watch" / "PersonaWatch.app"
            _write_plist(watch_app / "Info.plist", {"NSMicrophoneUsageDescription": "Record voice notes."})
            watch_ext = watch_app / "PlugIns" / "WatchWidgets.appex"
            _write_plist(watch_ext / "Info.plist", {"NSCameraUsageDescription": "NSCameraUsageDescription"})
            ext = app / "Extensions" / "Extra.appex"
            _write_plist(ext / "Info.plist", {"NSContactsUsageDescription": "   "})

            with mock.patch.object(check_bundle_strings.subprocess, "run", side_effect=_fake_plutil):
                buf = io.StringIO()
                with redirect_stdout(buf):
                    rc = check_bundle_strings.main(app)

            self.assertEqual(rc, 1, buf.getvalue())
            self.assertIn("WatchWidgets.appex", buf.getvalue())
            self.assertIn("Extra.appex", buf.getvalue())

    def test_rejects_non_string_values_in_info_plist_strings(self):
        with tempfile.TemporaryDirectory() as tmp:
            app = Path(tmp) / "Persona.app"
            _write_plist(app / "Info.plist", {"NSFaceIDUsageDescription": "Unlock Persona with Face ID."})
            _write_plist(
                app / "en.lproj" / "InfoPlist.strings",
                {
                    "NSFaceIDUsageDescription": ["unexpected-list"],
                    "NSCameraUsageDescription": 123,
                    "NSMicrophoneUsageDescription": True,
                },
            )

            with mock.patch.object(check_bundle_strings.subprocess, "run", side_effect=_fake_plutil):
                problems = check_bundle_strings.check(app)

            self.assertEqual(len(problems), 3, problems)

    def test_rejects_whitespace_padded_placeholder_keys(self):
        with tempfile.TemporaryDirectory() as tmp:
            app = Path(tmp) / "Persona.app"
            _write_plist(app / "Info.plist", {"NSFaceIDUsageDescription": " NSFaceIDUsageDescription\n"})
            _write_plist(
                app / "en.lproj" / "InfoPlist.strings",
                {"NSCameraUsageDescription": "NSCameraUsageDescription "},
            )

            with mock.patch.object(check_bundle_strings.subprocess, "run", side_effect=_fake_plutil):
                problems = check_bundle_strings.check(app)

            self.assertEqual(len(problems), 2, problems)

    def test_handles_non_dict_plist_roots_without_crashing(self):
        with tempfile.TemporaryDirectory() as tmp:
            app = Path(tmp) / "Persona.app"
            _write_plist(app / "Info.plist", ["not-a-dict"])
            problems = check_bundle_strings.check(app)
            self.assertEqual(len(problems), 1)
            self.assertIn("not a dictionary", problems[0])

            _write_plist(app / "Info.plist", {"NSFaceIDUsageDescription": "Unlock Persona with Face ID."})
            _write_plist(app / "en.lproj" / "InfoPlist.strings", ["not-a-dict"])
            with mock.patch.object(check_bundle_strings.subprocess, "run", side_effect=_fake_plutil):
                problems = check_bundle_strings.check(app)
            self.assertEqual(len(problems), 1)
            self.assertIn("not a dictionary", problems[0])

    def test_load_strings_passes_timeout_to_plutil(self):
        with tempfile.TemporaryDirectory() as tmp:
            strings_path = Path(tmp) / "InfoPlist.strings"
            _write_plist(strings_path, {"NSFaceIDUsageDescription": "Unlock Persona."})
            seen_kwargs = {}

            def record(cmd, **kwargs):
                seen_kwargs.update(kwargs)
                return _fake_plutil(cmd, **kwargs)

            with mock.patch.object(check_bundle_strings.subprocess, "run", side_effect=record):
                loaded = check_bundle_strings.load_strings(strings_path)

            self.assertEqual(loaded, {"NSFaceIDUsageDescription": "Unlock Persona."})
            self.assertIsNotNone(seen_kwargs.get("timeout"))
            self.assertGreater(seen_kwargs["timeout"], 0)

    def test_valid_ios_and_macos_bundles_pass(self):
        with tempfile.TemporaryDirectory() as tmp:
            app = Path(tmp) / "Persona.app"
            _write_plist(app / "Contents" / "Info.plist", {"NSFaceIDUsageDescription": "Unlock Persona."})
            _write_plist(
                app / "Contents" / "Resources" / "en.lproj" / "InfoPlist.strings",
                {"NSFaceIDUsageDescription": "Unlock Persona."},
            )
            ext = app / "Contents" / "PlugIns" / "Share.appex"
            _write_plist(ext / "Contents" / "Info.plist", {"NSPhotoLibraryUsageDescription": "Share photos."})

            with mock.patch.object(check_bundle_strings.subprocess, "run", side_effect=_fake_plutil):
                buf = io.StringIO()
                with redirect_stdout(buf):
                    rc = check_bundle_strings.main(app)

            self.assertEqual(rc, 0, buf.getvalue())


if __name__ == "__main__":
    unittest.main()

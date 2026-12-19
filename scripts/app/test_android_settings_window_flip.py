#!/usr/bin/env python3
"""Unit tests for the checked device commands and bounded cleanup in the Settings window regression."""
import io
from pathlib import Path
import subprocess
import tempfile
import unittest
from contextlib import redirect_stdout
from unittest import mock

import android_settings_window_flip as flip


class DeviceCommandTest(unittest.TestCase):
    @mock.patch("android_settings_window_flip.subprocess.run")
    def test_a_nonzero_adb_status_is_a_failure(self, run):
        run.return_value = subprocess.CompletedProcess(["adb", "shell", "wm", "size", "reset"], 1, "", "denied")
        with self.assertRaises(RuntimeError) as caught:
            flip.Device("emulator-5604").run("shell", "wm", "size", "reset")
        self.assertIn("denied", str(caught.exception))

    @mock.patch("android_settings_window_flip.subprocess.run")
    def test_an_adb_timeout_has_a_timeout_verdict_type(self, run):
        run.side_effect = subprocess.TimeoutExpired(["adb", "shell", "wm", "size"], 30)
        with self.assertRaises(Exception) as caught:
            flip.Device("emulator-5604").run("shell", "wm", "size")
        self.assertIsInstance(caught.exception, RuntimeError)
        self.assertIn("timed out", str(caught.exception))


class DisplayReadbackTest(unittest.TestCase):
    def setUp(self):
        self.verify = getattr(flip, "verify_display", None)
        self.assertTrue(callable(self.verify), "the display readback check is missing")
        self.device = mock.Mock()
        self.device.shell.side_effect = [
            "Physical size: 2560x1600\nOverride size: 1200x900\n",
            "Physical density: 320\nOverride density: 160\n",
        ]

    def test_the_actual_override_size_and_density_can_match(self):
        self.verify(self.device, "1200x900", 160)

    def test_a_size_mismatch_is_a_failure(self):
        with self.assertRaises(RuntimeError):
            self.verify(self.device, "900x1200", 160)


class CleanupTest(unittest.TestCase):
    def test_runner_restores_the_prior_overrides_on_success_and_failure(self):
        for initial, fail in (({}, False), ({"density": "240"}, False),
                              ({"size": "1800x1440", "density": "240"}, True)):
            with self.subTest(initial=initial, fail=fail), tempfile.TemporaryDirectory() as directory:
                overrides = initial.copy()

                def shell(*args):
                    if args in (("wm", "size"), ("wm", "density")):
                        field = args[1]
                        physical = "2560x1600" if field == "size" else "320"
                        override = f"\nOverride {field}: {overrides[field]}" if field in overrides else ""
                        return f"Physical {field}: {physical}{override}"
                    if args[0].startswith("wm ") or args[0] == "wm":
                        for command in " ".join(args).split(" && "):
                            _, field, value = command.split()
                            if value == "reset":
                                overrides.pop(field, None)
                            else:
                                overrides[field] = value
                    if args[:2] == ("am", "start") and fail:
                        raise flip.FlipFailure("synthetic launch failure")

                device = mock.Mock()
                device.shell.side_effect = shell
                device.pid.return_value = "42"
                device.fatal_count.return_value = 0
                process = mock.Mock()
                process.poll.return_value = 0
                output = Path(directory) / "output"
                args = ["-s", "emulator-5604", "--mock-port", "19001", "--rounds", "1", "--out", str(output)]
                with (mock.patch.object(flip, "Device", return_value=device),
                      mock.patch.object(flip.subprocess, "Popen", return_value=process),
                      mock.patch.object(flip.time, "sleep"), redirect_stdout(io.StringIO()) as stdout):
                    result = flip.main(args)
                self.assertEqual(result, int(fail), stdout.getvalue())
                self.assertEqual(overrides, initial)
                device.run.assert_any_call("reverse", "--remove", "tcp:19001")

    def test_cleanup_attempts_density_restore_when_size_restore_fails(self):
        device = mock.Mock()
        device.shell.side_effect = [flip.FlipFailure("size rejected"), None, "Physical size: 2560x1600",
                                    "Physical density: 320\nOverride density: 240"]
        with self.assertRaisesRegex(flip.FlipFailure, "size rejected.*display overrides did not return"):
            flip.cleanup(device, None, None, 19001, True, ("1800x1440", "240"))
        device.shell.assert_any_call("wm", "density", "240")
        device.run.assert_called_once_with("reverse", "--remove", "tcp:19001")

    def test_an_unresponsive_mock_is_killed_and_the_timeout_is_reported(self):
        stop = getattr(flip, "stop_mock", None)
        self.assertTrue(callable(stop), "the bounded mock stop is missing")
        process = mock.Mock()
        process.poll.return_value = None
        process.wait.side_effect = [subprocess.TimeoutExpired("mock", 10), 0]
        with self.assertRaises(RuntimeError) as caught:
            stop(process)
        process.kill.assert_called_once_with()
        self.assertIn("mock hub", str(caught.exception))


class VerdictTest(unittest.TestCase):
    def setUp(self):
        self.execute = getattr(flip, "execute", None)
        self.assertTrue(callable(self.execute), "the testable execution entry is missing")
        self.args = ["-s", "emulator-5604", "--mock-port", "19001"]

    def verdict(self, effect):
        output = io.StringIO()
        behavior = {"side_effect": effect} if isinstance(effect, Exception) else {"return_value": effect}
        with mock.patch("android_settings_window_flip.execute", **behavior):
            with redirect_stdout(output):
                status = flip.main(self.args)
        return status, output.getvalue()

    def test_success_has_one_pass_line_and_a_zero_status(self):
        status, output = self.verdict("0 of 1 rounds crashed")
        self.assertEqual(0, status)
        self.assertEqual("PASS: 0 of 1 rounds crashed\n", output)

    def test_a_command_failure_has_one_fail_line_and_a_nonzero_status(self):
        status, output = self.verdict(flip.FlipFailure("wm failed"))
        self.assertNotEqual(0, status)
        self.assertEqual("FAIL: wm failed\n", output)

    def test_a_timeout_has_one_timeout_line_and_a_nonzero_status(self):
        status, output = self.verdict(flip.FlipTimeout("adb timed out"))
        self.assertNotEqual(0, status)
        self.assertEqual("TIMEOUT: adb timed out\n", output)


if __name__ == "__main__":
    unittest.main()

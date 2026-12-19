#!/usr/bin/env python3
"""Unit tests for harmony/scripts/pushkit-test-send.py."""

import json
import os
import subprocess
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "harmony" / "scripts" / "pushkit-test-send.py"


def run_script(args, env_overrides=None, clear_agc_env=True):
    env = os.environ.copy()
    if clear_agc_env:
        for key in (
            "AGC_CLIENT_ID",
            "AGC_CLIENT_SECRET",
            "AGC_PROJECT_ID",
            "PUSHKIT_DEVICE_TOKEN",
            "AGC_OAUTH_URL",
            "AGC_PUSH_BASE_URL",
        ):
            env.pop(key, None)
    if env_overrides:
        env.update(env_overrides)
    return subprocess.run(
        [sys.executable, str(SCRIPT), *args],
        capture_output=True,
        text=True,
        env=env,
        check=False,
    )


class PushKitTestSendTests(unittest.TestCase):
    def test_missing_env_fails_closed_without_leaking_values(self):
        proc = run_script(["--dry-run"])
        self.assertNotEqual(proc.returncode, 0)
        self.assertIn("AGC_CLIENT_ID", proc.stderr)
        self.assertIn("AGC_CLIENT_SECRET", proc.stderr)
        self.assertIn("AGC_PROJECT_ID", proc.stderr)
        self.assertIn("PUSHKIT_DEVICE_TOKEN", proc.stderr)
        self.assertEqual(proc.stdout.strip(), "")

        partial = run_script(
            ["--dry-run"],
            env_overrides={
                "AGC_CLIENT_ID": "client-1234567890",
                "AGC_CLIENT_SECRET": "super-secret-value-99",
                "AGC_PROJECT_ID": "proj-12345",
            },
        )
        self.assertNotEqual(partial.returncode, 0)
        self.assertIn("PUSHKIT_DEVICE_TOKEN", partial.stderr)
        self.assertNotIn("super-secret-value-99", partial.stderr)

    def test_channel_validation_rejects_unknown_channel(self):
        proc = run_script(
            ["--dry-run", "--channel", "INVALID_CHAN"],
            env_overrides={
                "AGC_CLIENT_ID": "client-1234567890",
                "AGC_CLIENT_SECRET": "super-secret-value-99",
                "AGC_PROJECT_ID": "proj-12345",
                "PUSHKIT_DEVICE_TOKEN": "A1B2C3D4E5F6G7H8W9X0",
            },
        )
        self.assertNotEqual(proc.returncode, 0)
        self.assertIn("invalid choice", proc.stderr)

    def test_dry_run_formats_payload_for_all_channels_and_never_leaks_raw_secrets(self):
        raw_token = "A1B2C3D4E5F6G7H8I9J0W9X0"
        raw_client_id = "agc-client-id-987654321"
        raw_secret = "agc-client-secret-top-secret-42"
        expected_cases = [
            ("DEFAULT", "0"),
            ("BACKGROUND", "1"),
            ("IM", "2"),
            ("VoIP", "10"),
        ]
        for channel, push_type in expected_cases:
            with self.subTest(channel=channel):
                proc = run_script(
                    [
                        "--dry-run",
                        "--channel",
                        channel,
                        "--title",
                        "Review Needed",
                        "--body",
                        "Agent waiting for sign-off",
                        "--profile",
                        "hub-1",
                        "--manager",
                        "mgr-1",
                        "--machine",
                        "mac-1",
                        "--session",
                        "sess-1",
                    ],
                    env_overrides={
                        "AGC_CLIENT_ID": raw_client_id,
                        "AGC_CLIENT_SECRET": raw_secret,
                        "AGC_PROJECT_ID": "proj-98765",
                        "PUSHKIT_DEVICE_TOKEN": raw_token,
                    },
                )
                self.assertEqual(proc.returncode, 0, proc.stderr)
                combined = proc.stdout + "\n" + proc.stderr
                self.assertNotIn(raw_token, combined)
                self.assertNotIn(raw_secret, combined)
                self.assertNotIn(raw_client_id, combined)

                data = json.loads(proc.stdout)
                self.assertTrue(data["dry_run"])
                self.assertEqual(data["channel"], channel)
                self.assertEqual(data["masked_token"], "A1B2C3...W9X0")
                self.assertEqual(data["oauth_request"]["body"]["client_secret"], "***")
                push_req = data["push_request"]
                self.assertEqual(
                    push_req["url"],
                    "https://push-api.cloud.huawei.com/v3/proj-98765/messages:send",
                )
                self.assertEqual(push_req["headers"]["push-type"], push_type)
                self.assertEqual(push_req["headers"]["Authorization"], "Bearer ***")
                self.assertEqual(push_req["body"]["target"]["token"], ["A1B2C3...W9X0"])

                extra = json.loads(push_req["body"]["payload"]["extraData"])
                self.assertEqual(extra["channel"], channel)
                self.assertEqual(extra["title"], "Review Needed")
                self.assertEqual(extra["body"], "Agent waiting for sign-off")
                self.assertEqual(extra["profile"], "hub-1")
                self.assertEqual(extra["manager"], "mgr-1")
                self.assertEqual(extra["machine"], "mac-1")
                self.assertEqual(extra["session"], "sess-1")
                if channel == "DEFAULT":
                    self.assertIn("notification", push_req["body"]["payload"])
                    self.assertEqual(push_req["body"]["payload"]["notification"]["title"], "Review Needed")
                else:
                    self.assertNotIn("notification", push_req["body"]["payload"])

    def test_short_token_is_fully_masked_in_dry_run(self):
        short_token = "tok12345"
        proc = run_script(
            ["--dry-run", "--token", short_token],
            env_overrides={
                "AGC_CLIENT_ID": "cid-1234567890",
                "AGC_CLIENT_SECRET": "sec-1234567890",
                "AGC_PROJECT_ID": "proj-1",
            },
        )
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertNotIn(short_token, proc.stdout)
        data = json.loads(proc.stdout)
        self.assertEqual(data["masked_token"], "***")


if __name__ == "__main__":
    unittest.main()

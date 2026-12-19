#!/usr/bin/env python3
"""check_push_relay.py: which relay addresses a release can ship, and what it reads from the archived App (#25892).
release.sh running it end to end: test_release_debug_guard.py, ReleasePushRelayGateTest."""
import json
import os
import plistlib
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import check_push_relay as relay  # noqa: E402

RELAY = "https://relay.example.com/relay"


class ProblemTest(unittest.TestCase):
    def test_an_https_address_with_a_host_is_shippable(self):
        for value in (RELAY, "https://relay.example.com", "https://relay.example.com:8443/relay"):
            with self.subTest(value=value):
                self.assertEqual(relay.problem(value), "")

    def test_what_the_app_or_the_hub_would_not_use_is_named(self):
        # The App registers only with https (PushRelay.swift); the hub ignores a relay with a query (push.go).
        cases = {None: "is empty", "": "is empty", "   ": "is empty", 3: "is empty",
                 " " + RELAY: "is not a plain URL", "$(PERSONA_PUSH_RELAY)": "is not a plain URL",
                 "https:/$()/relay.example.com/relay": "is not a plain URL",
                 "http://relay.example.com/relay": "is not an https URL", "relay.example.com/relay": "is not an https URL",
                 "https:///relay": "has no host", "https://relay.example.com:port/relay": "is not a URL",
                 "https://user@relay.example.com/relay": "carries credentials",
                 "https://relay.example.com/a b": "is not a plain URL",
                 "https://relay.example.com/\nrelay": "is not a plain URL",
                 RELAY + "?token=1": "has a query or fragment", RELAY + "#x": "has a query or fragment",
                 RELAY + "?": "has a query or fragment"}
        for value, why in cases.items():
            with self.subTest(value=value):
                self.assertEqual(relay.problem(value), why)


class CheckTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix="persona-push-relay-")
        self.addCleanup(temp.cleanup)
        self.app = Path(temp.name, "Persona.app")
        self.app.mkdir()

    def ship(self, plist, fmt=plistlib.FMT_BINARY):
        (self.app / "Info.plist").write_bytes(plistlib.dumps(plist, fmt=fmt))

    def test_the_config_must_name_a_relay(self):
        self.assertEqual(relay.check_config({"app": {"push_relay": RELAY}}, {}), [])
        for cfg in ({}, {"app": {}}, {"app": {"push_relay": ""}}):
            with self.subTest(cfg=cfg):
                errors = relay.check_config(cfg, {})
                self.assertEqual(errors[0], "app.push_relay in the release config is empty.")
                self.assertIn("PERSONA_PUSH_RELAY", errors[1])

    def test_the_archived_app_ships_the_configured_relay(self):
        cfg = {"app": {"push_relay": RELAY + "/"}}  # persona_config.py writes it without the trailing slash
        for fmt in (plistlib.FMT_BINARY, plistlib.FMT_XML):
            with self.subTest(fmt=fmt):
                self.ship({"PersonaPushRelay": RELAY}, fmt)
                self.assertEqual(relay.check_bundle(str(self.app), cfg, {}), [])
        for plist, why in (({}, "is empty"), ({"PersonaPushRelay": ""}, "is empty"),
                           ({"PersonaPushRelay": "https://other.example.com/relay"},
                            "is not the release config's app.push_relay")):
            with self.subTest(plist=plist):
                self.ship(plist)
                errors = relay.check_bundle(str(self.app), cfg, {})
                self.assertEqual(len(errors), 1)
                self.assertTrue(errors[0].startswith("PersonaPushRelay in the archived Persona.app " + why), errors)

    def test_macos_contents_info_plist_and_trailing_slashes_work(self):
        cfg = {"app": {"push_relay": RELAY + "/"}}
        mac_app = self.app.parent / "PersonaMac.app"
        (mac_app / "Contents").mkdir(parents=True)
        (mac_app / "Contents" / "Info.plist").write_bytes(plistlib.dumps({"PersonaPushRelay": RELAY + "/"}))
        self.assertEqual(relay.check_bundle(str(mac_app) + "/", cfg, {}), [])
        (mac_app / "Contents" / "Info.plist").write_bytes(plistlib.dumps({}))
        errors = relay.check_bundle(str(mac_app) + "/", cfg, {})
        self.assertEqual(len(errors), 1)
        self.assertTrue(errors[0].startswith("PersonaPushRelay in the archived PersonaMac.app is empty"), errors)

    def test_an_unreadable_info_plist_fails(self):
        self.assertIn("cannot read", relay.check_bundle(str(self.app), {}, {})[0])
        (self.app / "Info.plist").write_bytes(b"not a plist")
        self.assertIn("cannot read", relay.check_bundle(str(self.app), {}, {})[0])
        self.ship(["a list"])
        self.assertIn("is not a dictionary", relay.check_bundle(str(self.app), {}, {})[0])

    def test_only_the_explicit_opt_out_skips_both_checks(self):
        self.ship({})
        for value, skipped in (("1", True), ("0", False), ("", False), ("yes", False)):
            with self.subTest(value=value):
                env = {relay.OPT_OUT: value}
                self.assertEqual(relay.check_config({}, env) == [], skipped)
                self.assertEqual(relay.check_bundle(str(self.app), {}, env) == [], skipped)

    def test_the_command_reads_the_release_config_and_never_prints_the_address(self):
        config = self.app.parent / "config.json"
        secret_relay = "https://relay.example.com/relay?secret-looking-value"
        config.write_text(json.dumps({"app": {"push_relay": secret_relay}}), encoding="utf-8")
        env = {"PATH": "/usr/bin:/bin", "HOME": str(self.app.parent), "PERSONA_CONFIG": str(config)}
        for args in (["config"], ["bundle", str(self.app)]):
            with self.subTest(args=args):
                self.ship({"PersonaPushRelay": secret_relay})
                result = subprocess.run([sys.executable, str(HERE / "check_push_relay.py"), *args], env=env,
                                        capture_output=True, text=True, timeout=30)
                self.assertEqual(result.returncode, 1, result.stderr)
                self.assertIn("has a query or fragment", result.stderr)
                self.assertNotIn("secret-looking-value", result.stdout + result.stderr)
        usage = subprocess.run([sys.executable, str(HERE / "check_push_relay.py")], env=env, capture_output=True,
                               text=True, timeout=30)
        self.assertEqual(usage.returncode, 2)

    def test_a_passing_check_says_so_in_one_line_without_the_address(self):
        # A hosted release log shows the archive carries the relay (#26216), never the address or its host.
        config = self.app.parent / "config.json"
        config.write_text(json.dumps({"app": {"push_relay": RELAY}}), encoding="utf-8")
        self.ship({"PersonaPushRelay": RELAY})
        env = {"PATH": "/usr/bin:/bin", "HOME": str(self.app.parent), "PERSONA_CONFIG": str(config)}
        for args, line in ((["config"], "push relay: configured in the release config"),
                           (["bundle", str(self.app)],
                            "push relay: configured, Info.plist PersonaPushRelay matches the release config")):
            with self.subTest(args=args):
                result = subprocess.run([sys.executable, str(HERE / "check_push_relay.py"), *args], env=env,
                                        capture_output=True, text=True, timeout=30)
                self.assertEqual((result.returncode, result.stdout, result.stderr), (0, line + "\n", ""))
                self.assertEqual(relay.PASSED[args[0]], line)
                self.assertNotIn("relay.example.com", result.stdout + result.stderr)
                opted = subprocess.run([sys.executable, str(HERE / "check_push_relay.py"), *args],
                                       env={**env, relay.OPT_OUT: "1"}, capture_output=True, text=True, timeout=30)
                self.assertEqual(opted.returncode, 0)
                self.assertNotIn("configured", opted.stdout)  # skipped, so nothing is confirmed


if __name__ == "__main__":
    unittest.main()

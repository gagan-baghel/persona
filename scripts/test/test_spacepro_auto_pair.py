import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
ADB = """#!/usr/bin/env python3
import json, os, re, shlex, sys
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

state = Path(os.environ["PAIR_TEST_STATE"])
scenario = os.environ["PAIR_TEST_SCENARIO"]
args = sys.argv[1:]
with (state / "commands").open("a") as log:
    log.write(json.dumps(args) + "\\n")
if args == ["devices"]:
    print("List of devices attached")
    print("usb-test device")
    if scenario == "multiple":
        print("wireless-test device")
    sys.exit(0)
if args[:2] != ["-s", "usb-test"]:
    sys.exit(1)
args = args[2:]
if args == ["get-state"]:
    print("device")
elif args == ["reverse", "--list"]:
    if scenario != "empty":
        print("usb tcp:18660 tcp:" + ("15443" if scenario == "conflict" else "18660"))
elif args[:2] == ["reverse", "--no-rebind"] and args[2] == args[3] and args[2] in ("tcp:18660", "tcp:18662"):
    pass
elif args[0] == "shell":
    cmd = shlex.split(args[2]) if args[1] == "-T" else args[1:]
    if cmd[:3] == ["run-as", "com.example.persona.spacepro", "true"]:
        sys.exit(int(scenario == "release"))
    if cmd[:2] == ["run-as", "com.example.persona.spacepro"]:
        method, *params = cmd[2:]
        if method == "sh":
            path = re.fullmatch(r"umask 077 && mkdir -p cache && cat > (cache/spacepro-pair-[a-f0-9]{32})", params[1])
            assert path
            token = (state / "issued").read_text()
            values = parse_qs(urlsplit(sys.stdin.read()).query)
            assert values == {"url": ["http://127.0.0.1:18660"], "token": [token]}
            (state / path[1]).touch()
        elif method == "test":
            sys.exit(0 if (state / params[1]).is_file() else 1)
        elif method == "rm":
            for path in params[1:]:
                (state / path).unlink(missing_ok=True)
        else:
            sys.exit(2)
    elif cmd[:3] == ["am", "start", "-W"]:
        assert "-d" not in cmd
        assert cmd[-4:-1] == ["persona.spacepro.action.IMPORT_PAIRING", "--es", "persona.spacepro.EXTRA_PAIR_REQUEST"]
        if scenario == "launch-error":
            print("Error: target unavailable"); sys.exit(0)
        pending = state / "cache" / ("spacepro-pair-" + cmd[-1])
        if scenario != "old-apk":
            pending.unlink()
            pending.with_suffix(".accepted").touch()
    else:
        sys.exit(2)
else:
    sys.exit(2)
"""
HUB = """#!/usr/bin/env python3
from pathlib import Path
import os
state = Path(os.environ['PAIR_TEST_STATE'])
(state / 'minted').touch()
print('persona://pair?url=https%3A%2F%2Fhub.example&token=' + (state / 'issued').read_text())
"""


class SpaceProAutoPairTest(unittest.TestCase):
    def setUp(self):
        context = tempfile.TemporaryDirectory()
        self.addCleanup(context.cleanup)
        self.state = Path(context.name)
        (self.state / "cache").mkdir()
        self.code = secrets.token_hex(16)
        (self.state / "issued").write_text(self.code)
        for name, source in {"adb": ADB, "persona-hub": HUB, "curl": "#!/bin/sh\nexit 0\n"}.items():
            path = self.state / name
            path.write_text(source)
            path.chmod(0o700)

    def run_case(self, scenario, *options):
        env = {**os.environ, "PATH": str(self.state) + os.pathsep + os.environ["PATH"],
               "ADB_SERIAL": "", "PERSONA_SPACEPRO_APP_ID": "com.example.persona.spacepro",
               "PERSONA_HUB_HTTP_PORT": "18660", "PERSONA_HUB_TLS_PORT": "18662",
               "PAIR_TEST_STATE": str(self.state), "PAIR_TEST_SCENARIO": scenario}
        result = subprocess.run(
            [str(ROOT / "scripts/spacepro-auto-pair.sh"), "--hub-bin", str(self.state / "persona-hub"), *options],
            env=env, capture_output=True, text=True, timeout=20, check=False,
        )
        command_lines = (self.state / "commands").read_text()
        self.assertNotIn(self.code, command_lines + result.stdout + result.stderr)
        self.assertEqual([], list((self.state / "cache").iterdir()))
        self.commands = [json.loads(line) for line in command_lines.splitlines()]
        return result

    def test_private_handoff_waits_for_app_and_preserves_existing_tunnel(self):
        result = self.run_case("success")
        self.assertEqual(0, result.returncode, result.stderr)
        self.assertIn("app received", result.stdout)
        self.assertTrue((self.state / "minted").exists())
        self.assertFalse(any("--no-rebind" in cmd and "tcp:18660" in cmd for cmd in self.commands))

    def test_usb_with_no_existing_tunnels_is_supported(self):
        self.assertEqual(0, self.run_case("empty", "--serial", "usb-test").returncode)
        self.assertEqual(2, sum("--no-rebind" in cmd for cmd in self.commands))

    def test_dry_run_does_not_mint_or_change_tunnels(self):
        self.assertEqual(0, self.run_case("success", "--dry-run").returncode)
        self.assertFalse((self.state / "minted").exists())
        self.assertFalse(any("--no-rebind" in cmd for cmd in self.commands))

    def test_multiple_devices_require_explicit_target(self):
        self.assertNotEqual(0, self.run_case("multiple").returncode)
        self.assertFalse((self.state / "minted").exists())

    def test_incompatible_tunnel_is_preserved(self):
        self.assertNotEqual(0, self.run_case("conflict").returncode)
        self.assertFalse((self.state / "minted").exists())

    def test_release_build_is_directed_to_manual_pairing(self):
        result = self.run_case("release")
        self.assertNotEqual(0, result.returncode)
        self.assertIn("Settings > Connection", result.stderr)
        self.assertFalse((self.state / "minted").exists())

    def test_failed_launch_cleans_staged_pairing_code(self):
        self.assertNotEqual(0, self.run_case("launch-error").returncode)

    def test_old_app_without_receipt_is_not_reported_as_paired(self):
        self.assertNotEqual(0, self.run_case("old-apk").returncode)


if __name__ == "__main__":
    unittest.main()

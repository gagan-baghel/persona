#!/usr/bin/env python3
"""The Release archive keeps DEBUG runtime and snapshot facilities out (#9665), wherever in the binary's `strings` they
appear (#10654): scripts/release/debug_switches.py reads all of the output, where `strings | grep -q` under pipefail
passed on an early match."""
import json
import os
import re
import shlex
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "scripts/release/release.sh"
sys.path.insert(0, str(ROOT / "scripts/release"))
import debug_switches as ds

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))  # scripts/, for host_bash
import host_bash  # noqa: E402
sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "test"))
import fake_exe  # noqa: E402

# The runtime CLI's switches, its type and the accessibility hooks it turns on (docs/operations/runtime-cli.md).
RUNTIME_NAMES = ("runtimeCLI", "RuntimeCLI", "showActionTray", "openNeedsRow", "openPushIntercepts",
                 "_AXSSetAutomationEnabled", "_AXSSetReduceMotionEnabled")
# Far more than a pipe holds (64 KiB on macOS and Linux), so a reader that stops at the first match leaves the writer
# blocked on a full pipe until it is killed.
FILLER = b"".join(b"harmlessString%06d\n" % n for n in range(200_000))
# The push relay the fixture config names and the fake archive ships (check_push_relay.py, #25892).
RELAY = "https://relay.example.com/relay"


def release_check_command() -> str:
    """release.sh's own line that runs the check, to exercise it rather than a copy."""
    lines = [line for line in SCRIPT.read_text(encoding="utf-8").splitlines()
             if line.startswith("python3 scripts/release/debug_switches.py check ")]
    if len(lines) != 1:
        raise AssertionError(f"release.sh should run debug_switches.py check once, found {lines}")
    return lines[0]


class ReleaseDebugGuardTest(unittest.TestCase):
    def test_archive_checks_runtime_and_snapshot_switches(self):
        self.assertEqual(release_check_command(), 'python3 scripts/release/debug_switches.py check "$APP/Persona"')
        self.assertEqual(ds.RUNTIME_MESSAGE, "DEBUG runtime or snapshot switches found in the Release binary")
        for name in RUNTIME_NAMES:
            with self.subTest(name=name):
                self.assertEqual(ds.runtime_found(b"x" + name.encode() + b"y\n"), [name])

    def test_no_strings_output_is_piped_into_an_early_exit(self):
        # Under pipefail, grep -q stopping at a match kills `strings` with SIGPIPE and the `if` reads that as clean.
        text = SCRIPT.read_text(encoding="utf-8")
        self.assertIsNone(re.search(r"^[^#\n]*\bstrings\b[^\n|]*\|\s*grep\s+-[A-Za-z]*q", text, re.MULTILINE))

    def test_a_runtime_name_anywhere_in_a_line_fails_and_near_misses_pass(self):
        output = b"_$s7Persona10RuntimeCLIV3runyyFZ\nRuntimeCLI+Hub.swift\nruntimeCL\nAXSSetAutomationEnabled\n"
        self.assertEqual(ds.runtime_found(output), ["RuntimeCLI"])
        self.assertEqual(ds.runtime_found(b"runtimeCL\nshowAction\n_AXSSetEnabled\n"), [])

    def test_a_match_on_the_first_line_of_a_long_output_fails(self):
        for name in ("runtimeCLI", "_AXSSetAutomationEnabled"):
            with self.subTest(name=name), tempfile.TemporaryDirectory(prefix="persona-release-debug-guard-") as tmp:
                strings = Path(tmp, "strings.txt")
                strings.write_bytes(name.encode() + b"\n" + FILLER)
                result = subprocess.run([sys.executable, str(ds.__file__), "check", "--strings", str(strings)],
                                        capture_output=True, text=True, timeout=60)
                self.assertEqual(result.returncode, 1, result.stderr)
                self.assertEqual(result.stderr.splitlines(), [ds.RUNTIME_MESSAGE, f"  {name}"])

    @unittest.skipUnless(shutil.which("strings"), "needs strings")
    def test_the_release_command_rejects_an_early_match_and_allows_a_clean_binary(self):
        # Release's own command under its own shell options, through the real `strings`: a runtime name first, then
        # far more output than a pipe holds.
        command = "set -euo pipefail\n" + release_check_command().replace("python3", shlex.quote(sys.executable), 1)
        with tempfile.TemporaryDirectory(prefix="persona-release-debug-guard-") as tmp:
            binary = Path(tmp, "Persona")
            env = {"APP": tmp, "PATH": "/usr/bin:/bin"}
            binary.write_bytes(b"\x00runtimeCLI\x00\x01" + FILLER.replace(b"\n", b"\x00"))
            contaminated = subprocess.run([host_bash.bash(), "-c", command], cwd=ROOT, env=env, capture_output=True, text=True,
                                          timeout=120)
            self.assertEqual(contaminated.returncode, 1, contaminated.stderr)
            self.assertEqual(contaminated.stderr.splitlines(), [ds.RUNTIME_MESSAGE, "  runtimeCLI"])
            binary.write_bytes(b"\x00an ordinary production executable\x00\x01" + FILLER.replace(b"\n", b"\x00"))
            clean = subprocess.run([host_bash.bash(), "-c", command], cwd=ROOT, env=env, capture_output=True, text=True,
                                   timeout=120)
            self.assertEqual((clean.returncode, clean.stderr), (0, ""))


class ReleaseHarness(unittest.TestCase):
    """release.sh run with fake tools against a staged copy of the scripts it calls."""

    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix="persona-release-cleanup-")
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.staged = self.root / "repo"
        self.tools = self.root / "tools"
        self.tmpdir = self.root / "tmp"
        self.home = self.root / "home"
        self.record = self.root / "export-record.json"
        self.archive_record = self.root / "archive-record.json"
        for directory in (
            self.staged / "apple",
            self.staged / "native/app-core/scripts",
            self.staged / "scripts/release",
            self.tools,
            self.tmpdir,
            self.home,
        ):
            directory.mkdir(parents=True)

        for rel in ("scripts/persona_config.py", "scripts/persona_identity.py", "scripts/release/check_push_relay.py"):
            shutil.copy2(ROOT / rel, self.staged / rel)

        build_apple = self.staged / "native/app-core/scripts/build-apple.sh"
        build_apple.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
        build_apple.chmod(0o755)

        for rel in (
            "scripts/privacy_check.py",
            "scripts/release/asc_signing.py",
            "scripts/release/check_bundle_strings.py",
            "scripts/release/check_bundle_privacy.py",
            "scripts/release/debug_switches.py",
            "scripts/release/entitlements.py",
            "scripts/release/check_mac_imports.py",
            "scripts/release/check_swift_conformances.py",
        ):
            (self.staged / rel).write_text("import sys\nsys.exit(0)\n", encoding="utf-8")

        self.config = self.root / "config.json"
        self.config.write_text(json.dumps({
            "app": {"bundle_id": "com.example.persona", "team_id": "TEAM123456", "push_relay": RELAY},
            "app_store": {"key_id": "KEYID", "issuer_id": "ISSUERID", "key_path": ""},
        }), encoding="utf-8")

        self._write_tool("python3", f"#!/bin/sh\nexec {shlex.quote(sys.executable)} \"$@\"\n")
        self._write_tool("xcodegen", "#!/bin/sh\nexit 0\n")
        self._write_tool("git", "#!/bin/sh\nexit 0\n")
        self._write_tool(
            "unzip",
            "#!/bin/sh\n"
            "set -eu\n"
            "dest=\"\"\n"
            "while [ \"$#\" -gt 0 ]; do\n"
            "  if [ \"$1\" = -d ]; then dest=\"$2\"; shift 2; else shift; fi\n"
            "done\n"
            "mkdir -p \"$dest/Payload/Persona.app\"\n"
            "printf 'app' > \"$dest/Payload/Persona.app/Persona\"\n",
        )
        self._write_tool(
            "codesign",
            "#!/bin/sh\n"
            "if [ \"${FAKE_CODESIGN_FAIL:-0}\" = 1 ]; then\n"
            "  printf '<key>aps-environment</key><string>development</string>\\n'\n"
            "else\n"
            "  printf '<key>aps-environment</key><string>production</string>\\n'\n"
            "fi\n",
        )
        self._write_tool(
            "xcodebuild",
            fake_exe.PYTHON +
            "import json, os, plistlib, stat, sys\n"
            "from pathlib import Path\n"
            "args = sys.argv[1:]\n"
            "if '-version' in args:\n"
            "    print('Xcode 27.0')\n"
            "    sys.exit(0)\n"
            "if '-exportArchive' in args:\n"
            "    opts = Path(args[args.index('-exportOptionsPlist') + 1])\n"
            "    export_dir = Path(args[args.index('-exportPath') + 1])\n"
            "    with opts.open('rb') as handle:\n"
            "        data = plistlib.load(handle)\n"
            "    tmpdir = Path(os.environ['TMPDIR'])\n"
            "    record = {\n"
            "        'args': args,\n"
            "        'opts': str(opts),\n"
            "        'file_mode': stat.S_IMODE(opts.stat().st_mode),\n"
            "        'parent': str(opts.parent),\n"
            "        'parent_mode': stat.S_IMODE(opts.parent.stat().st_mode),\n"
            "        'tmpdir_entries': sorted(p.name for p in tmpdir.iterdir()),\n"
            "        'teamID': data.get('teamID'),\n"
            "    }\n"
            "    Path(os.environ['FAKE_EXPORT_RECORD']).write_text(json.dumps(record), encoding='utf-8')\n"
            "    if os.environ.get('FAKE_EXPORT_FAIL') == '1':\n"
            "        print('EXPORT FAILED')\n"
            "        sys.exit(1)\n"
            "    export_dir.mkdir(parents=True, exist_ok=True)\n"
            "    (export_dir / 'Persona.ipa').write_bytes(b'fake-ipa')\n"
            "    print('EXPORT SUCCEEDED')\n"
            "    sys.exit(0)\n"
            "if 'archive' in args:\n"
            "    Path(os.environ['FAKE_ARCHIVE_RECORD']).write_text(json.dumps({'args': args}), encoding='utf-8')\n"
            "    archive = Path(args[args.index('-archivePath') + 1])\n"
            "    app = archive / 'Products/Applications/Persona.app'\n"
            "    (app / 'Metadata.appintents').mkdir(parents=True, exist_ok=True)\n"
            "    (app / 'Metadata.appintents/extract.actionsdata').write_text('{}', encoding='utf-8')\n"
            "    (app / 'Persona').write_bytes(b'binary')\n"
            "    relay = os.environ.get('FAKE_ARCHIVED_RELAY', " + repr(RELAY) + ")\n"
            "    (app / 'Info.plist').write_bytes(plistlib.dumps({'PersonaPushRelay': relay}, fmt=plistlib.FMT_BINARY))\n"
            "    print('ARCHIVE SUCCEEDED')\n"
            "    sys.exit(0)\n"
            "sys.exit(2)\n",
        )

    def _write_tool(self, name, content):
        fake_exe.write(self.tools / name, content)

    def run_release(self, extra_env=None):
        env = {
            "PATH": str(self.tools) + os.pathsep + "/usr/bin:/bin",
            "HOME": str(self.home),
            "TMPDIR": str(self.tmpdir),
            "PERSONA_OPERATION_RELEASE_LOCKED": "1",
            "PERSONA_XCODE_SLOT_HELD": "1",
            "PERSONA_RELEASE_SOURCE": str(self.staged),
            "PERSONA_CONFIG": str(self.config),
            "NO_UPLOAD": "1",
            "NO_PUBLISH": "1",
            "FAKE_EXPORT_RECORD": str(self.record),
            "FAKE_ARCHIVE_RECORD": str(self.archive_record),
        }
        if extra_env:
            env.update(extra_env)
        return subprocess.run(
            [host_bash.bash(), str(SCRIPT), "202612020001"],
            cwd=ROOT,
            env=env,
            capture_output=True,
            text=True,
            timeout=30,
        )


class ReleaseTempCleanupTest(ReleaseHarness):
    """release.sh keeps export-options plists private and cleans up temp files and build-release/ipa on exit."""

    def _assert_export_temp_cleaned(self):
        self.assertTrue(self.record.exists(), "xcodebuild -exportArchive did not run")
        record = json.loads(self.record.read_text(encoding="utf-8"))
        opts = Path(record["opts"])
        bare = opts.with_suffix("") if opts.suffix == ".plist" else None
        # Ensure leaked files from a failing test run do not accumulate outside self.tmpdir.
        self.addCleanup(lambda: opts.unlink() if opts.exists() else None)
        if bare is not None:
            self.addCleanup(lambda: bare.unlink() if bare.exists() else None)
        self.assertFalse(opts.exists(), f"export-options plist leaked: {opts}")
        if bare is not None:
            self.assertFalse(bare.exists(), f"orphaned mktemp file leaked alongside plist: {bare}")
        self.assertEqual(list(self.tmpdir.iterdir()), [], "export-options temp files leaked in TMPDIR")
        return record

    def test_export_archive_failure_cleans_up_export_options_temp_files(self):
        result = self.run_release({"FAKE_EXPORT_FAIL": "1"})
        self.assertNotEqual(result.returncode, 0)
        self._assert_export_temp_cleaned()

    def test_codesign_failure_cleans_up_export_options_and_unpacked_ipa_dir(self):
        result = self.run_release({"FAKE_CODESIGN_FAIL": "1"})
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("aps-environment is not production", result.stderr)
        self._assert_export_temp_cleaned()
        self.assertFalse((self.staged / "build-release/ipa").exists(), "unpacked build-release/ipa directory leaked on codesign failure")

    def test_successful_export_uses_private_export_options_file_and_cleans_up(self):
        result = self.run_release()
        self.assertEqual(result.returncode, 0, result.stderr)
        record = self._assert_export_temp_cleaned()
        self.assertFalse((self.staged / "build-release/ipa").exists())
        self.assertEqual(record["teamID"], "TEAM123456")
        self.assertEqual(len(record["tmpdir_entries"]), 1, f"expected one private temp dir, saw {record['tmpdir_entries']}")
        parent = Path(record["parent"]).resolve()
        self.assertEqual(parent.parent, self.tmpdir.resolve(),
                         "export-options plist must live inside a private subdirectory of TMPDIR")
        self.assertEqual(record["parent_mode"], 0o700)
        self.assertEqual(record["file_mode"] & 0o077, 0, f"export-options plist mode too permissive: {oct(record['file_mode'])}")

    def test_empty_or_missing_asc_key_omits_xcodebuild_auth_flags(self):
        auth_flags = (
            "-allowProvisioningUpdates",
            "-authenticationKeyPath",
            "-authenticationKeyID",
            "-authenticationKeyIssuerID",
        )
        for label, key_path in (("empty", ""), ("missing", str(self.root / "missing.p8"))):
            with self.subTest(case=label):
                self.config.write_text(json.dumps({
                    "app": {"bundle_id": "com.example.persona", "team_id": "TEAM123456", "push_relay": RELAY},
                    "app_store": {"key_id": "", "issuer_id": "", "key_path": key_path},
                }), encoding="utf-8")
                result = self.run_release()
                self.assertEqual(result.returncode, 0, result.stderr)
                export_record = self._assert_export_temp_cleaned()
                archive_record = json.loads(self.archive_record.read_text(encoding="utf-8"))
                for phase, args in (("archive", archive_record["args"]), ("export", export_record["args"])):
                    for flag in auth_flags:
                        self.assertNotIn(flag, args, f"{phase} must not pass {flag} when ASC_KEY_PATH is {label}")

    def test_existing_asc_key_passes_xcodebuild_auth_flags(self):
        key_file = self.root / "AuthKey_TEST.p8"
        key_file.write_text("-----BEGIN PRIVATE KEY-----\nfixture\n-----END PRIVATE KEY-----\n", encoding="utf-8")
        self.config.write_text(json.dumps({
            "app": {"bundle_id": "com.example.persona", "team_id": "TEAM123456", "push_relay": RELAY},
            "app_store": {"key_id": "KEYID", "issuer_id": "ISSUERID", "key_path": str(key_file)},
        }), encoding="utf-8")
        result = self.run_release()
        self.assertEqual(result.returncode, 0, result.stderr)
        export_record = self._assert_export_temp_cleaned()
        archive_record = json.loads(self.archive_record.read_text(encoding="utf-8"))
        expected = [
            "-allowProvisioningUpdates",
            "-authenticationKeyPath", str(key_file),
            "-authenticationKeyID", "KEYID",
            "-authenticationKeyIssuerID", "ISSUERID",
        ]
        for phase, args in (("archive", archive_record["args"]), ("export", export_record["args"])):
            start = args.index("-allowProvisioningUpdates")
            self.assertEqual(args[start:start + len(expected)], expected, phase)



class ReleasePushRelayGateTest(ReleaseHarness):
    """A TestFlight / App Store build names the push relay (#25892): the hosted release config left app.push_relay out,
    and the build archived, uploaded and reached phones with an empty PersonaPushRelay."""

    def write_relay(self, relay):
        app = {"bundle_id": "com.example.persona", "team_id": "TEAM123456"}
        if relay is not None:
            app["push_relay"] = relay
        self.config.write_text(json.dumps({"app": app, "app_store": {"key_id": "", "issuer_id": "", "key_path": ""}}),
                               encoding="utf-8")

    def test_a_config_without_a_usable_relay_stops_before_the_archive(self):
        for relay, why in ((None, "is empty"), ("", "is empty"), ("http://relay.example.com/relay", "is not an https URL")):
            with self.subTest(relay=relay):
                self.write_relay(relay)
                result = self.run_release()
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("app.push_relay in the release config " + why, result.stderr)
                self.assertFalse(self.archive_record.exists(), "release.sh archived without the push relay")

    def test_an_archive_without_the_configured_relay_stops_before_the_export(self):
        for shipped, why in (("", "is empty"), ("$(PERSONA_PUSH_RELAY)", "is not a plain URL"),
                             ("https://other.example.com/relay", "is not the release config's app.push_relay")):
            with self.subTest(shipped=shipped):
                result = self.run_release({"FAKE_ARCHIVED_RELAY": shipped})
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("PersonaPushRelay in the archived Persona.app " + why, result.stderr)
                self.assertTrue(self.archive_record.exists())
                self.assertFalse(self.record.exists(), "release.sh exported a build without the push relay")
                self.archive_record.unlink()

    def test_the_configured_relay_releases(self):
        result = self.run_release()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(self.record.exists())
        self.assertNotIn("push relay", result.stderr)
        # Both checks say they passed, so a hosted release log shows it (#26216), without the address or host.
        self.assertIn("push relay: configured in the release config\n", result.stdout)
        self.assertIn("push relay: configured, Info.plist PersonaPushRelay matches the release config\n", result.stdout)
        self.assertNotIn("relay.example.com", result.stdout + result.stderr)

    def test_an_explicit_opt_out_releases_without_a_relay(self):
        self.write_relay(None)
        result = self.run_release({"FAKE_ARCHIVED_RELAY": "", "PERSONA_RELEASE_WITHOUT_PUSH_RELAY": "1"})
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(self.record.exists())
        self.assertIn("PERSONA_RELEASE_WITHOUT_PUSH_RELAY=1: releasing without the push relay", result.stderr)
        self.assertNotIn("push relay: configured", result.stdout)


if __name__ == "__main__":
    unittest.main()

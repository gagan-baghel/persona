import json
import os
from pathlib import Path
import stat
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch
import zipfile

sys.path.insert(0, str(Path(__file__).resolve().parent))
import sign_darwin_cli
sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "test"))
import file_modes  # noqa: E402


class DarwinSigningTests(unittest.TestCase):
    def test_fixed_identifier_secure_timestamp_and_no_adhoc(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            path = root / "personad-darwin-arm64"
            path.write_bytes(b"binary")
            calls = []

            def run(argv, secret=False):
                calls.append((argv, secret))
                if argv[2] == "-r-":
                    return 'designated => identifier "com.nwverse.personad" and anchor apple generic and certificate leaf[subject.OU] = "TEAM"'
                return ""

            with patch.object(sign_darwin_cli, "run", side_effect=run):
                sign_darwin_cli.sign_one(path, "identity")
            sign_cmd, secret = calls[0]
            self.assertTrue(secret)
            self.assertIn("--options", sign_cmd)
            self.assertIn("--timestamp", sign_cmd)
            self.assertNotIn("--timestamp=none", sign_cmd)
            self.assertIn("com.nwverse.personad", sign_cmd)
            self.assertNotIn("cdhash", calls[2][0])

    def test_rejects_adhoc(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "persona-node-darwin-arm64"
            path.write_bytes(b"binary")
            with patch.object(sign_darwin_cli, "run", return_value='designated => cdhash H"1234"'):
                with self.assertRaisesRegex(RuntimeError, "ad-hoc"):
                    sign_darwin_cli.sign_one(path, "identity")

    def test_notarize_submits_zip_with_0600_temp_key_and_cleans_up(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            b1 = root / "personad-darwin-arm64"
            b2 = root / "persona-node-darwin-amd64"
            b1.write_bytes(b"arm64-bytes")
            b2.write_bytes(b"amd64-bytes")
            observed = {}

            def run(argv, secret=False):
                observed["argv"] = argv
                observed["secret"] = secret
                zip_path = Path(argv[3])
                key_path = Path(argv[argv.index("--key") + 1])
                observed["key_path"] = key_path
                observed["key_mode"] = stat.S_IMODE(key_path.stat().st_mode)
                observed["key_contents"] = key_path.read_text()
                with zipfile.ZipFile(zip_path) as zf:
                    observed["zip_names"] = sorted(zf.namelist())
                    observed["zip_modes"] = {
                        info.filename: stat.S_IMODE(info.external_attr >> 16)
                        for info in zf.infolist()
                    }
                return json.dumps({"id": "11111111-2222-3333-4444-555555555555", "status": "Accepted"})

            with patch.object(sign_darwin_cli, "run", side_effect=run):
                sign_darwin_cli.notarize_files(
                    [b1, b2],
                    key_id="KEY123",
                    issuer="ISS456",
                    key_text="-----BEGIN PRIVATE KEY-----\nTEST\n-----END PRIVATE KEY-----",
                )

            self.assertTrue(observed["secret"])
            self.assertEqual(observed["argv"][:3], ["xcrun", "notarytool", "submit"])
            self.assertEqual(observed["argv"][-1], "--wait")
            self.assertEqual(observed["key_mode"], file_modes.reported(0o600))
            self.assertFalse(observed["key_path"].exists())
            self.assertEqual(observed["zip_names"], ["persona-node-darwin-amd64", "personad-darwin-arm64"])
            self.assertEqual(observed["zip_modes"]["personad-darwin-arm64"], 0o755)

    def test_notarize_requires_accepted_json_verdict(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            binary = root / "personad-darwin-arm64"
            binary.write_bytes(b"arm64-bytes")
            accepted_argv = []

            def fake_accepted(argv, secret=False):
                accepted_argv.extend(argv)
                return json.dumps({"id": "11111111-2222-3333-4444-555555555555", "status": "Accepted"}) + "\nxcrun: trailing warning\n"

            with patch.object(sign_darwin_cli, "run", side_effect=fake_accepted):
                sign_darwin_cli.notarize_files(
                    [binary],
                    key_id="KEY123",
                    issuer="ISS456",
                    key_text="-----BEGIN PRIVATE KEY-----\nTEST\n-----END PRIVATE KEY-----",
                )
            fmt_index = accepted_argv.index("--output-format")
            self.assertEqual(accepted_argv[fmt_index + 1], "json")
            self.assertEqual(accepted_argv[-1], "--wait")

            rejected_outputs = (
                json.dumps({"id": "22222222-3333-4444-5555-666666666666", "status": "Invalid", "message": "SECRET_RAW_DETAIL"}),
                json.dumps({"id": "22222222-3333-4444-5555-666666666666", "status": "Rejected", "message": "SECRET_RAW_DETAIL"}),
                json.dumps({"id": "22222222-3333-4444-5555-666666666666", "status": "In Progress", "message": "SECRET_RAW_DETAIL"}),
                "",
                "not-json SECRET_RAW_DETAIL",
            )
            for output in rejected_outputs:
                key_seen = []

                def fake_rejected(argv, secret=False, payload=output):
                    key_seen.append(Path(argv[argv.index("--key") + 1]))
                    return payload

                with self.subTest(output=output), patch.object(sign_darwin_cli, "run", side_effect=fake_rejected):
                    with self.assertRaises(RuntimeError) as cm:
                        sign_darwin_cli.notarize_files(
                            [binary],
                            key_id="KEY123",
                            issuer="ISS456",
                            key_text="-----BEGIN PRIVATE KEY-----\nTEST\n-----END PRIVATE KEY-----",
                        )
                message = str(cm.exception)
                for secret_text in ("SECRET_RAW_DETAIL", "KEY123", "ISS456", "PRIVATE KEY"):
                    self.assertNotIn(secret_text, message)
                self.assertEqual(len(key_seen), 1)
                self.assertFalse(key_seen[0].exists())

    def test_notarize_requires_credentials(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "persona-link-darwin-arm64"
            path.write_bytes(b"bin")
            with self.assertRaisesRegex(RuntimeError, "notarization requires"):
                sign_darwin_cli.notarize_files([path], key_id="", issuer="ISS", key_text="KEY")

    def test_sign_one_rejects_empty_or_flag_like_identity_and_keychain(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "personad-darwin-arm64"
            path.write_bytes(b"binary")
            calls = []
            with patch.object(sign_darwin_cli, "run", side_effect=lambda argv, secret=False: calls.append(argv) or ""):
                for bad_id in ("", "   ", "-", "--deep"):
                    with self.subTest(identity=bad_id), self.assertRaises(RuntimeError):
                        sign_darwin_cli.sign_one(path, bad_id, verify=False)
                self.assertEqual(calls, [])

                with patch.dict(os.environ, {"PERSONA_SIGNING_KEYCHAIN": "--bad-keychain"}, clear=False):
                    with self.assertRaises(RuntimeError):
                        sign_darwin_cli.sign_one(path, "Developer ID Application", verify=False)
                self.assertEqual(calls, [])

                with patch.dict(os.environ, {"PERSONA_SIGNING_KEYCHAIN": "   "}, clear=False):
                    sign_darwin_cli.sign_one(path, "Developer ID Application", verify=False)
                self.assertEqual(len(calls), 1)
                self.assertNotIn("--keychain", calls[0])

    def test_notarize_validates_key_path_and_rejects_flag_like_credentials(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            binary = root / "personad-darwin-arm64"
            binary.write_bytes(b"bin")
            real_key = root / "real.p8"
            real_key.write_text("KEY")
            linked_key = root / "linked.p8"
            linked_key.symlink_to(real_key)
            key_dir = root / "keydir"
            key_dir.mkdir()
            calls = []
            with patch.object(sign_darwin_cli, "run", side_effect=lambda argv, secret=False: calls.append(argv) or ""):
                for bad_path in (root / "missing.p8", linked_key, key_dir):
                    with self.subTest(key_path=str(bad_path)), self.assertRaises(RuntimeError):
                        sign_darwin_cli.notarize_files([binary], key_id="KEY123", issuer="ISS456", key_path=bad_path)
                for bad_key_id, bad_issuer in (("-flag", "ISS456"), ("KEY 1", "ISS456"), ("KEY123", "--wait"), ("KEY123", "ISS\n1")):
                    with self.subTest(key_id=bad_key_id, issuer=bad_issuer), self.assertRaises(RuntimeError):
                        sign_darwin_cli.notarize_files([binary], key_id=bad_key_id, issuer=bad_issuer, key_path=real_key)
                self.assertEqual(calls, [])

    def test_main_rejects_symlinked_release_binary(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "personad-darwin-arm64").write_bytes(b"real-bin")
            outside = root / "outside-bin"
            outside.write_bytes(b"outside")
            (root / "persona-node-darwin-arm64").symlink_to(outside)
            calls = []
            with patch.object(sign_darwin_cli, "run", side_effect=lambda argv, secret=False: calls.append(argv) or ""), \
                    patch.object(sys, "argv", ["sign_darwin_cli.py", str(root), "--identity", "Developer ID Application"]):
                with self.assertRaises(RuntimeError):
                    sign_darwin_cli.main()
            self.assertEqual(calls, [])

    def test_run_sets_timeout_and_redacts_secret_timeout_error(self):
        observed_kwargs = {}

        def fake_subproc_run(args, **kwargs):
            observed_kwargs.update(kwargs)
            raise subprocess.TimeoutExpired(
                cmd=args,
                timeout=kwargs.get("timeout") or 0,
                output="CERT_OUTPUT_LEAK",
                stderr="KEY_STDERR_LEAK",
            )

        with patch.object(sign_darwin_cli.subprocess, "run", side_effect=fake_subproc_run):
            with self.assertRaises(RuntimeError) as cm:
                sign_darwin_cli.run(["codesign", "--sign", "SECRET_SIGNING_ID"], secret=True)
        self.assertIsNotNone(observed_kwargs.get("timeout"))
        self.assertGreater(observed_kwargs["timeout"], 0)
        message = str(cm.exception)
        self.assertNotIn("SECRET_SIGNING_ID", message)
        self.assertNotIn("CERT_OUTPUT_LEAK", message)
        self.assertNotIn("KEY_STDERR_LEAK", message)


if __name__ == "__main__":
    unittest.main()

"""Protected CI configuration is complete, private, and absent from public artifacts."""
import base64
import json
import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent))
import ci_release_config as config
sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "test"))
import file_modes  # noqa: E402


class CIReleaseConfigTests(unittest.TestCase):
    def test_android_configuration_reuses_the_existing_signer_contract(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            env = {"GITHUB_REPOSITORY": "nwverse/persona", "ANDROID_HOME": "/sdk", "GITHUB_WORKSPACE": str(root),
                   "PERSONA_ANDROID_CERTIFICATE_SHA256": "a" * 64,
                   "PERSONA_ANDROID_KEYSTORE_BASE64": base64.b64encode(b"fixture keystore").decode(),
                   "PERSONA_ANDROID_KEY_ALIAS": "release", "PERSONA_ANDROID_APPLICATION_ID": "example.app"}
            path = config.prepare_android(root, env)
            data = json.loads(path.read_text())
            self.assertEqual(data["repository"], "nwverse/persona")
            self.assertEqual(data["git_url"], "https://github.com/nwverse/persona.git")
            self.assertEqual(data["checkout"], str(root))
            self.assertEqual(data["build_environment"]["ANDROID_HOME"], "/sdk")
            self.assertEqual((root / "android-release.jks").read_bytes(), b"fixture keystore")
            file_modes.assert_mode(self, path, 0o600)
            file_modes.assert_mode(self, root / "android-release.jks", 0o600)
            for command in data["local_signing"]["password_command"], data["local_signing"]["key_password_command"]:
                self.assertNotIn("fixture", " ".join(command))
                self.assertNotIn("password=", " ".join(command))

    def test_missing_or_invalid_secrets_fail_before_building(self):
        with tempfile.TemporaryDirectory() as directory:
            for env in ({}, {"PERSONA_ANDROID_CERTIFICATE_SHA256": "invalid"},
                        {"PERSONA_ANDROID_CERTIFICATE_SHA256": "a" * 64, "PERSONA_ANDROID_KEYSTORE_BASE64": ""}):
                with self.subTest(env=env), self.assertRaises((config.ConfigurationError, ValueError)):
                    config.prepare_android(Path(directory), env)

    def test_apple_configuration_keeps_api_key_out_of_json_and_preserves_public_update_source(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            env = {"GITHUB_REPOSITORY": "nwverse/persona", "PERSONA_APPLE_API_KEY": "private-key-text",
                   "PERSONA_APPLE_API_KEY_ID": "key", "PERSONA_APPLE_API_ISSUER": "issuer",
                   "PERSONA_APPLE_APP_ID": "123", "PERSONA_APPLE_TEAM_ID": "team",
                   "PERSONA_APP_BUNDLE_ID": "example.app", "PERSONA_TESTFLIGHT_FEEDBACK_EMAIL": "me@example.com",
                   "PERSONA_TESTFLIGHT_EXTERNAL_JSON": '{"group":"Friends","public_link":true}',
                   "PERSONA_PUSH_RELAY": "https://relay.example.com/relay/\n"}
            path = config.prepare_apple(root, env)
            data = json.loads(path.read_text())
            self.assertEqual(data["publish"]["update_url"], "https://github.com/nwverse/persona/releases/latest/download")
            self.assertEqual(data["app_store"]["external"]["group"], "Friends")
            # The relay reaches the build config as persona_config.py writes it to the xcconfig (#25892).
            self.assertEqual(data["app"]["push_relay"], "https://relay.example.com/relay")
            self.assertNotIn("private-key-text", path.read_text())
            file_modes.assert_mode(self, root / "AuthKey.p8", 0o600)

    def test_apple_configuration_without_a_usable_push_relay_fails_before_building(self):
        # The hosted release shipped a TestFlight build with an empty PersonaPushRelay (#25892): a missing or unusable
        # relay stops the job here, before any file is written, and the message never repeats the value.
        base = {"GITHUB_REPOSITORY": "nwverse/persona", "PERSONA_APPLE_API_KEY": "private-key-text",
                "PERSONA_APPLE_API_KEY_ID": "key", "PERSONA_APPLE_API_ISSUER": "issuer",
                "PERSONA_APPLE_APP_ID": "123", "PERSONA_APPLE_TEAM_ID": "team",
                "PERSONA_APP_BUNDLE_ID": "example.app", "PERSONA_TESTFLIGHT_FEEDBACK_EMAIL": "me@example.com",
                "PERSONA_TESTFLIGHT_EXTERNAL_JSON": '{}'}
        cases = {None: "missing PERSONA_PUSH_RELAY", "": "missing PERSONA_PUSH_RELAY",
                 "  ": "missing PERSONA_PUSH_RELAY", "http://relay.example.com/relay": "not an https URL",
                 "relay.example.com/relay": "not an https URL",
                 "https://user:pass@relay.example.com/relay": "credentials",
                 "https://relay.example.com/relay?token=x": "query", "https:///relay": "no host"}
        for relay, message in cases.items():
            with self.subTest(relay=relay), tempfile.TemporaryDirectory() as directory:
                env = dict(base) if relay is None else {**base, "PERSONA_PUSH_RELAY": relay}
                with self.assertRaisesRegex(config.ConfigurationError, message) as raised:
                    config.prepare_apple(Path(directory), env)
                if relay and relay.strip():
                    self.assertNotIn(relay, str(raised.exception))
                self.assertEqual(list(Path(directory).iterdir()), [])

    def test_main_rejects_symlink_directory_without_modifying_target(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            target = root / "target"
            target.mkdir(mode=0o755)
            target.chmod(0o755)
            link = root / "link-dir"
            link.symlink_to(target)
            with patch.dict(os.environ, {"GITHUB_REPOSITORY": "nwverse/persona"}):
                with self.assertRaisesRegex(config.ConfigurationError, "symlink"):
                    config.main(["public", "--directory", str(link)])
            file_modes.assert_mode(self, target, 0o755)
            self.assertEqual(list(target.iterdir()), [])

    def test_write_private_refuses_symlinks_and_creates_with_strict_mode(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            decoy = root / "decoy.txt"
            decoy.write_bytes(b"original")
            link = root / "AuthKey.p8"
            link.symlink_to(decoy)
            with self.assertRaisesRegex(config.ConfigurationError, "symlink|regular"):
                config.write_private(link, b"secret-key")
            self.assertEqual(decoy.read_bytes(), b"original")

            out = root / "nested" / "key.p8"
            with patch.object(config.os, "open", wraps=os.open) as open_spy:
                config.write_private(out, b"secret-key")
            self.assertEqual(out.read_bytes(), b"secret-key")
            file_modes.assert_mode(self, out, 0o600)
            self.assertTrue(open_spy.called)
            flags = open_spy.call_args.args[1]
            mode = open_spy.call_args.args[2]
            if hasattr(os, "O_NOFOLLOW"):  # Windows has none; write_private refused the symlink itself above
                self.assertTrue(flags & os.O_NOFOLLOW)
            self.assertEqual(mode, 0o600)

    def test_prepare_android_falls_back_to_android_sdk_root_when_android_home_empty(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for blank in ("", "   "):
                with self.subTest(android_home=blank):
                    env = {
                        "GITHUB_REPOSITORY": "nwverse/persona",
                        "ANDROID_HOME": blank,
                        "ANDROID_SDK_ROOT": "/sdk-root",
                        "GITHUB_WORKSPACE": str(root),
                        "PERSONA_ANDROID_CERTIFICATE_SHA256": "a" * 64,
                        "PERSONA_ANDROID_KEYSTORE_BASE64": base64.b64encode(b"fixture keystore").decode(),
                        "PERSONA_ANDROID_KEY_ALIAS": "release",
                        "PERSONA_ANDROID_APPLICATION_ID": "example.app",
                    }
                    path = config.prepare_android(root, env)
                    data = json.loads(path.read_text())
                    self.assertEqual(data["build_environment"]["ANDROID_HOME"], "/sdk-root")

    def test_invalid_github_repository_rejected_across_all_platforms(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for bad_repo in ("../evil", "example/..", "./persona", "nwverse/persona?x=1", "nwverse/persona extra", "onlyname"):
                with self.subTest(bad_repo=bad_repo):
                    android_env = {
                        "GITHUB_REPOSITORY": bad_repo,
                        "ANDROID_HOME": "/sdk",
                        "GITHUB_WORKSPACE": str(root),
                        "PERSONA_ANDROID_CERTIFICATE_SHA256": "a" * 64,
                        "PERSONA_ANDROID_KEYSTORE_BASE64": base64.b64encode(b"fixture keystore").decode(),
                        "PERSONA_ANDROID_KEY_ALIAS": "release",
                        "PERSONA_ANDROID_APPLICATION_ID": "example.app",
                    }
                    apple_env = {
                        "GITHUB_REPOSITORY": bad_repo,
                        "PERSONA_APPLE_API_KEY": "private-key-text",
                        "PERSONA_APPLE_API_KEY_ID": "key",
                        "PERSONA_APPLE_API_ISSUER": "issuer",
                        "PERSONA_APPLE_APP_ID": "123",
                        "PERSONA_APPLE_TEAM_ID": "team",
                        "PERSONA_APP_BUNDLE_ID": "example.app",
                        "PERSONA_TESTFLIGHT_FEEDBACK_EMAIL": "me@example.com",
                        "PERSONA_TESTFLIGHT_EXTERNAL_JSON": '{"group":"Friends"}',
                    }
                    for prepare, env in (
                        (config.prepare_android, android_env),
                        (config.prepare_apple, apple_env),
                        (config.prepare_public, {"GITHUB_REPOSITORY": bad_repo}),
                    ):
                        with self.assertRaisesRegex(config.ConfigurationError, "repository"):
                            prepare(root, env)


if __name__ == "__main__":
    unittest.main()

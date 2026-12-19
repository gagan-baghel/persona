"""The local installer stages a complete app before replacing an existing bundle."""
import importlib.util
import os
from pathlib import Path
import plistlib
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch


spec = importlib.util.spec_from_file_location("install_mac_link", Path(__file__).resolve().parents[1] / "app/install_mac_link.py")
installer = importlib.util.module_from_spec(spec)
spec.loader.exec_module(installer)


spec = importlib.util.spec_from_file_location("macsign", Path(__file__).resolve().parents[2] / "server/internal/update/macsign.py")
macsign = importlib.util.module_from_spec(spec)
spec.loader.exec_module(macsign)


class MacBuildSigningTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)

    def test_local_mac_build_keeps_the_installed_certificate_and_identifier(self):
        installed, staged = self.root / "persona-hub", self.root / "candidate"
        installed.write_text("old")
        staged.write_text("new")
        old_id, other_id = "A" * 40, "B" * 40
        requirement = 'identifier "local.hub" and certificate leaf = H"' + old_id + '"'
        calls = []

        def run(args, **kwargs):
            calls.append(args)
            if "-d" in args:
                return subprocess.CompletedProcess(args, 0, "", "Identifier=local.hub\ndesignated => " + requirement)
            return subprocess.CompletedProcess(args, int(other_id in " ".join(args)), "", "")

        with patch.object(macsign.subprocess, "run", side_effect=run), patch.object(
            macsign.subprocess, "check_output", return_value=f'  1) {other_id} "Other"\n  2) {old_id} "Local"\n'
        ), patch.dict(os.environ, {"PERSONA_LINK_SIGNING_IDENTITY": ""}):
            macsign.sign_binary(staged, installed, self.root, "persona-hub")
        self.assertIn(["/usr/bin/codesign", "--force", "--sign", old_id, "--identifier", "local.hub",
                       "--timestamp=none", str(staged)], calls)
        self.assertEqual(calls[-1][-3:], ["-R", "=" + requirement, str(staged)])
        self.assertEqual(installed.read_text(), "old")

    def test_local_mac_build_does_not_downgrade_when_the_installed_key_is_missing(self):
        installed = self.root / "personad"
        installed.write_text("old")
        requirement = 'Identifier=local.hub\ndesignated => identifier "local.hub" and anchor trusted'
        with patch.object(macsign.subprocess, "run", return_value=subprocess.CompletedProcess([], 0, "", requirement)), \
             patch.object(macsign.subprocess, "check_output", return_value="0 valid identities found"), \
             patch.dict(os.environ, {"PERSONA_LINK_SIGNING_IDENTITY": ""}):
            with self.assertRaisesRegex(ValueError, "signing identity is unavailable"):
                macsign.sign_binary(self.root / "new", installed, self.root, "personad")
        self.assertEqual(installed.read_text(), "old")


    def test_keychain_flag_and_post_sign_cdhash_rejection(self):
        staged = self.root / "candidate"
        staged.write_text("new")
        kc = self.root / "signing.keychain-db"
        kc.write_text("kc")
        cert_id = "c" * 40
        calls = []

        def run(args, **kwargs):
            calls.append(args)
            if "-d" in args:
                return subprocess.CompletedProcess(args, 0, "", '# designated => cdhash H"deadbeef"\nSignature=adhoc\n')
            return subprocess.CompletedProcess(args, 0, "", "")

        with patch.object(macsign.subprocess, "run", side_effect=run), patch.dict(
            os.environ, {"PERSONA_LINK_SIGNING_IDENTITY": cert_id, "PERSONA_SIGNING_KEYCHAIN": str(kc)}
        ):
            with self.assertRaisesRegex(ValueError, "certificate-backed designated requirement"):
                macsign.sign_binary(staged, self.root / "missing", self.root, "personad")
        self.assertIn(
            ["/usr/bin/codesign", "--force", "--sign", cert_id.upper(), "--keychain", str(kc.resolve()),
             "--identifier", "com.nwverse.personad", "--timestamp=none", str(staged)],
            calls,
        )

    def test_rejects_symlink_or_missing_signing_keychain(self):
        real_kc = self.root / "real.keychain-db"
        real_kc.write_text("kc")
        link_kc = self.root / "link.keychain-db"
        link_kc.symlink_to(real_kc)
        for bad in ("-flag", str(self.root / "missing.keychain-db"), str(link_kc)):
            with self.subTest(bad=bad), patch.dict(os.environ, {"PERSONA_SIGNING_KEYCHAIN": bad}):
                with self.assertRaises(ValueError):
                    macsign.signing_keychain()

    def test_skip_if_signed_is_idempotent_when_requirement_already_met(self):
        staged = self.root / "candidate"
        staged.write_text("signed")
        cert_id = "D" * 40
        dr = f'identifier "com.nwverse.personad" and certificate leaf = H"{cert_id.lower()}"'
        calls = []

        def run(args, **kwargs):
            calls.append(args)
            if "-d" in args:
                return subprocess.CompletedProcess(args, 0, "", f"Identifier=com.nwverse.personad\ndesignated => {dr}\n")
            return subprocess.CompletedProcess(args, 0, "", "")

        with patch.object(macsign.subprocess, "run", side_effect=run), patch.dict(
            os.environ, {"PERSONA_LINK_SIGNING_IDENTITY": cert_id, "PERSONA_SIGNING_KEYCHAIN": ""}
        ):
            macsign.sign_binary(staged, self.root / "missing", self.root, "personad", skip_if_signed=True)
        self.assertFalse(any("--sign" in c for c in calls), calls)

    def test_companion_falls_back_to_hub_installed_certificate(self):
        hub_installed = self.root / "personad"
        hub_installed.write_text("old-hub")
        staged_node = self.root / "persona-node"
        staged_node.write_text("new-node")
        hub_id, other_id = "E" * 40, "F" * 40
        hub_dr = f'identifier "com.nwverse.personad" and certificate leaf = H"{hub_id.lower()}"'
        node_dr = f'identifier "com.nwverse.persona-node" and certificate leaf = H"{hub_id.lower()}"'
        calls = []

        def run(args, **kwargs):
            calls.append(args)
            if "-d" in args and str(hub_installed) in args:
                return subprocess.CompletedProcess(args, 0, "", f"Identifier=com.nwverse.personad\ndesignated => {hub_dr}\n")
            if "-d" in args and str(staged_node) in args:
                return subprocess.CompletedProcess(args, 0, "", f"Identifier=com.nwverse.persona-node\ndesignated => {node_dr}\n")
            return subprocess.CompletedProcess(args, int(other_id in " ".join(args)), "", "")

        with patch.object(macsign.subprocess, "run", side_effect=run), patch.object(
            macsign.subprocess, "check_output", return_value=f'  1) {other_id} "Other"\n  2) {hub_id} "Persona"\n'
        ), patch.dict(os.environ, {"PERSONA_LINK_SIGNING_IDENTITY": "", "PERSONA_SIGNING_KEYCHAIN": ""}):
            macsign.sign_binary(staged_node, self.root / "missing-node", self.root, "persona-node",
                                fallback_installed=hub_installed)
        self.assertIn(
            ["/usr/bin/codesign", "--force", "--sign", hub_id, "--identifier", "com.nwverse.persona-node",
             "--timestamp=none", str(staged_node)],
            calls,
        )

    def test_adhoc_opt_out_rejected_when_fallback_hub_is_certified(self):
        hub_installed = self.root / "personad"
        hub_installed.write_text("old-hub")
        hub_dr = 'identifier "com.nwverse.personad" and certificate leaf = H"' + "a" * 40 + '"'
        with patch.object(macsign.subprocess, "run",
                          return_value=subprocess.CompletedProcess([], 0, "", f"Identifier=com.nwverse.personad\ndesignated => {hub_dr}\n")), \
             patch.dict(os.environ, {"PERSONA_LINK_SIGNING_IDENTITY": "-", "PERSONA_SIGNING_KEYCHAIN": ""}):
            with self.assertRaisesRegex(ValueError, "certificate is required"):
                macsign.sign_binary(self.root / "new-node", self.root / "missing-node", self.root, "persona-node",
                                    fallback_installed=hub_installed)

    def test_ssh_keychain_error_reports_actionable_hint(self):
        staged = self.root / "candidate"
        staged.write_text("new")
        with patch.object(macsign.subprocess, "run",
                          return_value=subprocess.CompletedProcess([], 1, "", "errSecInternalComponent")), \
             patch.dict(os.environ, {"PERSONA_LINK_SIGNING_IDENTITY": "A" * 40, "PERSONA_SIGNING_KEYCHAIN": ""}):
            with self.assertRaisesRegex(RuntimeError, "PERSONA_SIGNING_KEYCHAIN"):
                macsign.sign_binary(staged, self.root / "missing", self.root, "personad")


    def test_webdev_signs_all_darwin_targets_with_hub_fallback(self):
        source = (Path(__file__).resolve().parents[2] / "server/internal/update/webdev.py").read_text(encoding="utf-8")
        self.assertIn('if sys.platform == "darwin" and goos == "darwin":', source)
        self.assertNotIn('if sys.platform == "darwin" and platform == request["platform"] and goos == "darwin":', source)
        self.assertIn('"--fallback", str(hub)', source)


def make_bundle(bundle, version, app=True):
    """A stand-in Persona Link.app: the helpers, and with `app` the Info.plist and menu bar executable a bundle needs."""
    bundle.mkdir()
    (bundle / "version").write_text(version)
    for path in installer.COMPONENTS[1:]:
        (bundle / path).parent.mkdir(parents=True, exist_ok=True)
        (bundle / path).touch()
    if app:
        (bundle / "Contents/MacOS").mkdir(parents=True)
        (bundle / "Contents/MacOS/PersonaLink").touch()
        (bundle / "Contents/Info.plist").write_bytes(plistlib.dumps({"CFBundleExecutable": "PersonaLink"}))


class InstalledSignatureTests(unittest.TestCase):
    """A bundle codesign cannot read has no signature to keep: it counts as not installed (#29818)."""

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)

    def test_a_leftover_helpers_folder_counts_as_not_installed(self):
        bundle = self.root / "Persona Link.app"
        make_bundle(bundle, "old", app=False)
        with patch.object(macsign.subprocess, "run", side_effect=AssertionError("codesign must not run")):
            self.assertEqual(macsign.installed_signature(bundle), ("", ""))

    def test_a_bundle_without_its_info_plist_or_main_executable_counts_as_not_installed(self):
        cases = {
            "no Info.plist": lambda b: (b / "Contents/Info.plist").unlink(),
            "not a property list": lambda b: (b / "Contents/Info.plist").write_text("not a plist"),
            "no CFBundleExecutable": lambda b: (b / "Contents/Info.plist").write_bytes(plistlib.dumps({})),
            "no main executable": lambda b: (b / "Contents/MacOS/PersonaLink").unlink(),
        }
        for name, damage in cases.items():
            with self.subTest(name):
                bundle = self.root / name / "Persona Link.app"
                bundle.parent.mkdir()
                make_bundle(bundle, "old")
                damage(bundle)
                with patch.object(macsign.subprocess, "run", side_effect=AssertionError("codesign must not run")):
                    self.assertEqual(macsign.installed_signature(bundle), ("", ""))

    def test_an_unrecognized_bundle_counts_as_not_installed_and_other_codesign_failures_still_raise(self):
        bundle = self.root / "Persona Link.app"
        make_bundle(bundle, "old")
        unrecognized = f"{bundle}: bundle format unrecognized, invalid, or unsuitable\n"
        with patch.object(macsign.subprocess, "run", return_value=subprocess.CompletedProcess([], 1, "", unrecognized)):
            self.assertEqual(macsign.installed_signature(bundle), ("", ""))
        with patch.object(macsign.subprocess, "run",
                          return_value=subprocess.CompletedProcess([], 1, "", f"{bundle}: Permission denied\n")):
            with self.assertRaises(subprocess.CalledProcessError):
                macsign.installed_signature(bundle)

    def test_a_signed_complete_bundle_keeps_its_requirement(self):
        bundle = self.root / "Persona Link.app"
        make_bundle(bundle, "old")
        requirement = 'identifier "local.link" and certificate leaf = H"' + "a" * 40 + '"'
        with patch.object(macsign.subprocess, "run", return_value=subprocess.CompletedProcess(
                [], 0, "", f"Identifier=local.link\ndesignated => {requirement}\n")):
            self.assertEqual(macsign.installed_signature(bundle), ("local.link", requirement))


class MacLinkInstallTests(unittest.TestCase):
    def check_update(self, reject):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source, installed = root / "Built.app", root / "Installed.app"
            for bundle, version in ((source, "new"), (installed, "old")):
                make_bundle(bundle, version)
            requirements = []

            def run(argv, **kwargs):
                if argv[0] == "ditto":
                    shutil.copytree(argv[1], argv[2])
                elif "-d" in argv:
                    return subprocess.CompletedProcess(argv, 0, 'designated => identifier "local.app" and anchor trusted', "")
                elif "-R" in argv:
                    self.assertEqual((installed / "version").read_text(), "old")
                    requirements.append(argv[-1].name)
                    if reject and argv[-1].name == "Persona Screen.app":
                        raise subprocess.CalledProcessError(1, argv)
                return subprocess.CompletedProcess(argv, 0)
            with patch.object(installer.subprocess, "run", side_effect=run):
                if reject:
                    with self.assertRaises(subprocess.CalledProcessError):
                        installer.install(source, installed)
                    self.assertEqual((installed / "version").read_text(), "old")
                else:
                    installer.install(source, installed)
                    self.assertEqual(len(requirements), len(installer.COMPONENTS))
                    self.assertEqual((installed / "version").read_text(), "new")
            self.assertEqual(sorted(p.name for p in root.iterdir()), ["Built.app", "Installed.app"])

    @unittest.skipUnless(sys.platform == "darwin", "uses the macOS directory exchange")
    def test_exchanges_the_complete_bundle(self):
        self.check_update(False)

    def test_keeps_the_existing_bundle_when_a_helper_fails_verification(self):
        self.check_update(True)

    @unittest.skipUnless(sys.platform == "darwin", "uses the macOS directory exchange")
    def test_replaces_a_leftover_helpers_folder_and_keeps_its_helpers_signatures(self):
        """An interrupted install left only Contents/Helpers at the App's path (#29818): the App itself is checked as
        new, each helper still against the signature it has, and the leftover is replaced."""
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source, installed = root / "Built.app", root / "Installed.app"
            make_bundle(source, "new")
            make_bundle(installed, "old", app=False)
            checks = []

            def run(argv, **kwargs):
                if argv[0] == "ditto":
                    shutil.copytree(argv[1], argv[2])
                    return subprocess.CompletedProcess(argv, 0)
                if "-d" in argv:
                    self.assertNotEqual(Path(argv[-1]), installed, "codesign cannot read the leftover folder")
                    return subprocess.CompletedProcess(argv, 0, "", 'designated => identifier "local.app" and anchor trusted')
                checks.append((argv[-1].name, "-R" in argv))
                return subprocess.CompletedProcess(argv, 0)
            with patch.object(installer.subprocess, "run", side_effect=run):
                installer.install(source, installed)
            self.assertEqual(checks[0], ("Installed.app", False))
            self.assertEqual(checks[1:], [(Path(c).name, True) for c in installer.COMPONENTS[1:]])
            self.assertEqual((installed / "version").read_text(), "new")
            self.assertTrue((installed / "Contents/Info.plist").is_file())
            self.assertEqual(sorted(p.name for p in root.iterdir()), ["Built.app", "Installed.app"])


if __name__ == "__main__":
    unittest.main()

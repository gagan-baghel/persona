"""Serving evidence uses VCS settings and exact installed web artifact receipts."""
import http.client
import importlib.util
import io
from pathlib import Path
import json
import os
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))  # scripts/, for host_bash
import host_bash  # noqa: E402
sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "test"))
import file_modes  # noqa: E402

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = Path(__file__).with_name("hub_action.py")
WEB_SWAP = ROOT / "scripts/deploy/web-swap.sh"
BASH = host_bash.bash_path() or "/bin/bash"
spec = importlib.util.spec_from_file_location("hub_action", SCRIPT)
action = importlib.util.module_from_spec(spec)
spec.loader.exec_module(action)
COMMIT = "a" * 40


class ServingReceiptTests(unittest.TestCase):
    def test_trimmed_build_metadata_does_not_need_linker_flags(self):
        info = "binary: go1.27.1\n\tbuild\t-trimpath=true\n\tbuild\tvcs.revision=" + COMMIT + "\n\tbuild\tvcs.modified=false\n"
        self.assertTrue(action.vcs_matches(info, COMMIT))

    def test_wrong_or_dirty_revision_is_not_accepted(self):
        for revision, modified in (("b" * 40, "false"), (COMMIT, "true")):
            self.assertFalse(action.vcs_matches("build\tvcs.revision=" + revision + "\nbuild\tvcs.modified=" + modified, COMMIT))

    def test_linker_flag_without_vcs_provenance_is_not_accepted(self):
        self.assertFalse(action.vcs_matches("build\t-ldflags=-X main.commit=" + COMMIT, COMMIT))

    def test_missing_clean_flag_is_not_accepted(self):
        self.assertFalse(action.vcs_matches("build\tvcs.revision=" + COMMIT, COMMIT))

    def test_matching_bundled_web_receipt(self):
        with tempfile.TemporaryDirectory() as directory:
            built, installed = Path(directory) / "built", Path(directory) / "installed"
            built.mkdir(); installed.mkdir()
            for root in (built, installed):
                (root / "index.html").write_text("same web artifact")
            receipt = {"commit": COMMIT, "web_sha256": action.tree_digest(built)}
            self.assertTrue(action.bundled_web_matches(receipt, COMMIT, built, installed))
            self.assertFalse(action.bundled_web_matches(receipt, "b" * 40, built, installed))
            (installed / "index.html").write_text("another deployment")
            self.assertFalse(action.bundled_web_matches(receipt, COMMIT, built, installed))

    def test_missing_empty_and_symlink_trees_are_rejected(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            with self.assertRaises(RuntimeError):
                action.tree_digest(root / "missing")
            with self.assertRaises(RuntimeError):
                action.tree_digest(root)
            (root / "actual").write_text("artifact")
            (root / "link").symlink_to(root / "actual")
            with self.assertRaises(RuntimeError):
                action.tree_digest(root)

    def test_receipt_requires_exact_paths_as_well_as_content(self):
        with tempfile.TemporaryDirectory() as directory:
            built, installed = Path(directory) / "built", Path(directory) / "installed"
            built.mkdir(); installed.mkdir()
            (built / "index.html").write_text("same bytes")
            (installed / "different.html").write_text("same bytes")
            receipt = {"commit": COMMIT, "web_sha256": action.tree_digest(built)}
            self.assertFalse(action.bundled_web_matches(receipt, COMMIT, built, installed))
    def test_expected_version_counts_the_same_lightweight_release_tag_as_the_build(self):
        with tempfile.TemporaryDirectory() as repo:
            env = dict(os.environ, GIT_AUTHOR_NAME="Test", GIT_AUTHOR_EMAIL="test@example.com",
                       GIT_COMMITTER_NAME="Test", GIT_COMMITTER_EMAIL="test@example.com",
                       GIT_CONFIG_GLOBAL="/dev/null", GIT_CONFIG_NOSYSTEM="1")
            def git(*args):
                return subprocess.check_output(["git", *args], cwd=repo, env=env, text=True).strip()
            git("init", "-q")
            for version, annotated, content in (("v0.3.1", True, "old"), ("v0.4.0", False, "new")):
                Path(repo, "file.txt").write_text(content)
                git("add", "file.txt")
                git("commit", "-q", "-m", content)
                git("tag", *(["-a", version, "-m", version] if annotated else [version]))
            Path(repo, "file.txt").write_text("head")
            git("add", "file.txt")
            git("commit", "-q", "-m", "head")
            head = git("rev-parse", "--short=9", "HEAD")
            git("tag", "testflight/202611140000")
            self.assertRegex(action.expected_version(repo), rf"^v0\.4\.0-1-g{head[:7]}[0-9a-f]*$")

    def test_verify_tolerates_null_version_and_requires_boolean_confirmed(self):
        polls = iter([
            {"version": None, "build": 1, "channel": "release", "state": "starting", "confirmed": True},
            {"version": "v0.4.0-1-gaaaaaaa-1", "build": 1, "channel": "release", "state": "applying", "confirmed": "false"},
            {"version": "v0.4.0-1-gaaaaaaa-1", "build": 1, "channel": "release", "state": "confirmed", "confirmed": True},
        ])
        flags = "binary: go1.24.0\n\tbuild\tvcs.revision=" + COMMIT + "\n\tbuild\tvcs.modified=false\n"

        def fake_check_output(cmd, **kwargs):
            if cmd[-2:] == ["switch", "--status"]:
                return "active slot a pid 4321\n"
            if cmd[:2] == ["go", "version"]:
                return flags
            raise AssertionError(cmd)

        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            with patch.object(action, "state_root", return_value=root), \
                    patch.object(action, "expected_version", return_value="v0.4.0-1-gaaaaaaa"), \
                    patch.object(action, "status", side_effect=lambda: next(polls)), \
                    patch.object(action.subprocess, "check_output", side_effect=fake_check_output), \
                    patch.object(Path, "read_bytes", return_value=b"identical-binary"), \
                    patch.object(action.time, "sleep", lambda _: None):
                evidence = action.verify(COMMIT, root)
        self.assertIs(evidence["confirmed"], True)
        self.assertEqual(evidence["serving_pid"], 4321)

    def test_api_validates_hub_json_listen_port_and_bearer_token(self):
        bad_configs = [
            "[]",
            json.dumps({"listen": None, "token": "valid-token"}),
            json.dumps({"listen": "18660", "token": "valid-token"}),
            json.dumps({"listen": ":18660/evil", "token": "valid-token"}),
            json.dumps({"listen": ":70000", "token": "valid-token"}),
            json.dumps({"listen": ":0", "token": "valid-token"}),
            json.dumps({"listen": ":18660", "token": ""}),
            json.dumps({"listen": ":18660", "token": "bad\r\ntoken"}),
        ]
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for raw in bad_configs:
                (root / "hub.json").write_text(raw)
                with self.subTest(hub_json=raw), \
                        patch.object(action, "state_root", return_value=root), \
                        patch.object(action.urllib.request, "build_opener",
                                     side_effect=AssertionError("must not open request")):
                    with self.assertRaises(RuntimeError):
                        action.api("hub/update")

    def test_bundled_web_non_dict_receipt_and_cli_commit_machine_validation(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            built, installed = root / "built", root / "installed"
            built.mkdir(); installed.mkdir()
            (built / "index.html").write_text("ok")
            (installed / "index.html").write_text("ok")
            for bad_receipt in (None, [], "string"):
                self.assertFalse(action.bundled_web_matches(bad_receipt, COMMIT, built, installed))

            calls = []
            for argv in (
                ["hub_action.py", "deploy", "--commit", "not-a-sha", "--worktree", str(root), "--machine", "hub"],
                ["hub_action.py", "deploy", "--commit", COMMIT, "--worktree", str(root), "--machine", "-x"],
                ["hub_action.py", "deploy", "--commit", COMMIT, "--worktree", str(root), "--machine", "bad host"],
                ["hub_action.py", "web", "--commit", "--bad", "--worktree", str(root)],
            ):
                with self.subTest(argv=argv), \
                        patch.dict(os.environ, {"PERSONA_OPERATION_DEPLOY_LOCKED": "1"}, clear=False), \
                        patch.object(sys, "argv", argv), \
                        patch.object(action.subprocess, "call", side_effect=lambda *a, **kw: calls.append(a) or 0):
                    with self.assertRaises((SystemExit, ValueError, RuntimeError)):
                        action.main()
            self.assertEqual(calls, [])

    def test_verify_retries_on_transient_http_client_exceptions(self):
        attempts = [0]
        flags = "binary: go1.24.0\n\tbuild\tvcs.revision=" + COMMIT + "\n\tbuild\tvcs.modified=false\n"

        def fake_status():
            attempts[0] += 1
            if attempts[0] == 1:
                raise http.client.IncompleteRead(b'{"version":')
            if attempts[0] == 2:
                raise http.client.BadStatusLine("HTTP/1.1 ")
            return {"version": "v0.4.0-1-gaaaaaaa-1", "build": 1, "channel": "release", "state": "confirmed", "confirmed": True}

        def fake_check_output(cmd, **kwargs):
            if cmd[-2:] == ["switch", "--status"]:
                return "active slot a pid 4321\n"
            if cmd[:2] == ["go", "version"]:
                return flags
            raise AssertionError(cmd)

        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            with patch.object(action, "state_root", return_value=root), \
                    patch.object(action, "expected_version", return_value="v0.4.0-1-gaaaaaaa"), \
                    patch.object(action, "status", side_effect=fake_status), \
                    patch.object(action.subprocess, "check_output", side_effect=fake_check_output), \
                    patch.object(Path, "read_bytes", return_value=b"identical-binary"), \
                    patch.object(action.time, "sleep", lambda _: None):
                evidence = action.verify(COMMIT, root)
        self.assertEqual(attempts[0], 3)
        self.assertIs(evidence["confirmed"], True)
        self.assertEqual(evidence["serving_pid"], 4321)

    def test_notify_and_deploy_evidence_writes_are_private_durable_and_clean_on_error(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            evidence_dir = root / "evidence"
            evidence_dir.mkdir()
            evidence = evidence_dir / "evidence.json"
            evidence.write_text('{"old": true}\n', encoding="utf-8")

            worktree = root / "worktree"
            installed = root / "installed"
            (worktree / "web/dist").mkdir(parents=True)
            (installed / "web").mkdir(parents=True)
            (worktree / "web/dist/index.html").write_text("bundle", encoding="utf-8")
            (installed / "web/index.html").write_text("bundle", encoding="utf-8")

            cases = [
                ("notify", ["hub_action.py", "notify", "--title", "Release", "--message", "done",
                            "--evidence", str(evidence)]),
                ("deploy", ["hub_action.py", "deploy", "--commit", COMMIT, "--worktree", str(worktree),
                            "--machine", "hub", "--evidence", str(evidence)]),
            ]
            for label, argv in cases:
                with self.subTest(action=label):
                    evidence.write_text('{"old": true}\n', encoding="utf-8")
                    with patch.dict(os.environ, {"PERSONA_OPERATION_DEPLOY_LOCKED": "1"}, clear=False), \
                            patch.object(sys, "argv", argv), \
                            patch.object(action, "state_root", return_value=installed), \
                            patch.object(action, "api", return_value={"sent": True}), \
                            patch.object(action.subprocess, "call", return_value=0), \
                            patch.object(action, "verify", return_value={"commit": COMMIT, "confirmed": True}), \
                            patch.object(action.os, "replace", side_effect=OSError("replace failed")), \
                            patch.object(Path, "replace", side_effect=OSError("replace failed")):
                        with self.assertRaises(OSError):
                            action.main()
                    self.assertEqual(json.loads(evidence.read_text(encoding="utf-8")), {"old": True})
                    self.assertEqual([p.name for p in evidence_dir.iterdir()], ["evidence.json"],
                                     f"{label} leaked temporary evidence files on replace failure")

                    fsync_modes = []
                    real_fsync = action.os.fsync

                    def spy_fsync(fd):
                        fsync_modes.append(stat.S_IMODE(os.fstat(fd).st_mode))
                        return real_fsync(fd)

                    with patch.dict(os.environ, {"PERSONA_OPERATION_DEPLOY_LOCKED": "1"}, clear=False), \
                            patch.object(sys, "argv", argv), \
                            patch.object(action, "state_root", return_value=installed), \
                            patch.object(action, "api", return_value={"sent": True}), \
                            patch.object(action.subprocess, "call", return_value=0), \
                            patch.object(action, "verify", return_value={"commit": COMMIT, "confirmed": True}), \
                            patch.object(action.os, "fsync", side_effect=spy_fsync):
                        rc = action.main()
                    self.assertEqual(rc, 0)
                    self.assertEqual(fsync_modes, [file_modes.reported(0o600)],
                                     f"{label} must fsync a 0600 temp file before replacing")
                    file_modes.assert_mode(self, evidence, 0o600)
                    self.assertEqual([p.name for p in evidence_dir.iterdir()], ["evidence.json"])

    @staticmethod
    def _write_web_tree(root, files):
        if root.exists():
            shutil.rmtree(root)
        root.mkdir(parents=True)
        for rel, content in files.items():
            path = root / rel
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(content, encoding="utf-8")

    @staticmethod
    def _run_web_swap(built, state_home):
        buf = io.BytesIO()
        with tarfile.open(fileobj=buf, mode="w:gz") as tar:
            for path in sorted(built.rglob("*")):
                if path.is_file():
                    tar.add(path, arcname="./" + path.relative_to(built).as_posix())
        subprocess.run(
            [BASH, str(WEB_SWAP)],
            input=buf.getvalue(),
            env={**os.environ, "PERSONA_HOME": str(state_home)},
            check=True,
        )

    def test_web_swap_v1_to_v2_matches_installed_web_and_receipt(self):
        v1 = {
            "index.html": "<html>v1</html>",
            "assets/main-v1.js": "main v1",
            "assets/chunks/lazy-v1.js": "lazy v1",
            "assets/shared-AAAA.js": "shared v1",
        }
        v2 = {
            "index.html": "<html>v2</html>",
            "assets/main-v2.js": "main v2",
            "assets/chunks/lazy-v2.js": "lazy v2",
            "assets/shared-AAAA.js": "shared v2",
        }
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            state = root / "state"
            state.mkdir()
            built_v1, built_v2 = root / "dist-v1", root / "dist-v2"
            self._write_web_tree(built_v1, v1)
            self._write_web_tree(built_v2, v2)

            self._run_web_swap(built_v1, state)
            installed = state / "web"
            self.assertTrue(action.installed_web_matches(built_v1, installed))

            # Swap v2 over v1: web-swap.sh writes .assets-own and preserves v1's assets/* files.
            self._run_web_swap(built_v2, state)
            self.assertTrue((installed / ".assets-own").is_file())
            self.assertTrue((installed / "assets/main-v1.js").is_file())
            self.assertTrue((installed / "assets/chunks/lazy-v1.js").is_file())
            self.assertNotEqual(action.tree_digest(built_v2), action.tree_digest(installed))
            self.assertTrue(action.installed_web_matches(built_v2, installed))

            receipt = {"commit": COMMIT, "web_sha256": action.tree_digest(built_v2)}
            self.assertTrue(action.bundled_web_matches(receipt, COMMIT, built_v2, installed))
            self.assertFalse(action.bundled_web_matches(receipt, COMMIT, built_v1, installed))

            # Also verify deploy and web CLI actions end-to-end with real web-swap.sh output.
            worktree = root / "worktree"
            self._write_web_tree(worktree / "web/dist", v2)
            evidence = root / "evidence.json"

            def fake_deploy_call(cmd, cwd=None):
                self._run_web_swap(Path(cwd) / "web/dist", state)
                return 0

            with patch.dict(os.environ, {"PERSONA_OPERATION_DEPLOY_LOCKED": "1"}, clear=False), \
                    patch.object(action, "state_root", return_value=state), \
                    patch.object(action.subprocess, "call", side_effect=fake_deploy_call), \
                    patch.object(action, "verify", return_value={"commit": COMMIT, "confirmed": True}), \
                    patch.object(sys, "argv", ["hub_action.py", "deploy", "--commit", COMMIT,
                                               "--worktree", str(worktree), "--machine", "hub",
                                               "--evidence", str(evidence)]):
                self.assertEqual(action.main(), 0)
            saved = json.loads(evidence.read_text(encoding="utf-8"))
            self.assertEqual(saved["web_sha256"], action.tree_digest(built_v2))

            # Subsequent `web` action with the saved receipt skips deploy.sh because web-swap matches.
            with patch.dict(os.environ, {"PERSONA_OPERATION_DEPLOY_LOCKED": "1"}, clear=False), \
                    patch.object(action, "state_root", return_value=state), \
                    patch.object(action.subprocess, "call", side_effect=AssertionError("must reuse bundled web")), \
                    patch.object(sys, "argv", ["hub_action.py", "web", "--commit", COMMIT,
                                               "--worktree", str(worktree), "--receipt", str(evidence)]):
                self.assertEqual(action.main(), 0)

            # `web` action without receipt runs deploy.sh web (web-swap.sh) and verifies installed_web.
            with patch.dict(os.environ, {"PERSONA_OPERATION_DEPLOY_LOCKED": "1"}, clear=False), \
                    patch.object(action, "state_root", return_value=state), \
                    patch.object(action.subprocess, "call", side_effect=fake_deploy_call), \
                    patch.object(sys, "argv", ["hub_action.py", "web", "--commit", COMMIT,
                                               "--worktree", str(worktree)]):
                self.assertEqual(action.main(), 0)

    def test_web_swap_rejects_stale_non_assets_tampered_bytes_and_bad_manifest(self):
        v1 = {"index.html": "v1", "assets/main-v1.js": "m1"}
        v2 = {"index.html": "v2", "assets/main-v2.js": "m2", "assets/shared.js": "s2"}
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            built_v1, built_v2 = root / "v1", root / "v2"
            self._write_web_tree(built_v1, v1)
            self._write_web_tree(built_v2, v2)

            def fresh_swapped():
                state = root / f"state-{len(list(root.glob('state-*')))}"
                state.mkdir()
                self._run_web_swap(built_v1, state)
                self._run_web_swap(built_v2, state)
                return state / "web"

            # (a) Tampered built file bytes or missing built file.
            inst = fresh_swapped()
            (inst / "assets/shared.js").write_text("stale v1 bytes", encoding="utf-8")
            self.assertFalse(action.installed_web_matches(built_v2, inst))

            inst = fresh_swapped()
            (inst / "index.html").write_text("stale index", encoding="utf-8")
            self.assertFalse(action.installed_web_matches(built_v2, inst))

            inst = fresh_swapped()
            (inst / "assets/main-v2.js").unlink()
            self.assertFalse(action.installed_web_matches(built_v2, inst))

            # (b) .assets-own mismatches built_web's assets/* list (extra, missing, duplicate, blank, invalid UTF-8).
            for bad_own in (
                b"assets/main-v1.js\nassets/main-v2.js\nassets/shared.js\n",
                b"assets/main-v2.js\n",
                b"assets/main-v2.js\nassets/main-v2.js\n",
                b"assets/main-v2.js\nassets/shared.js\n\n",
                b"\xff\xfe",
            ):
                inst = fresh_swapped()
                (inst / ".assets-own").write_bytes(bad_own)
                self.assertFalse(action.installed_web_matches(built_v2, inst), bad_own)

            # (c) Extra non-assets/ stale files are rejected.
            for stale_rel in ("stale.html", ".assets-previous", "assets-other/old.js"):
                inst = fresh_swapped()
                stale = inst / stale_rel
                stale.parent.mkdir(parents=True, exist_ok=True)
                stale.write_text("stale", encoding="utf-8")
                self.assertFalse(action.installed_web_matches(built_v2, inst), stale_rel)

            # Symlinks inside preserved assets/ are still rejected.
            inst = fresh_swapped()
            (inst / "assets/evil.js").symlink_to(inst / "index.html")
            with self.assertRaises(RuntimeError):
                action.installed_web_matches(built_v2, inst)
            receipt = {"commit": COMMIT, "web_sha256": action.tree_digest(built_v2)}
            self.assertFalse(action.bundled_web_matches(receipt, COMMIT, built_v2, inst))

            # Without .assets-own, extra assets/* files are not allowed.
            inst = fresh_swapped()
            (inst / ".assets-own").unlink()
            self.assertFalse(action.installed_web_matches(built_v2, inst))

            # A build with no assets/ directory swapped over v1 produces empty .assets-own and still verifies.
            built_no_assets = root / "v3"
            self._write_web_tree(built_no_assets, {"index.html": "v3"})
            state = root / "state-no-assets"
            state.mkdir()
            self._run_web_swap(built_v1, state)
            self._run_web_swap(built_no_assets, state)
            self.assertEqual((state / "web/.assets-own").read_text(encoding="utf-8"), "")
            self.assertTrue((state / "web/assets/main-v1.js").is_file())
            self.assertTrue(action.installed_web_matches(built_no_assets, state / "web"))


if __name__ == "__main__":
    unittest.main()

"""An explicit release PR is the only new CI publication input."""
import base64
import json
import gzip
import hashlib
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import io

sys.path.insert(0, str(Path(__file__).resolve().parent))
import release_pr as release

COMMIT = "a" * 40
OTHER = "b" * 40


class ReleasePRTests(unittest.TestCase):
    def pr(self, **changes):
        value = {"state": "OPEN", "isDraft": False, "baseRefName": "main", "headRefOid": COMMIT,
                 "headRepository": {"nameWithOwner": "nwverse/persona"}, "author": {"login": "chyroc"},
                 "title": "release: v0.9.2-beta.2"}
        value.update(changes)
        return value

    def test_only_an_admin_same_repository_release_pr_can_publish(self):
        self.assertEqual(release.verify_pr(self.pr(), "nwverse/persona", True), "0.9.2-beta.2")
        for change in ({"state": "MERGED"}, {"isDraft": True}, {"baseRefName": "other"},
                       {"headRepository": {"nameWithOwner": "fork/persona"}}, {"author": {"login": "other"}},
                       {"title": "feat: a release-looking title"}, {"title": "release: latest"}):
            with self.subTest(change=change), self.assertRaises(release.ReleaseError):
                release.verify_pr(self.pr(**change), "nwverse/persona", True)

    def test_stable_and_beta_titles_cannot_swap_channels(self):
        self.assertEqual(release.verify_pr(self.pr(title="release: v0.9.2"), "nwverse/persona", False), "0.9.2")
        for title, beta in (("release: v0.9.2", True), ("release: v0.9.2-beta.2", False),
                            ("release: v0.9.2-rc.1", False), ("release: v0.9.2-beta.2 extra", True)):
            with self.subTest(title=title), self.assertRaises(release.ReleaseError):
                release.verify_pr(self.pr(title=title), "nwverse/persona", beta)

    def test_version_allocation_never_reuses_an_immutable_tag(self):
        def remote(command, **kwargs):
            return ("a" * 40 + "\trefs/tags/v0.9.1\n" + "b" * 40 + "\trefs/tags/v0.9.1-beta.1\n"
                    + "c" * 40 + "\trefs/tags/v0.9.1-beta.2\n")
        with patch.object(release, "tags", return_value={"v0.9.1": "a" * 40, "v0.9.1-beta.1": "b" * 40, "v0.9.1-beta.2": "c" * 40}):
            self.assertEqual(release.next_version("nwverse/persona", True, stable_tag="v0.9.1"), "0.9.1-beta.3")
            self.assertEqual(release.next_version("nwverse/persona", False, "0.9.2"), "0.9.2")
        with patch.object(release, "tags", return_value={"v0.9.2": "a" * 40}):
            with self.assertRaises(release.ReleaseError):
                release.next_version("nwverse/persona", False, "0.9.2")

    def test_plan_binds_the_merge_result_not_just_a_pr_head(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "release.json"
            with patch.object(release.subprocess, "check_output", return_value="1794790000\n"):
                data = release.write_plan(path, "nwverse/persona", "beta", "0.9.1-beta.3", COMMIT, 12, OTHER, build=202611191200)
            self.assertEqual(data["tag"], "v0.9.1-beta.3")
            self.assertEqual(data["merge_commit"], OTHER)
            self.assertEqual(release.load_plan(path, "nwverse/persona", "beta", COMMIT)["pr"], 12)
            for commit in (OTHER, "not-a-sha"):
                with self.subTest(commit=commit), self.assertRaises(release.ReleaseError):
                    release.load_plan(path, "nwverse/persona", "beta", commit)
            with self.assertRaises(release.ReleaseError):
                release.load_plan(path, "nwverse/persona", "release", COMMIT)

    def test_artifact_receipt_hashes_the_exact_files_and_rejects_a_missing_platform(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            artifacts = root / "artifacts"
            artifacts.mkdir()
            (artifacts / "latest.json").write_text('{"version":"0.9.1-beta.3"}')
            (artifacts / "Persona-test.apk").write_bytes(b"signed fixture")
            plan = root / "release.json"
            release.write_plan(plan, "nwverse/persona", "beta", "0.9.1-beta.3", COMMIT, 12, COMMIT, build=202611191200)
            data = release.verify_artifacts(plan, "nwverse/persona", "beta", COMMIT, (artifacts,))
            self.assertEqual(len(data["artifacts"]), 2)
            self.assertNotIn("release.json", {item["name"] for item in data["artifacts"]})
            with self.assertRaises((release.ReleaseError, OSError)):
                release.verify_artifacts(plan, "nwverse/persona", "beta", COMMIT, (root / "missing",))


    def test_merged_pr_and_actor_must_match_the_actual_merge_commit(self):
        pr = self.pr(state="MERGED", mergeCommit={"oid": COMMIT}, mergedBy={"login": "chyroc"}, title="release: v0.9.2-beta.2")
        self.assertEqual(release.verify_merged_pr(pr, "nwverse/persona", "beta", COMMIT, "chyroc"), "0.9.2-beta.2")
        for change in ({"state": "OPEN"}, {"mergeCommit": {"oid": OTHER}}, {"mergedBy": {"login": "other"}},
                       {"author": {"login": "other"}}, {"headRepository": {"nameWithOwner": "fork/persona"}}):
            with self.subTest(change=change), self.assertRaises(release.ReleaseError):
                release.verify_merged_pr(self.pr(**{**pr, **change}), "nwverse/persona", "beta", COMMIT, "chyroc")
        for merger in (None, "other", "github-actions[bot]", "github-actions"):
            with self.subTest(merger=merger), self.assertRaises(release.ReleaseError):
                release.verify_merged_pr({**pr, "mergedBy": None if merger is None else {"login": merger}},
                                         "nwverse/persona", "beta", COMMIT, "chyroc")
        with self.assertRaises(release.ReleaseError):
            release.verify_merged_pr(pr, "nwverse/persona", "beta", COMMIT, "other")

    def test_cli_web_receipt_binds_the_same_manifest_and_every_download(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            downloads = root / "downloads"
            downloads.mkdir()
            plan_path = root / "plan.json"
            release.write_plan(plan_path, "nwverse/persona", "beta", "0.9.1-beta.3", COMMIT, 12, COMMIT, build=202611191200)
            manifest = {"version": "0.9.1-beta.3", "commit": COMMIT, "build": release.load_plan(plan_path, "nwverse/persona", "beta", COMMIT)["build"],
                        "channel": "beta", "files": {}, "links": {}, "nodes": {}}
            for group, name in (("files", "personad-linux-amd64.gz"), ("links", "persona-link-windows-amd64.exe.gz"),
                                ("nodes", "persona-node-windows-amd64.exe.gz")):
                raw = name.encode()
                packed = gzip.compress(raw, mtime=0)
                entry = {"name": name, "size": len(packed), "sha256": hashlib.sha256(packed).hexdigest(),
                         "binary_sha256": hashlib.sha256(raw).hexdigest()}
                if group == "files":
                    manifest[group]["linux-amd64"] = entry
                elif group == "links":
                    manifest[group]["windows-amd64"] = entry
                else:
                    manifest[group].setdefault("persona-node", {})["windows-amd64"] = entry
                (downloads / name).write_bytes(packed)
            (downloads / "latest.json").write_text(json.dumps(manifest))
            for name in ("install.sh", "VERSION", "SHA256SUMS"):
                (downloads / name).write_text(name)
            for name in ("install.sh", "VERSION", "SHA256SUMS", "latest.json"):
                path = downloads / name
                content = path.read_bytes()
                for kind in ("missing", "empty", "symlink"):
                    path.unlink()
                    if kind == "empty":
                        path.write_bytes(b"")
                    elif kind == "symlink":
                        target = root / "bootstrap-target"
                        target.write_bytes(content)
                        path.symlink_to(target)
                    with self.subTest(name=name, kind=kind), self.assertRaisesRegex(release.ReleaseError, "bootstrap"):
                        release.bind_cli_web(plan_path, downloads)
                    if path.is_symlink() or path.exists():
                        path.unlink()
                    path.write_bytes(content)
            data = release.bind_cli_web(plan_path, downloads)
            self.assertEqual(len(data["artifacts"]), 7)
            release.verify_artifacts(plan_path, "nwverse/persona", "beta", COMMIT)
            android = root / "android"
            android.mkdir()
            (android / "Persona-test.apk").write_bytes(b"signed fixture")
            (android / "android.json").write_text('{"version":"0.9.1-beta.3"}')
            data = release.verify_artifacts(plan_path, "nwverse/persona", "beta", COMMIT, (android,))
            self.assertEqual(len(data["artifacts"]), 9)
            self.assertIn("android.json", {item["name"] for item in data["artifacts"]})
            # A platform job sees the CLI/Web install.sh in its download directory as well as in the plan. Presenting
            # the same bytes again is idempotent, not an ownership conflict; changed bytes still fail closed.
            repeated = root / "repeated"
            repeated.mkdir()
            for item in data["artifacts"]:
                target = repeated / item["name"]
                target.write_bytes(Path(item["path"]).read_bytes())
            count = len(data["artifacts"])
            self.assertEqual(len(release.verify_artifacts(plan_path, "nwverse/persona", "beta", COMMIT, (repeated,))["artifacts"]), count)
            (repeated / "install.sh").write_text("different bytes")
            with self.assertRaises(release.ReleaseError):
                release.verify_artifacts(plan_path, "nwverse/persona", "beta", COMMIT, (repeated,))
            (repeated / "install.sh").write_text("install.sh")
            self.assertEqual(len(release.verify_artifacts(plan_path, "nwverse/persona", "beta", COMMIT, (repeated,))["artifacts"]), count)
            (downloads / "personad-linux-amd64.gz").write_bytes(b"changed")
            with self.assertRaises(release.ReleaseError):
                release.verify_artifacts(plan_path, "nwverse/persona", "beta", COMMIT)
            (downloads / "persona-node-windows-amd64.exe.gz").unlink()
            with self.assertRaises(release.ReleaseError):
                release.bind_cli_web(plan_path, downloads)


    def test_schedule_skips_the_same_source_and_selects_stable_version_by_change(self):
        with patch.object(release, "tags", return_value={"v0.9.1": "a" * 40, "v0.9.1-beta.1": "b" * 40}):
            self.assertEqual(release.schedule_version("nwverse/persona", "beta", "v0.9.1", COMMIT, COMMIT, []), None)
            self.assertEqual(release.schedule_version("nwverse/persona", "beta", "v0.9.1", COMMIT, OTHER, []), "0.9.1-beta.2")
            self.assertEqual(release.schedule_version("nwverse/persona", "release", "v0.9.1", COMMIT, COMMIT, []), None)
            self.assertEqual(release.schedule_version("nwverse/persona", "release", "v0.9.1", COMMIT, OTHER, ["fix: repair a bug"]), "0.9.2")
            self.assertEqual(release.schedule_version("nwverse/persona", "release", "v0.9.1", COMMIT, OTHER, ["feat(ui): a feature"]), "0.10.0")
            for subject in ("Add phone-approved encrypted secret storage from local files (#13059)",
                            "Android: add starred messages support and Starred sidebar page (#12925)",
                            "iOS: saved prompts in the / list and the assistant's Saved Prompts page (#9436) (#10581)",
                            "Watch: support a new complication",
                            "feature(iPhone): share a recording"):
                with self.subTest(minor_subject=subject):
                    self.assertTrue(release.feature_subject(subject))
                    self.assertEqual(release.stable_version("v0.9.1", ["fix: repair a bug", subject]), "0.10.0")
            for subject in ("fix(android): repair a retry", "test: add an Android fixture",
                            "docs: document the new iOS feature", "Android: fix an offline border",
                            "iOS: remove the unused page", "Web: refactor the settings view",
                            "refactor: add no behavior", "Co-authored-by: Example <me@example.com>"):
                with self.subTest(patch_subject=subject):
                    self.assertFalse(release.feature_subject(subject))
                    self.assertEqual(release.stable_version("v0.9.1", [subject]), "0.9.2")


    def test_orphaned_release_branches_reserve_their_versions(self):
        with patch.object(release, "tags", return_value={"v0.9.1": "a" * 40, "v0.9.1-beta.1": "b" * 40, "v0.9.1-beta.8": "c" * 40}):
            self.assertEqual(release.next_version("nwverse/persona", True, stable_tag="v0.9.1",
                reserved=("0.9.1-beta.9",)), "0.9.1-beta.10")
            self.assertEqual(release.next_version("nwverse/persona", True, stable_tag="v0.9.1",
                reserved=("0.9.1-beta.9", "0.9.1-beta.10")), "0.9.1-beta.11")
            self.assertEqual(release.schedule_version("nwverse/persona", "beta", "v0.9.1", COMMIT, OTHER, [],
                reserved=("0.9.1-beta.10",)), "0.9.1-beta.11")


    def test_manifest_digest_is_compatible_with_system_python_and_unchanged(self):
        self.assertEqual(release.sha256_stream(io.BytesIO(b"release bytes")),
                         "ff7a5e6429d2c8511521e4abf41cd54a3e525ef4a1f24f8d1c67ede9d17874dd")
        with patch.object(release.hashlib, "file_digest", create=True, side_effect=AssertionError("Python 3.11+ API used")):
            release.sha256_stream(io.BytesIO(b"release bytes"))

    def test_manifest_size_and_both_digests_must_match_the_download(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            raw = b"exact executable bytes"
            packed = gzip.compress(raw, mtime=0)
            (root / "personad-linux-amd64.gz").write_bytes(packed)
            good = {"name": "personad-linux-amd64.gz", "size": len(packed),
                    "sha256": hashlib.sha256(packed).hexdigest(), "binary_sha256": hashlib.sha256(raw).hexdigest()}
            release.check_manifest_bytes(root, good)
            for key, value in (("size", len(packed) + 1), ("sha256", "0" * 64), ("binary_sha256", "0" * 64)):
                with self.subTest(key=key), self.assertRaises(release.ReleaseError):
                    release.check_manifest_bytes(root, {**good, key: value})

    def test_build_numbers_are_unique_and_monotonic_not_commit_minutes(self):
        with patch.object(release.subprocess, "check_output", return_value="202611191201\n"):
            self.assertEqual(release.next_build(202611191200), 202611191201)
            self.assertEqual(release.next_build(202611191201), 202611191202)
        with self.assertRaises(release.ReleaseError):
            release.next_build(999999999999)

    def test_beta_allocation_skips_all_existing_versions_even_with_pending_stable(self):
        with patch.object(release, "tags", return_value={"v0.9.1": "a" * 40, "v0.9.2": "b" * 40, "v0.9.1-beta.2": "c" * 40}):
            self.assertEqual(release.next_version("nwverse/persona", True), "0.9.2-beta.3")
            self.assertEqual(release.next_version("nwverse/persona", True, stable_tag="v0.9.1"), "0.9.1-beta.3")

    def test_resolve_target_commit_accepts_pinned_ancestor_and_rejects_tampering(self):
        with tempfile.TemporaryDirectory() as directory:
            repo = Path(directory)
            env = {
                "GIT_AUTHOR_NAME": "Test",
                "GIT_AUTHOR_EMAIL": "test@example.com",
                "GIT_COMMITTER_NAME": "Test",
                "GIT_COMMITTER_EMAIL": "test@example.com",
            }
            subprocess.run(["git", "init", "-b", "main"], cwd=repo, check=True, capture_output=True)

            def commit(name):
                (repo / "f.txt").write_text(name + "\n")
                subprocess.run(["git", "add", "f.txt"], cwd=repo, check=True)
                subprocess.run(["git", "commit", "-m", name], cwd=repo, env=env, check=True, capture_output=True)
                return subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=repo, text=True).strip()

            green = commit("green")
            merge = commit("merge")
            plan_dir = repo / ".github/release-prs"
            plan_dir.mkdir(parents=True)

            # Absent descriptor falls back to merge_commit for backward compatibility.
            self.assertEqual(
                release.resolve_target_commit(plan_dir, "0.9.1-beta.3", "beta", merge, cwd=repo),
                merge,
            )

            descriptor = plan_dir / "0.9.1-beta.3.json"
            descriptor.write_text(json.dumps({
                "version": "0.9.1-beta.3",
                "commit": green,
                "ci_run_id": 123456,
                "channel": "beta",
            }))
            self.assertEqual(
                release.resolve_target_commit(plan_dir, "0.9.1-beta.3", "beta", merge, cwd=repo),
                green,
            )

            # Non-ancestor target fails closed.
            descriptor.write_text(json.dumps({
                "version": "0.9.1-beta.3",
                "commit": merge,
                "ci_run_id": 123456,
                "channel": "beta",
            }))
            with self.assertRaises(release.ReleaseError):
                release.resolve_target_commit(plan_dir, "0.9.1-beta.3", "beta", green, cwd=repo)

            # Channel, version, SHA, and ci_run_id mismatches all fail closed.
            for bad in (
                {"version": "0.9.1-beta.4", "commit": green, "channel": "beta"},
                {"version": "0.9.1-beta.3", "commit": green, "channel": "release"},
                {"version": "0.9.1-beta.3", "commit": "not-a-sha", "channel": "beta"},
                {"version": "0.9.1-beta.3", "commit": green, "channel": "beta", "ci_run_id": 0},
                {"version": "0.9.1-beta.3", "commit": green, "channel": "beta", "ci_run_id": "123"},
            ):
                descriptor.write_text(json.dumps(bad))
                with self.subTest(bad=bad), self.assertRaises(release.ReleaseError):
                    release.resolve_target_commit(plan_dir, "0.9.1-beta.3", "beta", merge, cwd=repo)

    def test_verify_artifacts_supports_distinct_pinned_target_and_merge_commit(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            artifacts = root / "artifacts"
            artifacts.mkdir()
            (artifacts / "latest.json").write_text('{"version":"0.9.1-beta.3"}')
            plan = root / "plan.json"
            release.write_plan(plan, "nwverse/persona", "beta", "0.9.1-beta.3", COMMIT, 12, OTHER, build=202611191200)
            # Without merge_commit, mismatch fails closed (backward-compatible default).
            with self.assertRaises(release.ReleaseError):
                release.verify_artifacts(plan, "nwverse/persona", "beta", COMMIT, (artifacts,))
            # With matching merge_commit, verification succeeds; wrong merge_commit fails closed.
            data = release.verify_artifacts(plan, "nwverse/persona", "beta", COMMIT, (artifacts,), merge_commit=OTHER)
            self.assertEqual(data["commit"], COMMIT)
            self.assertEqual(data["merge_commit"], OTHER)
            with self.assertRaises(release.ReleaseError):
                release.verify_artifacts(plan, "nwverse/persona", "beta", COMMIT, (artifacts,), merge_commit="c" * 40)

    def test_find_release_pr_matches_direct_merge_or_pinned_target_and_rejects_untrusted(self):
        pulls = [
            {
                "number": 101,
                "merged_at": "2026-11-30T10:00:00Z",
                "draft": False,
                "base": {"ref": "main"},
                "head": {"repo": {"full_name": "fork/persona"}},
                "user": {"login": "chyroc"},
                "title": "release: v0.9.2",
                "merge_commit_sha": COMMIT,
            },
            {
                "number": 102,
                "merged_at": "2026-11-30T10:00:00Z",
                "draft": False,
                "base": {"ref": "main"},
                "head": {"repo": {"full_name": "nwverse/persona"}},
                "user": {"login": "other"},
                "title": "release: v0.9.2",
                "merge_commit_sha": COMMIT,
            },
            {
                "number": 103,
                "merged_at": "2026-11-30T10:00:00Z",
                "draft": False,
                "base": {"ref": "main"},
                "head": {"repo": {"full_name": "nwverse/persona"}},
                "user": {"login": "chyroc"},
                "title": "release: v0.9.2",
                "merge_commit_sha": COMMIT,
            },
            {
                "number": 104,
                "merged_at": "2026-11-30T10:00:00Z",
                "draft": False,
                "base": {"ref": "main"},
                "head": {"repo": {"full_name": "nwverse/persona"}},
                "user": {"login": "chyroc"},
                "title": "release: v0.9.2-beta.1",
                "merge_commit_sha": OTHER,
            },
        ]

        def runner(argv, **kwargs):
            endpoint = argv[-1]
            if endpoint.startswith("repos/nwverse/persona/pulls"):
                return subprocess.CompletedProcess(argv, 0, stdout=json.dumps(pulls), stderr="")
            if ".github/release-prs/0.9.2-beta.1.json" in endpoint:
                content = base64.b64encode(json.dumps({
                    "version": "0.9.2-beta.1",
                    "channel": "beta",
                    "commit": COMMIT,
                }).encode("utf-8")).decode("ascii")
                return subprocess.CompletedProcess(argv, 0, stdout=json.dumps({"content": content}), stderr="")
            return subprocess.CompletedProcess(argv, 1, stdout="", stderr="gh: Not Found (HTTP 404)")

        self.assertEqual(release.find_release_pr("nwverse/persona", "v0.9.2", COMMIT, runner=runner), 103)
        self.assertEqual(release.find_release_pr("nwverse/persona", "v0.9.2-beta.1", COMMIT, runner=runner), 104)
        self.assertIsNone(release.find_release_pr("nwverse/persona", "v0.9.9", COMMIT, runner=runner))
        self.assertIsNone(release.find_release_pr("nwverse/persona", "v0.9.2-rc.1", COMMIT, runner=runner))

    def test_rebind_signed_darwin_updates_only_darwin_archives_and_indexes(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            downloads = root / "downloads"
            downloads.mkdir()
            plan_path = root / "plan.json"
            build = 202611301200
            release.write_plan(plan_path, "nwverse/persona", "release", "0.9.2", COMMIT, 103, OTHER, build=build)

            def build_manifest(raw_map):
                m = {
                    "version": "0.9.2",
                    "commit": COMMIT,
                    "build": build,
                    "channel": "release",
                    "files": {},
                    "links": {},
                    "nodes": {},
                    "programs": {},
                }
                sums = []
                for name, raw in sorted(raw_map.items()):
                    packed = gzip.compress(raw, mtime=0)
                    (downloads / name).write_bytes(packed)
                    sha = hashlib.sha256(packed).hexdigest()
                    sums.append(f"{sha}  {name}\n")
                    entry = {"name": name, "size": len(packed), "sha256": sha,
                             "binary_sha256": hashlib.sha256(raw).hexdigest()}
                    base = name.removesuffix(".gz")
                    if base.endswith(".exe"):
                        prog, rest = base.split("-", 1)
                        plat = rest.removesuffix(".exe")
                    else:
                        prog, plat = base.rsplit("-", 2)[0], "-".join(base.rsplit("-", 2)[1:])
                    if prog == "personad":
                        m["files"][plat] = entry
                    elif prog == "persona-link":
                        m["links"][plat] = entry
                    elif prog == "persona-node":
                        m["nodes"].setdefault(prog, {})[plat] = entry
                    else:
                        m["programs"].setdefault(prog, {})[plat] = entry
                (downloads / "SHA256SUMS").write_text("".join(sums), encoding="utf-8")
                (downloads / "latest.json").write_text(json.dumps(m), encoding="utf-8")

            raw_files = {}
            for prog in ("personad", "persona-node", "persona-link", "persona-hub", "persona-manager"):
                for arch in ("amd64", "arm64"):
                    raw_files[f"{prog}-darwin-{arch}.gz"] = f"unsigned-{prog}-{arch}".encode()
                    raw_files[f"{prog}-linux-{arch}.gz"] = f"linux-{prog}-{arch}".encode()
            for prog in ("personad", "persona-node", "persona-link"):
                raw_files[f"{prog}-windows-amd64.exe.gz"] = f"win-{prog}".encode()
            build_manifest(raw_files)
            for name in ("install.sh", "VERSION"):
                (downloads / name).write_text(name, encoding="utf-8")
            release.bind_cli_web(plan_path, downloads)
            extra = root / "extra"
            extra.mkdir()
            (extra / "Persona-0.9.2-android.apk").write_bytes(b"apk-bytes")
            (extra / "android.json").write_text('{"version":"0.9.2"}', encoding="utf-8")
            release.verify_artifacts(plan_path, "nwverse/persona", "release", COMMIT, (extra,), merge_commit=OTHER)
            # Materialize extra files into downloads as verify job does.
            for name in ("Persona-0.9.2-android.apk", "android.json"):
                (downloads / name).write_bytes((extra / name).read_bytes())
            # Refresh plan paths to downloads/.
            plan_data = json.loads(plan_path.read_text(encoding="utf-8"))
            for item in plan_data["artifacts"]:
                item["path"] = str(downloads / item["name"])
            plan_path.write_text(json.dumps(plan_data, indent=2) + "\n", encoding="utf-8")

            # Unchanged Darwin archives must fail closed.
            with self.assertRaisesRegex(release.ReleaseError, "was not updated"):
                release.rebind_signed_darwin(plan_path, downloads, "nwverse/persona", "release", COMMIT, OTHER)

            # Update all 10 Darwin archives with signed bytes and rebuild SHA256SUMS + latest.json.
            pre_rebind_plan = plan_path.read_text(encoding="utf-8")
            signed_raw = dict(raw_files)
            for name in release.DARWIN_CLI_ARCHIVES:
                signed_raw[name] = b"signed-" + raw_files[name]
            build_manifest(signed_raw)

            rebound = release.rebind_signed_darwin(plan_path, downloads, "nwverse/persona", "release", COMMIT, OTHER)
            self.assertTrue(rebound["darwin_cli_signed"])
            rebound_by_name = {item["name"]: item["sha256"] for item in rebound["artifacts"]}
            self.assertEqual(
                rebound_by_name["personad-darwin-arm64.gz"],
                hashlib.sha256((downloads / "personad-darwin-arm64.gz").read_bytes()).hexdigest(),
            )
            self.assertEqual(
                rebound_by_name["personad-linux-amd64.gz"],
                hashlib.sha256((downloads / "personad-linux-amd64.gz").read_bytes()).hexdigest(),
            )
            # verify_artifacts passes on the rebound plan.
            release.verify_artifacts(plan_path, "nwverse/persona", "release", COMMIT, (), merge_commit=OTHER)

            # Negative checks against the pre-rebind verified plan.
            plan_path.write_text(pre_rebind_plan, encoding="utf-8")

            # Tampering with a non-Darwin artifact fails closed.
            orig_linux = (downloads / "personad-linux-amd64.gz").read_bytes()
            (downloads / "personad-linux-amd64.gz").write_bytes(b"tampered")
            with self.assertRaisesRegex(release.ReleaseError, "non-darwin artifact changed"):
                release.rebind_signed_darwin(plan_path, downloads, "nwverse/persona", "release", COMMIT, OTHER)
            (downloads / "personad-linux-amd64.gz").write_bytes(orig_linux)

            # Adding an unexpected file fails closed.
            (downloads / "rogue.txt").write_text("bad", encoding="utf-8")
            with self.assertRaisesRegex(release.ReleaseError, "differ from the verified plan"):
                release.rebind_signed_darwin(plan_path, downloads, "nwverse/persona", "release", COMMIT, OTHER)
            (downloads / "rogue.txt").unlink()

            # Tampering with latest.json channel fails closed.
            bad_manifest = json.loads((downloads / "latest.json").read_text(encoding="utf-8"))
            bad_manifest["channel"] = "beta"
            (downloads / "latest.json").write_text(json.dumps(bad_manifest), encoding="utf-8")
            with self.assertRaisesRegex(release.ReleaseError, "exact version, source, build and channel"):
                release.rebind_signed_darwin(plan_path, downloads, "nwverse/persona", "release", COMMIT, OTHER)

    def test_schedule_version_honors_reserved_stable_and_retry_branches(self):
        with patch.object(release, "tags", return_value={"v0.9.1": "a" * 40, "v0.9.1-beta.8": "b" * 40}):
            for reserved in (("0.9.2",), ("v0.9.2",), ("0.9.2-r1",)):
                with self.subTest(reserved=reserved), self.assertRaises(release.ReleaseError):
                    release.schedule_version(
                        "nwverse/persona", "release", "v0.9.1", COMMIT, OTHER,
                        ["fix: repair a bug"], reserved=reserved,
                    )
                with self.subTest(next_reserved=reserved), self.assertRaises(release.ReleaseError):
                    release.next_version("nwverse/persona", False, "0.9.2", reserved=reserved)
            self.assertEqual(
                release.schedule_version(
                    "nwverse/persona", "beta", "v0.9.1", COMMIT, OTHER, [],
                    reserved=("0.9.1-beta.9-r2",),
                ),
                "0.9.1-beta.10",
            )

    def test_release_title_rejects_uppercase_beta_zero_beta_and_leading_zero_versions(self):
        for title in (
            "release: v0.9.2-BETA.1",
            "release: v0.9.2-Beta.2",
            "release: v0.9.2-beta.0",
            "release: v01.9.2",
            "release: v0.09.2",
            "release: v0.9.02",
        ):
            for beta in (False, True):
                with self.subTest(title=title, beta=beta), self.assertRaises(release.ReleaseError):
                    release.release_title(title, beta)

    def test_breaking_feat_subjects_trigger_minor_bump(self):
        for subject in (
            "feat!: replace legacy wire endpoint",
            "feat(hub)!: drop unversioned RPC",
            "Feat(web): add keyboard shortcut",
        ):
            with self.subTest(subject=subject):
                self.assertTrue(release.feature_subject(subject))
                self.assertEqual(release.stable_version("v0.9.1", [subject]), "0.10.0")

    def test_verify_pr_rejects_null_author_and_missing_or_invalid_head_oid(self):
        for change in ({"author": None}, {"headRefOid": None}, {"headRefOid": "not-a-sha"}):
            with self.subTest(change=change), self.assertRaises(release.ReleaseError):
                release.verify_pr(self.pr(**change), "nwverse/persona", True)

    def test_check_manifest_bytes_rejects_traversal_symlinks_and_bool_size(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            downloads = root / "downloads"
            downloads.mkdir()
            raw = b"exact executable bytes"
            packed = gzip.compress(raw, mtime=0)
            outside = root / "outside.gz"
            outside.write_bytes(packed)
            good_outside = {
                "name": "../outside.gz",
                "size": len(packed),
                "sha256": hashlib.sha256(packed).hexdigest(),
                "binary_sha256": hashlib.sha256(raw).hexdigest(),
            }
            with self.assertRaises(release.ReleaseError):
                release.check_manifest_bytes(downloads, good_outside)

            link = downloads / "personad-linux-amd64.gz"
            link.symlink_to(outside)
            with self.assertRaises(release.ReleaseError):
                release.check_manifest_bytes(downloads, {**good_outside, "name": "personad-linux-amd64.gz"})
            link.unlink()

            one_byte = downloads / "one.gz"
            one_byte.write_bytes(b"x")
            with self.assertRaises(release.ReleaseError):
                release.check_manifest_bytes(downloads, {
                    "name": "one.gz",
                    "size": True,
                    "sha256": hashlib.sha256(b"x").hexdigest(),
                    "binary_sha256": "0" * 64,
                })

    def test_find_release_pr_enforces_exact_release_title_case(self):
        pulls = [{
            "number": 205,
            "merged_at": "2026-11-30T10:00:00Z",
            "draft": False,
            "base": {"ref": "main"},
            "head": {"repo": {"full_name": "nwverse/persona"}},
            "user": {"login": "chyroc"},
            "title": "RELEASE: v0.9.2",
            "merge_commit_sha": COMMIT,
        }]

        def runner(argv, **kwargs):
            return subprocess.CompletedProcess(argv, 0, stdout=json.dumps(pulls), stderr="")

        self.assertIsNone(release.find_release_pr("nwverse/persona", "v0.9.2", COMMIT, runner=runner))


if __name__ == "__main__":
    unittest.main()

"""Regression tests for scripts/ci/verify_dual_track.sh (tracking issue #40625).

Runs the runner inside isolated temporary git repositories so the real checkout
and its files are never touched. Covers the three review findings on the
dual-track runner:

- exact-pr-head refuses dirty worktrees (staged, unstaged and untracked);
- working-tree accepts a dirty tree, records target=working-tree and a
  deterministic tree digest, and fails when that digest changes mid-run even
  if the already-dirty file's porcelain status does not change;
- --changed fails closed when BASE_REF cannot be resolved, mirrors every
  path trigger of .github/workflows/upgrade-formal.yml to formal-existing, and
  selects formal-permconfirm for spec/formal/permconfirm/** and
  server/internal/assistant/task/permconfirm/**.
"""
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest


WORKTREE_ROOT = Path(__file__).resolve().parents[2]
RUNNER = WORKTREE_ROOT / "scripts/ci/verify_dual_track.sh"

DEFAULT_FILES = {
    "tracked.txt": "base\n",
    "scripts/test/test_doc_paths.py": "raise SystemExit(0)\n",
    "scripts/test/test_doc_sections.py": "raise SystemExit(0)\n",
    "scripts/test/test_doc_wire.py": "raise SystemExit(0)\n",
    "scripts/test/test_doc_go_paths.py": "raise SystemExit(0)\n",
    "scripts/hooks/sync_review_ux.py": "raise SystemExit(0)\n",
    "scripts/ci/upgrade_formal.sh": "#!/usr/bin/env bash\nexit 0\n",
    "scripts/ci/verify_formal_permconfirm.sh": "#!/usr/bin/env bash\necho stub-formal-permconfirm\nexit 0\n",
    "scripts/ci/agy_trace_check.py": "raise SystemExit(0)\n",
    "apple/verify/composer-hold/run.sh": "#!/usr/bin/env bash\nexit 0\n",
    "server/internal/node/agentexec/agy/turnfsm/tla/.keep": "stub\n",
}

GO_STUB = """#!/usr/bin/env bash
if [ -n "${AGY_TRACE_OUT:-}" ]; then
  printf '{"stub":true}\\n' > "$AGY_TRACE_OUT"
fi
exit 0
"""

JAVA_STUB = """#!/usr/bin/env bash
echo "Model checking completed. No error has been found"
exit 0
"""

MUTATING_DOC_STUB = """from pathlib import Path
p = Path("tracked.txt")
p.write_text(p.read_text(encoding="utf-8") + "mutated\\n", encoding="utf-8")
"""

MUTATING_UNTRACKED_NON_ASCII_STUB = """from pathlib import Path
p = Path("café.txt")
p.write_text(p.read_text(encoding="utf-8") + "mutated\\n", encoding="utf-8")
"""

STAGE_MUTATING_DOC_STUB = """from pathlib import Path
import subprocess
p = Path("tracked.txt")
p.write_text("staged-after\\n", encoding="utf-8")
subprocess.run(["git", "add", "tracked.txt"], check=True)
p.write_text("worktree\\n", encoding="utf-8")
"""

TARGET_IDENTITY = re.compile(
    r"target=working-tree sha=([0-9a-f]{40,64}) tree=([0-9a-f]{64})")


class VerifyDualTrackRunnerTests(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="verify-dual-track-test-"))
        self.repo = self.tmp / "repo"
        self.env = self._build_env()

    def tearDown(self):
        shutil.rmtree(self.tmp, ignore_errors=True)

    def _build_env(self, extra=None, with_tool_stubs=None):
        env = os.environ.copy()
        for key in (
            "BASE_REF",
            "BENCHTIME",
            "TLA_JAR",
            "TLA2TOOLS_JAR",
            "TLA2TOOLS",
            "SKIP_MUTANTS",
            "AGY_TRACE_OUT",
            "PERSONA_PERMCONFIRM_TRACE_OUT",
        ):
            env.pop(key, None)
        env.update(
            {
                "GIT_CONFIG_NOSYSTEM": "1",
                "GIT_CONFIG_GLOBAL": os.devnull,
                "GIT_AUTHOR_NAME": "Test",
                "GIT_AUTHOR_EMAIL": "test@example.com",
                "GIT_COMMITTER_NAME": "Test",
                "GIT_COMMITTER_EMAIL": "test@example.com",
                "GIT_TERMINAL_PROMPT": "0",
                "LC_ALL": "C",
            }
        )
        if with_tool_stubs:
            bin_dir, jar = with_tool_stubs
            env["PATH"] = str(bin_dir) + os.pathsep + env.get("PATH", "")
            env["TLA_JAR"] = str(jar)
        if extra:
            env.update(extra)
        return env

    def _write(self, rel, content):
        path = self.repo / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8")
        return path

    def _git(self, *args):
        return subprocess.run(
            ["git", *args],
            cwd=self.repo,
            env=self.env,
            check=True,
            capture_output=True,
            text=True,
        )

    def _init_repo(self):
        self.repo.mkdir(parents=True)
        self._git("init", "-q")
        self._git("config", "user.name", "Test")
        self._git("config", "user.email", "test@example.com")
        self._git("config", "commit.gpgsign", "false")
        for rel, content in DEFAULT_FILES.items():
            self._write(rel, content)
        runner_dest = self._write(
            "scripts/ci/verify_dual_track.sh", RUNNER.read_text(encoding="utf-8"))
        runner_dest.chmod(0o755)
        self._git("add", "-A")
        self._git("commit", "-q", "-m", "base")

    def _make_tool_stubs(self):
        bin_dir = self.tmp / "bin"
        bin_dir.mkdir(exist_ok=True)
        for name, body in (("go", GO_STUB), ("java", JAVA_STUB)):
            tool = bin_dir / name
            tool.write_text(body, encoding="utf-8")
            tool.chmod(0o755)
        jar = self.tmp / "tla2tools.jar"
        jar.write_text("stub jar\n", encoding="utf-8")
        return bin_dir, jar

    def _run(self, *args, env_extra=None, tool_stubs=None):
        env = self._build_env(env_extra, tool_stubs)
        return subprocess.run(
            ["/bin/bash", str(self.repo / "scripts/ci/verify_dual_track.sh"), *args],
            cwd=self.repo,
            env=env,
            capture_output=True,
            text=True,
            timeout=120,
        )

    def _set_mm_state(self, staged_content, worktree_content):
        path = self.repo / "tracked.txt"
        path.write_text(staged_content, encoding="utf-8")
        self._git("add", "tracked.txt")
        path.write_text(worktree_content, encoding="utf-8")
        self.assertEqual("MM tracked.txt\n", self._git("status", "--porcelain=v1").stdout)

    @staticmethod
    def _output(result):
        return result.stdout + result.stderr

    def _working_tree_digest(self, result):
        out = self._output(result)
        match = TARGET_IDENTITY.search(out)
        self.assertIsNotNone(match, out)
        return match.group(2)

    def _assert_exact_pr_head_refused(self, result):
        out = self._output(result)
        self.assertEqual(1, result.returncode, out)
        self.assertIn("refusing target=exact-pr-head", out)
        self.assertIn("exact-PR-HEAD verification cannot certify a dirty tree", out)
        self.assertIn("--target working-tree", out)
        self.assertNotIn("--- lane:", out)
        self.assertNotIn("RESULT: PASS", out)

    def test_exact_pr_head_rejects_unstaged_change(self):
        self._init_repo()
        (self.repo / "tracked.txt").write_text("changed\n", encoding="utf-8")
        self._assert_exact_pr_head_refused(self._run("--docs"))

    def test_exact_pr_head_rejects_staged_change(self):
        self._init_repo()
        (self.repo / "tracked.txt").write_text("staged\n", encoding="utf-8")
        self._git("add", "tracked.txt")
        self._assert_exact_pr_head_refused(self._run("--docs"))

    def test_exact_pr_head_rejects_untracked_file(self):
        self._init_repo()
        (self.repo / "untracked.txt").write_text("untracked\n", encoding="utf-8")
        result = self._run("--docs")
        self._assert_exact_pr_head_refused(result)
        self.assertIn("?? untracked.txt", self._output(result))

    def test_exact_pr_head_rejects_nested_untracked_file(self):
        self._init_repo()
        nested = self.repo / "nested" / "deep" / "notes.txt"
        nested.parent.mkdir(parents=True)
        nested.write_text("nested\n", encoding="utf-8")
        result = self._run("--docs")
        self._assert_exact_pr_head_refused(result)
        self.assertIn("nested/deep/notes.txt", self._output(result))

    def test_working_tree_records_target_and_deterministic_digest(self):
        self._init_repo()
        (self.repo / "tracked.txt").write_text("dirty\n", encoding="utf-8")
        (self.repo / "untracked.txt").write_text("untracked\n", encoding="utf-8")

        first = self._run("--target", "working-tree", "--docs")
        first_out = self._output(first)
        self.assertEqual(0, first.returncode, first_out)
        match = TARGET_IDENTITY.search(first_out)
        self.assertIsNotNone(match, first_out)
        head, digest = match.group(1), match.group(2)
        self.assertNotIn("target=exact-pr-head", first_out)
        self.assertIn(
            f"SUMMARY lane=docs target=working-tree sha={head} tree={digest} status=PASS",
            first_out,
        )
        self.assertIn(
            f"SUMMARY lane=tree-integrity target=working-tree sha={head} tree={digest} status=PASS",
            first_out,
        )
        self.assertIn(
            f"RESULT: PASS (1 lane(s), target=working-tree sha={head} tree={digest})",
            first_out,
        )

        second = self._run("--target=working-tree", "--docs")
        second_out = self._output(second)
        self.assertEqual(0, second.returncode, second_out)
        second_match = TARGET_IDENTITY.search(second_out)
        self.assertIsNotNone(second_match, second_out)
        self.assertEqual(digest, second_match.group(2), "identical dirty trees must yield the same digest")

        (self.repo / "tracked.txt").write_text("dirty again\n", encoding="utf-8")
        third = self._run("--target", "working-tree", "--docs")
        third_out = self._output(third)
        self.assertEqual(0, third.returncode, third_out)
        third_match = TARGET_IDENTITY.search(third_out)
        self.assertIsNotNone(third_match, third_out)
        self.assertNotEqual(digest, third_match.group(2), "editing an already-dirty file must change the digest")

    def test_working_tree_detects_mid_run_edit_to_already_dirty_file(self):
        self._init_repo()
        (self.repo / "tracked.txt").write_text("dirty\n", encoding="utf-8")
        self._write("scripts/test/test_doc_paths.py", MUTATING_DOC_STUB)
        self._git("add", "scripts/test/test_doc_paths.py")
        self._git("commit", "-q", "-m", "mutating doc stub")
        before_status = self._git("status", "--porcelain=v1").stdout
        self.assertEqual(" M tracked.txt\n", before_status)

        result = self._run("--target", "working-tree", "--docs")
        out = self._output(result)
        self.assertEqual(1, result.returncode, out)
        match = TARGET_IDENTITY.search(out)
        self.assertIsNotNone(match, out)
        head, digest = match.group(1), match.group(2)
        self.assertIn(
            f"SUMMARY lane=docs target=working-tree sha={head} tree={digest} status=PASS",
            out,
        )
        self.assertIn(
            f"SUMMARY lane=tree-integrity target=working-tree sha={head} tree={digest} status=FAIL",
            out,
        )
        self.assertIn("working tree changed during verification", out)
        self.assertIn("RESULT: FAIL (target=working-tree", out)
        self.assertEqual(before_status, self._git("status", "--porcelain=v1").stdout)

    def test_working_tree_hashes_space_and_symlink_untracked_paths(self):
        self._init_repo()
        spaced = self.repo / "with space.txt"
        spaced.write_text("space one\n", encoding="utf-8")
        link = self.repo / "link with space"
        os.symlink("tracked.txt", link)

        first = self._run("--target", "working-tree", "--docs")
        first_out = self._output(first)
        self.assertEqual(0, first.returncode, first_out)
        digest_one = self._working_tree_digest(first)

        spaced.write_text("space two\n", encoding="utf-8")
        second = self._run("--target", "working-tree", "--docs")
        second_out = self._output(second)
        self.assertEqual(0, second.returncode, second_out)
        digest_two = self._working_tree_digest(second)
        self.assertNotEqual(digest_one, digest_two, "editing a spaced untracked file must change the digest")

        link.unlink()
        os.symlink("with space.txt", link)
        third = self._run("--target", "working-tree", "--docs")
        third_out = self._output(third)
        self.assertEqual(0, third.returncode, third_out)
        digest_three = self._working_tree_digest(third)
        self.assertNotEqual(digest_two, digest_three, "retargeting an untracked symlink must change the digest")

    def test_working_tree_detects_mid_run_edit_to_untracked_non_ascii_file(self):
        self._init_repo()
        name = "café.txt"
        (self.repo / name).write_text("before\n", encoding="utf-8")
        self._write("scripts/test/test_doc_paths.py", MUTATING_UNTRACKED_NON_ASCII_STUB)
        self._git("add", "scripts/test/test_doc_paths.py")
        self._git("commit", "-q", "-m", "mutating non-ascii untracked stub")
        before_status = self._git(
            "-c", "core.quotePath=false", "status", "--porcelain=v1", "-z", "--untracked-files=all"
        ).stdout
        self.assertIn(name, before_status)

        result = self._run("--target", "working-tree", "--docs")
        out = self._output(result)
        self.assertEqual(1, result.returncode, out)
        match = TARGET_IDENTITY.search(out)
        self.assertIsNotNone(match, out)
        head, digest = match.group(1), match.group(2)
        self.assertIn(
            f"SUMMARY lane=tree-integrity target=working-tree sha={head} tree={digest} status=FAIL",
            out,
        )
        self.assertIn("working tree changed during verification", out)
        self.assertIn(name, out)

    def test_working_tree_digest_includes_staged_blob_and_worktree_diff(self):
        self._init_repo()
        self._set_mm_state("staged-one\n", "worktree\n")
        first = self._run("--target", "working-tree", "--docs")
        first_out = self._output(first)
        self.assertEqual(0, first.returncode, first_out)
        digest_one = self._working_tree_digest(first)

        self._set_mm_state("staged-two\n", "worktree\n")
        self.assertEqual("worktree\n", (self.repo / "tracked.txt").read_text(encoding="utf-8"))
        second = self._run("--target", "working-tree", "--docs")
        second_out = self._output(second)
        self.assertEqual(0, second.returncode, second_out)
        digest_two = self._working_tree_digest(second)
        self.assertNotEqual(digest_one, digest_two, "distinct MM index blobs must not collide in the digest")

    def test_working_tree_detects_mid_run_staged_blob_change_with_same_worktree(self):
        self._init_repo()
        self._write("scripts/test/test_doc_paths.py", STAGE_MUTATING_DOC_STUB)
        self._git("add", "scripts/test/test_doc_paths.py")
        self._git("commit", "-q", "-m", "staging-mutating doc stub")
        self._set_mm_state("staged-before\n", "worktree\n")
        before_status = self._git("status", "--porcelain=v1").stdout
        self.assertEqual("MM tracked.txt\n", before_status)

        result = self._run("--target", "working-tree", "--docs")
        out = self._output(result)
        self.assertEqual(1, result.returncode, out)
        self.assertIn("SUMMARY lane=tree-integrity target=working-tree", out)
        self.assertIn("status=FAIL", out)
        self.assertIn("working tree changed during verification", out)
        self.assertEqual(before_status, self._git("status", "--porcelain=v1").stdout)
        self.assertEqual("worktree\n", (self.repo / "tracked.txt").read_text(encoding="utf-8"))
        self.assertEqual("staged-after\n", self._git("show", ":tracked.txt").stdout)

    def test_changed_fails_closed_when_base_ref_is_unavailable(self):
        self._init_repo()
        cases = (
            ("default origin/main", {}),
            ("explicit missing ref", {"BASE_REF": "no-such-base-ref"}),
        )
        for label, extra in cases:
            with self.subTest(case=label):
                result = self._run("--changed", env_extra=extra)
                out = self._output(result)
                self.assertEqual(1, result.returncode, out)
                self.assertIn("cannot resolve BASE_REF", out)
                self.assertIn("BASE_REF=<ref>", out)
                self.assertNotIn("--- lane:", out)
                self.assertNotIn("RESULT: PASS", out)

    def test_changed_dirty_working_tree_fails_with_unavailable_base_ref(self):
        self._init_repo()
        (self.repo / "tracked.txt").write_text("dirty\n", encoding="utf-8")
        result = self._run("--target", "working-tree", "--changed")
        out = self._output(result)
        self.assertEqual(1, result.returncode, out)
        self.assertIn("cannot resolve BASE_REF", out)
        self.assertIn("BASE_REF=<ref>", out)
        self.assertNotIn("--- lane:", out)
        self.assertNotIn("RESULT: PASS", out)

    def test_changed_selects_formal_existing_for_all_upgrade_workflow_triggers(self):
        self._init_repo()
        base = self._git("rev-parse", "HEAD").stdout.strip()
        tool_stubs = self._make_tool_stubs()
        trigger_paths = (
            "server/internal/upgrade/cutover_trace_drill_test.go",
            "server/internal/update/state.go",
            "server/internal/hub/selfupdate_linux.go",
            "server/internal/hubcli/apply.go",
            "server/internal/managerupdate/manager.go",
            "server/go.mod",
            "server/go.sum",
            "scripts/ci/upgrade_formal.sh",
            ".github/workflows/upgrade-formal.yml",
        )
        for rel in trigger_paths:
            with self.subTest(path=rel):
                try:
                    path = self.repo / rel
                    path.parent.mkdir(parents=True, exist_ok=True)
                    content = "stub change\n"
                    if rel.endswith(".sh"):
                        content = "#!/usr/bin/env bash\necho stub-change\nexit 0\n"
                    path.write_text(content, encoding="utf-8")
                    self._git("add", "-A")
                    self._git("commit", "-q", "-m", f"change {rel}")
                    result = self._run(
                        "--changed",
                        env_extra={"BASE_REF": "HEAD~1"},
                        tool_stubs=tool_stubs,
                    )
                    out = self._output(result)
                    self.assertEqual(0, result.returncode, out)
                    self.assertIn("verify_dual_track: lanes=formal-existing\n", out)
                    self.assertIn("SUMMARY lane=formal-existing target=exact-pr-head", out)
                    self.assertNotIn("lane: formal-permconfirm", out)
                finally:
                    self._git("reset", "--hard", base)
                    self._git("clean", "-fdq")

    def test_changed_selects_formal_permconfirm_for_spec_and_permconfirm_paths(self):
        self._init_repo()
        base = self._git("rev-parse", "HEAD").stdout.strip()
        tool_stubs = self._make_tool_stubs()

        spec_path = "spec/formal/permconfirm/PermConfirmU1.tla"
        (self.repo / spec_path).parent.mkdir(parents=True, exist_ok=True)
        (self.repo / spec_path).write_text("---- MODULE PermConfirmU1 ----\n", encoding="utf-8")
        self._git("add", "-A")
        self._git("commit", "-q", "-m", "change permconfirm spec")
        result = self._run("--changed", env_extra={"BASE_REF": "HEAD~1"}, tool_stubs=tool_stubs)
        out = self._output(result)
        self.assertEqual(0, result.returncode, out)
        self.assertIn("verify_dual_track: lanes=formal-permconfirm\n", out)
        self.assertIn("SUMMARY lane=formal-permconfirm target=exact-pr-head", out)
        self.assertNotIn("lane: formal-existing", out)

        self._git("reset", "--hard", base)
        self._git("clean", "-fdq")

        source_path = "server/internal/assistant/task/permconfirm/policy.go"
        (self.repo / source_path).parent.mkdir(parents=True, exist_ok=True)
        (self.repo / source_path).write_text("package permconfirm\n", encoding="utf-8")
        self._git("add", "-A")
        self._git("commit", "-q", "-m", "change permconfirm source")
        result = self._run("--changed", env_extra={"BASE_REF": "HEAD~1"}, tool_stubs=tool_stubs)
        out = self._output(result)
        self.assertEqual(0, result.returncode, out)
        self.assertIn("verify_dual_track: lanes=go-rapid go-bench formal-permconfirm\n", out)
        for lane in ("go-rapid", "go-bench", "formal-permconfirm"):
            self.assertRegex(
                out,
                rf"SUMMARY lane={re.escape(lane)} target=exact-pr-head sha=[0-9a-f]{{40,64}} status=PASS",
            )

    def test_changed_selects_docs_for_non_ascii_paths(self):
        self._init_repo()
        base = self._git("rev-parse", "HEAD").stdout.strip()
        committed_rel = "docs/café.md"
        committed_path = self.repo / committed_rel
        committed_path.parent.mkdir(parents=True, exist_ok=True)
        committed_path.write_text("# Café\n", encoding="utf-8")
        self._git("add", "-A")
        self._git("commit", "-q", "-m", "docs non-ascii")
        result = self._run("--changed", env_extra={"BASE_REF": "HEAD~1"})
        out = self._output(result)
        self.assertEqual(0, result.returncode, out)
        self.assertIn("verify_dual_track: lanes=docs\n", out)

        self._git("reset", "--hard", base)
        self._git("clean", "-fdq")
        untracked_rel = "docs/résumé.md"
        untracked_path = self.repo / untracked_rel
        untracked_path.parent.mkdir(parents=True, exist_ok=True)
        untracked_path.write_text("# Résumé\n", encoding="utf-8")
        result = self._run(
            "--target", "working-tree", "--changed", env_extra={"BASE_REF": "HEAD"})
        out = self._output(result)
        self.assertEqual(0, result.returncode, out)
        self.assertIn("verify_dual_track: lanes=docs\n", out)

    def test_invalid_target_exits_2(self):
        self._init_repo()
        cases = (
            ("--target", "bogus", "--docs"),
            ("--target=invalid", "--docs"),
            ("--target",),
        )
        for args in cases:
            with self.subTest(args=args):
                result = self._run(*args)
                out = self._output(result)
                self.assertEqual(2, result.returncode, out)
                self.assertIn("--target", out)
                self.assertNotIn("RESULT:", out)

    def test_help_documents_targets_and_formal_lanes(self):
        self._init_repo()
        result = self._run("--help")
        out = self._output(result)
        self.assertEqual(0, result.returncode, out)
        for token in (
            "--target",
            "exact-pr-head",
            "working-tree",
            "--formal-permconfirm",
            "--formal-existing",
            "BASE_REF",
        ):
            self.assertIn(token, out)


if __name__ == "__main__":
    unittest.main()

import importlib.util
import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

SCRIPT = Path(__file__).resolve().parent / "deployed_commits.py"
GIT = shutil.which("git")
sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "test"))
import fake_exe  # noqa: E402


def load_module():
    spec = importlib.util.spec_from_file_location("deployed_commits", SCRIPT)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class DeployedCommitsTest(unittest.TestCase):
    """deployed_commits.py against a throwaway repository: a local branch that merged a PR's branch before upstream did,
    and a fake GitHub CLI for the open PRs (#4867)."""

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="persona-deployed-commits-")
        self.addCleanup(self.temp.cleanup)
        self.base = Path(self.temp.name)
        self.repo = self.base / "repo"
        self.bin = self.base / "bin"
        self.bin.mkdir()
        home = self.base / "home"
        home.mkdir()
        self.env = {"GIT_CONFIG_NOSYSTEM": "1", "HOME": str(home),
                    "PATH": f"{self.bin}:{Path(GIT).parent}:/usr/bin:/bin"}
        self.git("init", "-q", "--initial-branch=main", str(self.repo), cwd=self.base)
        self.git("config", "user.name", "Fixture")
        self.git("config", "user.email", "fixture@example.com")
        self.git("remote", "add", "origin", "https://github.com/Owner/Repo.git")
        self.old = self.commit("fix: written for the previous tracker (#31)", "2026-11-06T12:00:00+08:00")
        self.commit("feat: the first (#1)")
        self.git("checkout", "-q", "-b", "feature")
        self.head = self.commit("feat: the open PR's work")
        self.git("checkout", "-q", "-b", "other", "main")
        self.other = self.commit("feat: another PR, not deployed")
        self.git("checkout", "-q", "-b", "local", "main")
        self.commit("fix: a local fix")
        self.git("merge", "-q", "--no-ff", "-m", "Merge branch 'feature' into local", "feature")
        self.deployed = self.git("rev-parse", "HEAD")
        # A fetched origin/main baseline, as the deploy machine has before the generator runs.
        self.git("update-ref", "refs/remotes/origin/main", "main")

    def git(self, *args, cwd=None):
        run = subprocess.run([GIT, *args], cwd=cwd or self.repo, env=self.env, capture_output=True, text=True, check=True)
        return run.stdout.strip()

    def commit(self, subject, date=None):
        env = dict(self.env, GIT_AUTHOR_DATE=date, GIT_COMMITTER_DATE=date) if date else self.env
        subprocess.run([GIT, "commit", "-q", "--allow-empty", "-m", subject], cwd=self.repo, env=env, check=True)
        return self.git("rev-parse", "HEAD")

    def run_script(self, *args):
        return subprocess.run([sys.executable, "-I", str(SCRIPT), *args], cwd=self.repo, env=self.env,
                              capture_output=True, text=True)

    def fake_gh(self, prs):
        gh = self.bin / "gh"
        gh.write_text("#!/bin/sh\necho \"$@\" >> \"$(dirname \"$0\")/calls\"\ncat <<'EOF'\n" + json.dumps(prs) + "\nEOF\n")
        gh.chmod(0o755)

    def wrap_git(self):
        log_path = self.base / "git-calls.jsonl"
        fake_exe.write(
            self.bin / "git",
            fake_exe.PYTHON
            + "import json, os, subprocess, sys\n"
            + f"with open({str(log_path)!r}, 'a', encoding='utf-8') as f:\n"
            + "    f.write(json.dumps({'args': sys.argv[1:], 'no_lazy': os.environ.get('GIT_NO_LAZY_FETCH')}) + '\\n')\n"
            + f"sys.exit(subprocess.call([{GIT!r}, *sys.argv[1:]]))\n",
        )
        return log_path

    def read_git_calls(self, log_path):
        return [json.loads(line) for line in log_path.read_text(encoding="utf-8").splitlines()]

    def test_local_branch_with_named_prs(self):
        out = self.base / "deployed-commits.txt"
        run = self.run_script("--out", str(out), "--no-open-prs", "--pr", f"31={self.head}", "--pr", f"#32={self.other}")
        self.assertEqual(run.returncode, 0, run.stderr)
        lines = out.read_text().splitlines()
        self.assertEqual(lines[:2], ["# persona deployed commits v1", "# repo: owner/repo"])
        self.assertIn(f"# base: {self.git('rev-parse', 'main')}", lines)
        self.assertEqual(lines[3], f"# pr: 31 {self.head}")
        self.assertNotIn(f"# pr: 32 {self.other}", lines)  # not in the deployed commit
        self.assertEqual(lines[4], f"{self.deployed} Merge branch 'feature' into local")
        self.assertIn(f"{self.head} feat: the open PR's work", lines)
        self.assertIn("PRs by head: #31", run.stdout)
        self.assertFalse((self.bin / "calls").exists())

    def test_commits_of_the_previous_tracker_are_left_out(self):
        # Its "(#31)" is the previous tracker's number: listed, the hub would take it for this repository's PR #31.
        out = self.base / "deployed-commits.txt"
        run = self.run_script("--out", str(out), "--no-open-prs")
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertNotIn(self.old, out.read_text())
        run = self.run_script("--out", str(out), "--no-open-prs", "--since", "")
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertIn(f"{self.old} fix: written for the previous tracker (#31)", out.read_text().splitlines())

    def test_open_prs_from_github_cli(self):
        self.fake_gh([{"number": 41, "headRefOid": self.head}, {"number": 42, "headRefOid": self.other},
                      {"number": 43, "headRefOid": "f" * 40}])
        run = self.run_script("--out", str(self.base), "--max", "1")
        self.assertEqual(run.returncode, 0, run.stderr)
        lines = (self.base / "deployed-commits.txt").read_text().splitlines()
        self.assertEqual([x for x in lines if x.startswith("# pr:")], [f"# pr: 41 {self.head}"])
        self.assertTrue(lines[2].startswith("# base: "))
        # One commit of history asked for: the PR's head is listed after it, so the hub can check the PR line; the
        # merge-base anchor is appended too when it lies outside the one-commit window.
        self.assertEqual(lines[4:6], [f"{self.deployed} Merge branch 'feature' into local", f"{self.head} (head of PR 41)"])
        self.assertTrue(lines[6].endswith("(upstream base)"))
        self.assertIn("pr list -R owner/repo --state open", (self.bin / "calls").read_text())

    def test_base_line_names_the_upstream_baseline(self):
        # The resolved --base (default origin/main) is recorded as a full sha so the hub can prove a merged PR is in a
        # local integration build without comparing the unpushed integration commit.
        self.git("checkout", "-q", "main")
        base = self.git("rev-parse", "HEAD")
        out = self.base / "base.txt"
        run = self.run_script("--out", str(out), "--no-open-prs")
        self.assertEqual(run.returncode, 0, run.stderr)
        lines = out.read_text().splitlines()
        self.assertEqual(lines[:3], ["# persona deployed commits v1", "# repo: owner/repo", f"# base: {base}"])

    def test_missing_base_is_omitted(self):
        out = self.base / "nobase.txt"
        run = self.run_script("--out", str(out), "--no-open-prs", "--base", "does-not-exist")
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertNotIn("# base:", out.read_text())

    def test_base_is_the_merge_base_not_a_drifted_ref_tip(self):
        # The upstream ref can advance after the batch froze its integration. Its tip is then not in the deployed build,
        # so anchoring "# base:" at the tip would fail the hub's base-must-be-listed proof; the merge-base is listed.
        self.git("checkout", "-q", "main")
        frozen_main = self.git("rev-parse", "HEAD")
        advanced = self.commit("feat: upstream moved after the integration froze")
        self.git("update-ref", "refs/remotes/origin/main", advanced)
        out = self.base / "merge-base.txt"
        run = self.run_script("--out", str(out), "--no-open-prs", "--commit", self.deployed)
        self.assertEqual(run.returncode, 0, run.stderr)
        lines = out.read_text().splitlines()
        self.assertIn(f"# base: {frozen_main}", lines)
        self.assertNotIn(f"# base: {advanced}", lines)
        self.assertTrue(any(line.startswith(f"{frozen_main} ") for line in lines),
                        "the merge-base anchor must itself be a listed commit")

    def test_pr_branch_that_merged_the_base_since(self):
        # After the local build took the PR's branch, main moved on and the PR branch merged it: its head is not in the
        # build, but every commit of its own is. Another PR got a commit of its own since: not deployed as it is.
        self.git("checkout", "-q", "main")
        self.commit("feat: main moved on (#2)")
        self.git("checkout", "-q", "feature")
        self.git("merge", "-q", "--no-ff", "-m", "Merge main into feature", "main")
        merged_head = self.git("rev-parse", "HEAD")
        self.git("checkout", "-q", "-b", "grown", self.head)
        grown = self.commit("feat: more work after the build")
        self.git("checkout", "-q", "local")
        out = self.base / "deployed-commits.txt"
        run = self.run_script("--out", str(out), "--no-open-prs", "--base", "main", "--pr", f"51={merged_head}", "--pr", f"52={grown}")
        self.assertEqual(run.returncode, 0, run.stderr)
        prs = [x for x in out.read_text().splitlines() if x.startswith("# pr:")]
        self.assertEqual(prs, [f"# pr: 51 {self.head}"])
        # Without a base to tell its own commits, only a head the build contains counts.
        run = self.run_script("--out", str(out), "--no-open-prs", "--base", "nowhere", "--pr", f"51={merged_head}")
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual([x for x in out.read_text().splitlines() if x.startswith("# pr:")], [])

    def test_github_cli_signed_out_and_no_repo(self):
        gh = self.bin / "gh"
        gh.write_text("#!/bin/sh\necho 'To get started with GitHub CLI, please run:  gh auth login' >&2\nexit 4\n")
        gh.chmod(0o755)
        run = self.run_script("--out", str(self.base / "f.txt"))
        self.assertEqual(run.returncode, 0, run.stderr)  # gh cannot answer: no PR lines, the history still written
        self.assertIn("PRs by head: none", run.stdout)
        self.assertIn("gh auth login", run.stderr)
        self.git("remote", "set-url", "origin", "https://example.com/somewhere.git")
        run = self.run_script("--out", str(self.base / "g.txt"))
        self.assertNotEqual(run.returncode, 0)
        self.assertIn("--repo", run.stderr)
        self.assertFalse(os.path.exists(self.base / "g.txt"))

    def test_since_supports_utc_z_defaults_naive_to_utc_and_rejects_bad_values(self):
        self.git("checkout", "-q", "-b", "utc-boundary", "main")
        early_utc = self.commit("feat: early UTC commit", "2026-11-08T02:00:00+00:00")
        later_utc = self.commit("feat: later UTC commit", "2026-11-08T12:00:00+00:00")
        self.assertTrue(later_utc)
        out = self.base / "since.txt"
        west_env = dict(self.env, TZ="UTC+8")  # POSIX TZ: 8 hours west of UTC (UTC-08:00)
        for flag in ("2026-11-08T00:00:00Z", "2026-11-08T00:00:00", "2026-11-08"):
            run = subprocess.run(
                [sys.executable, "-I", str(SCRIPT), "--out", str(out), "--no-open-prs", "--since", flag],
                cwd=self.repo, env=west_env, capture_output=True, text=True,
            )
            self.assertEqual(run.returncode, 0, run.stderr)
            self.assertIn(f"{early_utc} feat: early UTC commit", out.read_text().splitlines())

        bad = self.run_script("--out", str(self.base / "bad-since.txt"), "--no-open-prs", "--since", "not-a-date")
        self.assertNotEqual(bad.returncode, 0)
        self.assertIn("--since", bad.stderr)
        self.assertNotIn("Traceback", bad.stderr)

    def test_remote_url_anchoring_and_dot_repo_rejection(self):
        out = self.base / "remote.txt"
        for valid_url in ("ssh://github.com:22/Owner/Repo.git", "github.com:Owner/Repo.git"):
            self.git("remote", "set-url", "origin", valid_url)
            run = self.run_script("--out", str(out), "--no-open-prs")
            self.assertEqual(run.returncode, 0, run.stderr)
            self.assertIn("# repo: owner/repo", out.read_text().splitlines())

        for bad_url in (
            "https://notgithub.com/Owner/Repo.git",
            "https://mirror.example.com/github.com/Owner/Repo.git",
            "git@notgithub.example.com:Owner/Repo.git",
        ):
            self.git("remote", "set-url", "origin", bad_url)
            bad = self.run_script("--out", str(self.base / "bad-remote.txt"), "--no-open-prs")
            self.assertNotEqual(bad.returncode, 0, bad_url)
            self.assertIn("--repo", bad.stderr)

        for bad_repo in ("./..", "../repo", "owner/.."):
            bad = self.run_script("--out", str(self.base / "bad-repo.txt"), "--no-open-prs", "--repo", bad_repo)
            self.assertNotEqual(bad.returncode, 0, bad_repo)

    def test_pr_argument_rejects_bad_numbers_and_malformed_explicit_shas(self):
        self.fake_gh({"headRefOid": self.head})
        for bad_pr in ("0", "##31", "²", "31=", "31=not-a-sha", "#31=1234"):
            bad = self.run_script("--out", str(self.base / "bad-pr.txt"), "--no-open-prs", "--pr", bad_pr)
            self.assertNotEqual(bad.returncode, 0, bad_pr)
            self.assertIn("--pr", bad.stderr)
        self.assertFalse((self.bin / "calls").exists())

    def test_missing_open_prs_skip_cat_file_and_pass_no_lazy_fetch(self):
        # Simulate a partial clone with dozens of missing open-PR heads: none may invoke git cat-file
        # (neither per-PR -e nor --batch-check), and every local git subprocess must set GIT_NO_LAZY_FETCH=1.
        git_log = self.wrap_git()
        missing = [{"number": 100 + i, "headRefOid": f"{i:040x}"} for i in range(50)]
        self.fake_gh([{"number": 41, "headRefOid": self.head}, {"number": 42, "headRefOid": self.other}, *missing])
        out = self.base / "missing-open.txt"
        env = dict(self.env, GIT_NO_LAZY_FETCH="0")
        run = subprocess.run([sys.executable, "-I", str(SCRIPT), "--out", str(out)],
                             cwd=self.repo, env=env, capture_output=True, text=True)
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual([x for x in out.read_text().splitlines() if x.startswith("# pr:")], [f"# pr: 41 {self.head}"])
        calls = self.read_git_calls(git_log)
        self.assertTrue(calls)
        self.assertTrue(all(call["no_lazy"] == "1" for call in calls), calls)
        self.assertFalse(any("cat-file" in call["args"] for call in calls), calls)
        self.assertFalse(any(call["args"][:2] == ["merge-base", "--is-ancestor"] for call in calls), calls)

    def test_explicit_unreferenced_local_pr_uses_single_batch_check(self):
        # A PR commit not reachable from any ref (detached/deleted branch) is still detected when passed via --pr,
        # using one git cat-file --batch-check call rather than per-PR cat-file -e.
        main_sha = self.git("rev-parse", "main")
        self.git("checkout", "-q", "main")
        self.commit("feat: main moved on (#2)")
        advanced_main = self.git("rev-parse", "HEAD")
        self.git("checkout", "-q", "--detach", self.head)
        self.git("merge", "-q", "--no-ff", "-m", "Merge main into detached feature", advanced_main)
        detached_merged = self.git("rev-parse", "HEAD")
        self.git("checkout", "-q", "--detach", self.head)
        detached_grown = self.commit("feat: unreferenced extra commit")
        self.git("checkout", "-q", "local")
        self.assertNotIn(detached_merged, self.git("rev-list", "--all").splitlines())
        self.assertNotIn(detached_grown, self.git("rev-list", "--all").splitlines())
        self.assertNotEqual(main_sha, advanced_main)

        git_log = self.wrap_git()
        # Include many missing open PRs alongside explicit unreferenced --pr commits: only the explicit ones
        # may be sent to the single batch-check call.
        missing_open = [{"number": 200 + i, "headRefOid": f"{i + 1:040x}"} for i in range(20)]
        self.fake_gh(missing_open)
        missing_named = "e" * 40
        out = self.base / "detached.txt"
        run = self.run_script("--out", str(out), "--base", advanced_main,
                              "--pr", f"61={detached_merged}", "--pr", f"62={detached_grown}",
                              "--pr", f"63={missing_named}")
        self.assertEqual(run.returncode, 0, run.stderr)
        prs = [x for x in out.read_text().splitlines() if x.startswith("# pr:")]
        self.assertEqual(prs, [f"# pr: 61 {self.head}"])
        calls = self.read_git_calls(git_log)
        cat_file_calls = [call["args"] for call in calls if "cat-file" in call["args"]]
        self.assertEqual(len(cat_file_calls), 1, cat_file_calls)
        self.assertTrue(any(arg.startswith("--batch-check=") for arg in cat_file_calls[0]), cat_file_calls)
        self.assertTrue(all(call["no_lazy"] == "1" for call in calls), calls)

    def test_deployed_by_direct_signature_and_cached_sets(self):
        mod = load_module()
        cwd = os.getcwd()
        os.chdir(self.repo)
        try:
            # Backward-compatible 3-argument calls still work directly.
            self.assertEqual(mod.deployed_by(self.deployed, self.head, "main"), self.head)
            self.assertEqual(mod.deployed_by(self.deployed, self.other, "main"), "")
            self.assertEqual(mod.deployed_by(self.deployed, "f" * 40, "main"), "")

            # Precomputed ancestor and known-commit sets match exact results.
            ancestors = set(self.git("rev-list", self.deployed).splitlines())
            known = ancestors | set(self.git("rev-list", "--all").splitlines())
            self.assertEqual(mod.deployed_by(self.deployed, self.head, "main", ancestors, known), self.head)
            self.assertEqual(mod.deployed_by(self.deployed, self.other, "main", ancestors, known), "")
            self.assertEqual(mod.deployed_by(self.deployed, "f" * 40, "main", ancestors, known), "")
        finally:
            os.chdir(cwd)

    def test_explicit_pr_overrides_open_pr_and_invalid_pr_fails_before_gh(self):
        self.fake_gh([{"number": 71, "headRefOid": self.other}])
        out = self.base / "override.txt"
        run = self.run_script("--out", str(out), "--pr", f"71={self.head}")
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual([x for x in out.read_text().splitlines() if x.startswith("# pr:")], [f"# pr: 71 {self.head}"])

        (self.bin / "calls").unlink()
        bad = self.run_script("--out", str(self.base / "bad.txt"), "--pr", "71=not-a-sha")
        self.assertNotEqual(bad.returncode, 0)
        self.assertIn("--pr", bad.stderr)
        self.assertFalse((self.bin / "calls").exists())


if __name__ == "__main__":
    unittest.main()

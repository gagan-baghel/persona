#!/usr/bin/env python3
"""Tests for scripts/ci/merge_assistant_root.py: which PRs it counts and what it refuses (#22545)."""
import contextlib
from functools import partial
import io
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import merge_assistant_root as m  # noqa: E402

ROOT = Path(__file__).resolve().parents[2]

GAINED = ("    assistant_root_test.go:630: RULE assistant-root-files internal/assistant gained x.go (1061 source files, "
          "limit 1060: baseline 1057 + 3 allowances in the tree; 1060 at the merge base). WHY ...\nFAIL\n")
OVER = ("    assistant_root_test.go:630: RULE assistant-root-files internal/assistant has 1061 source files, above its "
        "limit 1060: baseline 1057 + 3 allowances in the tree; 1061 at the merge base. WHY ...\nFAIL\n")
NOTICE = "    assistant_root_test.go:627: notice: RULE assistant-root-src-lines internal/assistant has 5 source lines\n"
# A line count over a limit the PR's lists lowered: below the merge base's count, so the count did not rise.
LOWERED = ("    assistant_root_test.go:675: RULE assistant-root-test-lines internal/assistant has 629248 test lines, above "
           "its limit 629228: baseline 629228 + 0 allowances in the tree; 630234 at the merge base. WHY ...\n")
# What the base's ratchet says of the base alone when the base fails src_files by itself (1 over its limit).
BASE_OVER = ("    assistant_root_test.go:675: RULE assistant-root-files internal/assistant has 1061 source files, above its "
             "limit 1060: baseline 1057 + 3 allowances in the tree; 1061 at the merge base. WHY ...\n")

# The remedy a refusal for a limit the PR's lists lowered gives.
DROP = ("Drop the commit with the lowered baseline or removed allowance row, rebase onto the current main and "
        "lower again as the last commit (python3 scripts/ci/lower_baselines.py --only assistant-root)")


def base_fails(*lines):
    """alone() for verdict: the base's ratchet's output on the base by itself, failing with lines (passing without)."""
    return lambda: "".join(lines) + ("FAIL\n" if lines else "PASS\n")


class VerdictTests(unittest.TestCase):
    def unused(self):
        self.fail("the base was counted alone, though every failure names what the PR adds")

    def test_counts_only_root_files_and_the_ratchet(self):
        self.assertEqual(m.relevant(["server/internal/assistant/a.go", "server/internal/assistant/kb/a.go",
                                     "server/internal/archguard/testdata/assistant_root_pending.txt", "docs/a.md",
                                     "server/internal/assistant/testdata/x.go.txt"]),
                         ["server/internal/assistant/a.go", "server/internal/archguard/testdata/assistant_root_pending.txt"])

    def test_refuses_what_the_pr_adds(self):
        lines, _ = m.verdict(1, NOTICE + GAINED, self.unused)
        self.assertIn("gained x.go", lines[0])
        self.assertIn("#7891", lines[-1])
        lines, _ = m.verdict(1, "    RULE assistant-root-files testdata/assistant_root.txt raises src_files from 2 to 3\n",
                             self.unused)
        self.assertTrue(lines)

    def test_refuses_a_count_the_pr_raised(self):
        lines, _ = m.verdict(1, "    RULE assistant-root-src-lines internal/assistant has 409750 source lines, above its "
                                "limit 409702: baseline 409702 + 0 allowances in the tree; 409702 at the merge base. WHY ...\n",
                             self.unused)
        self.assertIn("409750 source lines", lines[0])
        # Below the merge base's count, and the base is over the same limit by itself: the base's failure.
        lines, note = m.verdict(1, "    RULE assistant-root-src-lines internal/assistant has 409750 source lines, above "
                                   "its limit 409702: baseline 409702 + 0 allowances in the tree; 409760 at the merge base. WHY ...\n",
                                base_fails("    RULE assistant-root-src-lines internal/assistant has 409760 source lines, "
                                           "above its limit 409702: baseline 409702 + 0 allowances in the tree; 409760 at "
                                           "the merge base. WHY ...\n"))
        self.assertEqual(lines, [])
        self.assertIn("left to its own fix", note)

    def test_leaves_the_bases_own_failure(self):
        # The base fails src_files by itself, and the merge fails it no further: left to its own fix, and passed.
        lines, note = m.verdict(1, NOTICE + OVER, base_fails(BASE_OVER))
        self.assertEqual(lines, [])
        self.assertIn("the base already fails the ratchet on its own counts and lists and this PR adds nothing", note)
        self.assertIn("left to its own fix:\n  assistant_root_test.go:630: RULE assistant-root-files", note)

    def test_refuses_a_failure_the_base_does_not_have(self):
        # The leak (#28023): a PR whose last commit lowered test_lines to an older main's count, merged once main had
        # grown the root without touching the lists. Every count is below the merge base's, but the base passes the
        # rule by itself: the merge fails it through the PR's lowered baseline, which is no longer the base's own red.
        lines, note = m.verdict(1, NOTICE + LOWERED, base_fails())
        self.assertEqual(note, "")
        self.assertIn("RULE assistant-root-test-lines internal/assistant has 629248 test lines", lines[0])
        self.assertIn("the base passes assistant-root-test-lines on its own counts and lists", lines[-1])
        self.assertIn("as a baseline lowered on an older main does once main has grown since, or an allowance row "
                      "removed while its name is still in the tree", lines[-1])
        self.assertIn(DROP, lines[-1])
        self.assertNotIn("#7891", "\n".join(lines))
        # A failure the base has on another rule does not make this one the base's.
        lines, note = m.verdict(1, NOTICE + LOWERED, base_fails(BASE_OVER))
        self.assertIn("assistant-root-test-lines", lines[0])
        self.assertEqual(note, "")

    def test_refuses_only_the_rule_the_base_passes(self):
        # The base fails src_files by itself (#28558, #28626 merged it 1 over); the PR adds nothing there but lowered
        # src_lines on an older main: refused for src_lines only, src_files still reported as the base's.
        src_lines = ("    assistant_root_test.go:675: RULE assistant-root-src-lines internal/assistant has 329182 source "
                     "lines, above its limit 328931: baseline 328931 + 0 allowances in the tree; 329182 at the merge "
                     "base. WHY ...\n")
        lines, note = m.verdict(1, OVER + src_lines, base_fails(BASE_OVER))
        self.assertEqual(len(lines), 2, lines)
        self.assertIn("RULE assistant-root-src-lines", lines[0])
        self.assertIn("the base passes assistant-root-src-lines on its own", lines[1])
        self.assertNotIn("assistant-root-files", "\n".join(lines))
        self.assertIn("the base already fails the ratchet on its own counts and lists; left to its own fix", note)
        self.assertIn("RULE assistant-root-files internal/assistant has 1061 source files", note)
        self.assertNotIn("src-lines", note)
        # And beside what the PR adds, the base's own failure is still reported as the base's.
        lines, note = m.verdict(1, OVER + GAINED.replace("assistant-root-files", "assistant-root-fields"),
                                base_fails(BASE_OVER))
        self.assertIn("gained x.go", lines[0])
        self.assertIn("#7891", lines[-1])
        self.assertIn("RULE assistant-root-files internal/assistant has 1061 source files", note)

    def test_refuses_a_lower_limit_on_a_rule_the_base_fails(self):
        # The base is 1 over src_files by itself; the PR's lists lowered the baseline on an older main, so the merge is
        # 4 over with no count above the merge base's: it makes the base's failure worse.
        lower = OVER.replace("limit 1060: baseline 1057", "limit 1057: baseline 1054")
        lines, note = m.verdict(1, lower, base_fails(BASE_OVER))
        self.assertIn("above its limit 1057", lines[0])
        self.assertIn("the base fails assistant-root-files on its own too, but only 1 over its limit, and the merge 4 "
                      "over it", lines[-1])
        self.assertIn(DROP, lines[-1])
        self.assertEqual(note, "")

    def test_could_not_compare_a_rule_line_without_its_limit(self):
        # A failure on a rule the base fails too is the base's only when the merge is no further over its limit: a RULE
        # line that does not say how far over it is (the ratchet's wording changed) is "could not check", never the
        # base's, whichever side's line it is.
        unworded = OVER.replace(", above its limit 1060", ", over the limit 1060")
        for merged, base in ((unworded, BASE_OVER), (OVER, unworded), (unworded, unworded)):
            with self.subTest(merged=merged, base=base), self.assertRaises(m.CheckError) as caught:
                m.verdict(1, merged, base_fails(base))
            self.assertIn("a RULE line on assistant-root-files, which the base fails by itself too, does not say how "
                          "far it is above its limit", str(caught.exception))
            self.assertIn("merge: assistant_root_test.go:630: RULE assistant-root-files", str(caught.exception))
        # A rule the base passes is refused whatever its wording.
        lines, _ = m.verdict(1, unworded, base_fails())
        self.assertIn("over the limit 1060", lines[0])
        self.assertIn("the base passes assistant-root-files on its own", lines[-1])

    def test_passes_and_refuses_an_unexplained_failure(self):
        self.assertEqual(m.verdict(0, NOTICE, self.unused)[0], [])
        self.assertIn("without a RULE line", m.verdict(1, "build failed\n", self.unused)[0][0])


class PathTests(unittest.TestCase):
    def test_archguard_code_is_its_go_files_outside_testdata(self):
        self.assertEqual(m.ratchet_code(["server/internal/archguard/assistant_root_test.go",
                                         "server/internal/archguard/main_test.go",
                                         "server/internal/archguard/domainrules/load.go",
                                         "server/internal/archguard/testdata/assistant_root.txt",
                                         "server/internal/archguard/testdata/scaffold/x.go",
                                         "server/internal/assistant/a.go"]),
                         ["server/internal/archguard/assistant_root_test.go", "server/internal/archguard/main_test.go",
                          "server/internal/archguard/domainrules/load.go"])

    def test_this_repository_counts_merges_with_the_bases_ratchet(self):
        # This script counts merges with the base's TestAssistantRootMerge, so the ratchet here must define its flag:
        # without it merge-pr.sh could not check a merge (counts_merges), and the merge's own copy never counts again.
        self.assertIn(m.DEFINES_MERGE_FLAG, (ROOT / m.SCRIPT).read_bytes())
        self.assertTrue(any(m.DEFINES_MERGE_FLAG in path.read_bytes() for path in (ROOT / m.ARCHGUARD).glob("*.go")),
                        "no archguard file defines -" + m.MERGE_FLAG)


class RepositoryTests(unittest.TestCase):
    """check() on a real repository with a fake ratchet runner; the base's ratchet here predates the merge test, so the
    merge's own copy counts it."""

    RATCHET = "package archguard\n"

    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.root = Path(self.dir.name)
        git = lambda *a: subprocess.run(["git", "-C", str(self.root), *a], check=True, capture_output=True)  # noqa: E731
        self.git = git
        git("init", "-q", "-b", "main")
        git("config", "user.email", "t@example.com")
        git("config", "user.name", "t")
        (self.root / "server/internal/archguard").mkdir(parents=True)
        (self.root / "server/internal/assistant").mkdir(parents=True)
        (self.root / "server/internal/archguard/testdata").mkdir()
        (self.root / m.RATCHET_FILES[0]).write_text(self.RATCHET, encoding="utf-8")
        (self.root / m.RATCHET_FILES[1]).write_text("src_files 1\n", encoding="utf-8")
        (self.root / m.RATCHET_FILES[2]).write_text("cutoff 9\n", encoding="utf-8")
        (self.root / "server/internal/assistant/a.go").write_text("package assistant\n", encoding="utf-8")
        git("add", "-A")
        git("commit", "-q", "-m", "base")
        self.base = self.sha("HEAD")

    def tearDown(self):
        self.dir.cleanup()

    def sha(self, rev):
        return subprocess.run(["git", "-C", str(self.root), "rev-parse", rev], check=True, capture_output=True,
                              encoding="utf-8").stdout.strip()

    def commit(self, path, text, *more):
        """The head of a PR on the base that writes path (and more's path, text pairs)."""
        self.git("checkout", "-q", "-B", "pr", self.base)
        for path, text in [(path, text)] + list(zip(more[::2], more[1::2])):
            (self.root / path).parent.mkdir(parents=True, exist_ok=True)
            (self.root / path).write_text(text, encoding="utf-8")
        self.git("add", "-A")
        self.git("commit", "-q", "-m", "pr")
        return self.sha("HEAD")

    def test_not_counted_without_a_root_file(self):
        head = self.commit("docs/a.md", "x\n")
        ran = []
        self.assertEqual(m.check(self.root, self.base, head, runner=lambda t, b: ran.append(t) or (0, ""),
                                 out=lambda s: None), [])
        self.assertEqual(ran, [])

    def test_runs_on_the_merge_and_refuses(self):
        head = self.commit("server/internal/assistant/x.go", "package assistant\n")
        seen, said = [], []

        def runner(tree, base):
            seen.append(((Path(tree) / "server/internal/assistant/x.go").is_file(), base))
            return 1, GAINED
        lines = m.check(self.root, self.base, head, runner=runner, trusted=lambda t, w: self.fail("no merge test"),
                        out=said.append)
        self.assertEqual(seen, [(True, self.base)])
        self.assertIn("gained x.go", lines[0])
        self.assertIn("cannot count a merge from outside yet", said[0])

    def test_counts_any_file_name(self):
        # git diff --name-only quotes non-ASCII names and splitting on whitespace breaks names with spaces: neither
        # would have been counted as a root file (#22545).
        for name in ("with space.go", "na\u00efve.go"):
            with self.subTest(name=name):
                head = self.commit("server/internal/assistant/" + name, "package assistant\n")
                self.assertIn("server/internal/assistant/" + name,
                              m.changed_paths(m.changed_ratchets.Repository(self.root), self.base, head))
                seen = []

                def runner(tree, base):
                    seen.append((Path(tree) / "server/internal/assistant" / name).is_file())
                    return 1, GAINED
                lines = m.check(self.root, self.base, head, runner=runner, out=lambda s: None)
                self.assertEqual(seen, [True])
                self.assertIn("gained x.go", lines[0])

    def test_main_says_when_it_could_not_check(self):
        err = io.StringIO()
        with contextlib.redirect_stderr(err):
            self.assertEqual(m.main(["--root", str(self.root), "--base", self.base, "--head", "no-such-head"]), 2)
        self.assertIn("rev-parse", err.getvalue())

    def test_runs_no_hook_of_the_pr(self):
        # With the repository's documented core.hooksPath (scripts/hooks), git would run the merge's hooks, the PR's:
        # a post-merge hook could leave an archguard file that fakes the ratchet's pass. None runs, fast-forward or not.
        mark = self.root / ".git" / "hook-ran"
        planted = "server/internal/archguard/zz_hook_test.go"
        hooks = ("post-merge", "pre-merge-commit", "commit-msg", "post-checkout")
        hook = "#!/bin/sh\necho ran >> '{0}'\necho 'package archguard' > {1}\n".format(mark, planted)
        self.commit("server/internal/assistant/x.go", "package assistant\n",
                    *[text for name in hooks for text in ("scripts/hooks/" + name, hook)])
        for name in hooks:
            os.chmod(self.root / "scripts/hooks" / name, 0o755)
        self.git("add", "-A")
        self.git("commit", "-q", "--amend", "--no-verify", "-m", "pr")
        head = self.sha("HEAD")
        self.git("checkout", "-q", "main")
        (self.root / "docs").mkdir(exist_ok=True)
        (self.root / "docs/later.md").write_text("x\n", encoding="utf-8")
        self.git("add", "-A")
        self.git("commit", "-q", "--no-verify", "-m", "later")
        self.git("config", "core.hooksPath", "scripts/hooks")
        for base in (self.base, self.sha("main")):
            with self.subTest(fast_forward=base == self.base):
                seen = []

                def run(tree, *_):
                    seen.append((Path(tree) / planted).exists())
                    return 1, MERGE_FAIL
                lines = m.check(self.root, base, head, runner=run, trusted=run, out=lambda s: None)
                self.assertEqual(seen, [False])
                self.assertFalse(mark.exists(), "a hook of the PR ran")
                self.assertIn("gained x.go", lines[0])

    def test_counts_the_base_alone_for_a_failure_that_names_nothing(self):
        # The merge fails a rule with no count above the merge base's: the base's own ratchet counts the base by itself,
        # in the tree checked out at the base, and the base passes, so the PR's lowered list is refused.
        head = self.commit(m.RATCHET_FILES[1], "src_files 0\n")
        seen = []

        def runner(tree, base):
            seen.append(((Path(tree) / m.RATCHET_FILES[1]).read_text(encoding="utf-8"), base))
            return (1, LOWERED + "FAIL\n") if len(seen) == 1 else (0, "ok\n")
        lines = m.check(self.root, self.base, head, runner=runner, trusted=lambda t, w: self.fail("no merge test"),
                        out=lambda s: None)
        self.assertEqual(seen, [("src_files 0\n", self.base), ("src_files 1\n", self.base)])
        self.assertIn("RULE assistant-root-test-lines", lines[0])
        self.assertIn(DROP, lines[-1])

    def test_the_base_runs_alone_in_its_worktree(self):
        # The merge's own ratchet ran in the worktree first: a file it left there would be compiled with the base's
        # ratchet on the base alone, so a worktree that is not the base's alone is "could not check".
        head = self.commit(m.RATCHET_FILES[1], "src_files 0\n")
        runs = []

        def runner(tree, base):
            runs.append(base)
            (Path(tree) / "server/internal/archguard/zz_left_test.go").write_text("package archguard\n", encoding="utf-8")
            return 1, LOWERED + "FAIL\n"
        with self.assertRaises(m.CheckError) as caught:
            m.check(self.root, self.base, head, runner=runner, trusted=lambda t, w: self.fail("no merge test"),
                    out=lambda s: None)
        self.assertEqual(runs, [self.base])
        self.assertIn("not the base's after the merge", str(caught.exception))
        self.assertIn("zz_left_test.go", str(caught.exception))

    def test_refuses_a_root_file_or_list_that_is_a_link(self):
        # Go compiles the file a symbolic link points to; Git holds only the link's target name, so the base's copy
        # would count one line for it, and a link could hide any growth.
        for path in ("server/internal/assistant/a.go", m.RATCHET_FILES[1]):
            with self.subTest(path=path):
                self.git("checkout", "-q", "-B", "pr", self.base)
                target = self.root / (path + ".txt")
                target.write_text((self.root / path).read_text(encoding="utf-8") + "// more\n" * 50, encoding="utf-8")
                (self.root / path).unlink()
                os.symlink(target.name, self.root / path)
                self.git("add", "-A")
                self.git("commit", "-q", "--no-verify", "-m", "pr")
                ran = []
                lines = m.check(self.root, self.base, self.sha("HEAD"), runner=lambda *a: ran.append(a) or (0, ""),
                                trusted=lambda *a: ran.append(a) or (0, MERGE_PASS), out=lambda s: None)
                self.assertEqual(ran, [])
                self.assertEqual(len(lines), 1)
                self.assertIn(path + " is not a regular file in the merge (a symbolic link, say)", lines[0])



# What TestAssistantRootMerge prints, with -v, when it refuses and when it passes.
MERGE_FAIL = "=== RUN   TestAssistantRootMerge\n" + GAINED.replace("\nFAIL\n", "\n") + \
    "--- FAIL: TestAssistantRootMerge (0.01s)\nFAIL\n"
MERGE_PASS = "=== RUN   TestAssistantRootMerge\n" + NOTICE + "--- PASS: TestAssistantRootMerge (0.01s)\nPASS\n"


def merge_fail(*lines):
    return "=== RUN   TestAssistantRootMerge\n" + "".join(lines) + "--- FAIL: TestAssistantRootMerge (0.01s)\nFAIL\n"


class TrustedCopyTests(RepositoryTests):
    """The base's ratchet counts the merge from outside (TestAssistantRootMerge): the PR's own ratchet code never runs,
    whatever it changes in archguard, and any file name counts."""

    RATCHET = 'package archguard\n\nvar assistantRootMerge = flag.String("assistant-root-merge", "", "")\n'

    def test_runs_on_the_merge_and_refuses(self):
        cheat = "package archguard\n\nfunc TestMain(m *testing.M) { os.Exit(0) }\n"
        head = self.commit("server/internal/assistant/x.go", "package assistant\n",
                           m.RATCHET_FILES[0], "package archguard // the PR's own\n",
                           "server/internal/archguard/main_test.go", cheat,
                           m.RATCHET_FILES[1], "src_files 2\n")
        seen, said = [], []

        def trusted(tree, work):
            tree, work = Path(tree), Path(work)
            seen.append({
                "code": (tree / m.RATCHET_FILES[0]).read_text(encoding="utf-8"),
                "planted": (tree / "server/internal/archguard/main_test.go").exists(),
                "base": sorted(p.name for p in (work / "base/internal/assistant").iterdir()),
                "merged": sorted(p.name for p in (work / "merged/internal/assistant").iterdir()),
                "lists": [(work / side / "internal/archguard/testdata/assistant_root.txt").read_text(encoding="utf-8")
                          for side in ("base", "merged")],
            })
            return 1, MERGE_FAIL
        lines = m.check(self.root, self.base, head, runner=lambda t, b: self.fail("the PR's own ratchet ran"),
                        trusted=trusted, out=said.append)
        self.assertEqual(seen, [{"code": self.RATCHET, "planted": False, "base": ["a.go"], "merged": ["a.go", "x.go"],
                                 "lists": ["src_files 1\n", "src_files 2\n"]}])
        self.assertIn("gained x.go", lines[0])
        self.assertIn("#7891", lines[-1])
        self.assertEqual(len(said), 1)
        self.assertIn("the PR changes archguard's code (" + m.RATCHET_FILES[0] +
                      ", server/internal/archguard/main_test.go); the base's copy of the ratchet counts this merge", said[0])

    def test_passes_a_merge_the_base_passes(self):
        head = self.commit("server/internal/assistant/a.go", "")
        said = []
        self.assertEqual(m.check(self.root, self.base, head, trusted=lambda t, w: (0, MERGE_PASS), out=said.append), [])
        self.assertEqual(said, ["merge assistant root: the merge keeps the root package within its limits"])

    def test_same_verdict_for_head_branch_and_sha(self):
        def trusted(_, work):
            added = Path(work) / "merged/internal/assistant/x.go"
            return (1, MERGE_FAIL) if added.is_file() else (0, MERGE_PASS)

        def run_gate(base, head):
            stdout, stderr = io.StringIO(), io.StringIO()
            with contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
                code = m.main(["--root", str(self.root), "--base", base, "--head", head])
            return code, stdout.getvalue(), stderr.getvalue()

        with mock.patch.object(m, "check", partial(m.check, trusted=trusted)):
            for name, code, message in (("x.go", 1, "gained x.go"),
                                        ("a.go", 0, "keeps the root package within its limits")):
                head = self.commit("server/internal/assistant/" + name, "package assistant // Updated.\n")
                by_sha = run_gate(self.base, head)
                self.assertEqual(code, by_sha[0], by_sha)
                self.assertIn(message, by_sha[1] + by_sha[2])
                for base_ref, head_ref in (("main", "HEAD"), ("HEAD^", "pr")):
                    with self.subTest(file=name, base=base_ref, head=head_ref):
                        self.assertEqual(by_sha, run_gate(base_ref, head_ref))

    def test_counts_the_base_alone_for_a_failure_that_names_nothing(self):
        # The base's TestAssistantRootMerge counts the base by itself (base/ and merged/ both the base's), in the same
        # worktree at the base: it passes, so the merge's failure is the PR's lowered list and is refused.
        head = self.commit(m.RATCHET_FILES[1], "src_files 0\n")
        seen, said = [], []

        def trusted(tree, work):
            tree, work = Path(tree), Path(work)
            seen.append((work.name, (tree / m.RATCHET_FILES[0]).read_text(encoding="utf-8"),
                         [(work / side / "internal/archguard/testdata/assistant_root.txt").read_text(encoding="utf-8")
                          for side in ("base", "merged")]))
            return (1, merge_fail(LOWERED)) if work.name == "trees" else (0, MERGE_PASS)
        lines = m.check(self.root, self.base, head, runner=lambda t, b: self.fail("the PR's own ratchet ran"),
                        trusted=trusted, out=said.append)
        self.assertEqual(seen, [("trees", self.RATCHET, ["src_files 1\n", "src_files 0\n"]),
                                ("alone", self.RATCHET, ["src_files 1\n", "src_files 1\n"])])
        self.assertIn("RULE assistant-root-test-lines internal/assistant has 629248 test lines", lines[0])
        self.assertIn("the base passes assistant-root-test-lines on its own counts and lists", lines[-1])
        self.assertIn("python3 scripts/ci/lower_baselines.py --only assistant-root", lines[-1])
        self.assertEqual(said, [])

    def test_passes_a_failure_the_base_has_by_itself(self):
        # The base fails src_files by itself, as much as the merge does: left to its own fix, and the merge passes.
        head = self.commit("server/internal/assistant/a.go", "")
        said = []
        lines = m.check(self.root, self.base, head, out=said.append,
                        trusted=lambda t, w: (1, merge_fail(OVER if Path(w).name == "trees" else BASE_OVER)))
        self.assertEqual(lines, [])
        self.assertEqual(len(said), 1)
        self.assertIn("the base already fails the ratchet on its own counts and lists and this PR adds nothing", said[0])

    def test_refuses_only_what_the_base_does_not_fail(self):
        head = self.commit(m.RATCHET_FILES[1], "src_files 0\n")
        said = []
        lines = m.check(self.root, self.base, head, out=said.append,
                        trusted=lambda t, w: (1, merge_fail(OVER, LOWERED) if Path(w).name == "trees"
                                              else merge_fail(BASE_OVER)))
        self.assertEqual(len(lines), 2, lines)
        self.assertIn("RULE assistant-root-test-lines", lines[0])
        self.assertNotIn("assistant-root-files", "\n".join(lines))
        self.assertEqual(len(said), 1)
        self.assertIn("left to its own fix:\n  assistant_root_test.go:630: RULE assistant-root-files", said[0])

    def test_could_not_count_the_base_alone(self):
        # The base counted by itself must say what it fails: a run that failed without a RULE line, or that tested
        # nothing, is "could not check", never a pass or a refusal.
        head = self.commit(m.RATCHET_FILES[1], "src_files 0\n")
        nothing = "testing: warning: no tests to run\nPASS\nok  \tarchguard\t0.01s [no tests to run]\n"
        for alone, said in (((1, "panic: boom\nFAIL\n"), "failed on the base alone without a RULE line"),
                            ((0, nothing), "did not run on the base alone")):
            with self.subTest(said=said), self.assertRaises(m.CheckError) as caught:
                m.check(self.root, self.base, head, out=lambda s: None,
                        trusted=lambda t, w: (1, merge_fail(LOWERED)) if Path(w).name == "trees" else alone)
            self.assertIn(said, str(caught.exception))

    def test_a_run_that_tested_nothing_is_no_pass(self):
        head = self.commit("server/internal/assistant/x.go", "package assistant\n")
        nothing = "testing: warning: no tests to run\nPASS\nok  \tarchguard\t0.01s [no tests to run]\n"
        with self.assertRaises(m.CheckError) as caught:
            m.check(self.root, self.base, head, trusted=lambda t, w: (0, nothing), out=lambda s: None)
        self.assertIn("did not run", str(caught.exception))

    def test_counts_any_file_name(self):
        # git diff --name-only quotes non-ASCII names and splitting on whitespace breaks names with spaces: neither
        # would have been counted as a root file (#22545).
        for name in ("with space.go", "na\u00efve.go"):
            with self.subTest(name=name):
                head = self.commit("server/internal/assistant/" + name, "package assistant\n")
                self.assertIn("server/internal/assistant/" + name,
                              m.changed_paths(m.changed_ratchets.Repository(self.root), self.base, head))
                seen = []

                def trusted(tree, work):
                    seen.append(sorted(p.name for p in (Path(work) / "merged/internal/assistant").iterdir()))
                    return 1, MERGE_FAIL
                lines = m.check(self.root, self.base, head, trusted=trusted, out=lambda s: None)
                self.assertEqual(seen, [sorted(["a.go", name])])
                self.assertIn("gained x.go", lines[0])


    def test_the_base_runs_alone_in_its_worktree(self):
        # Whatever the merge left beside the base's files (nothing, with no hook) would be compiled with its test: a
        # worktree that is not the base's alone is "could not check".
        head = self.commit("server/internal/assistant/x.go", "package assistant\n")
        git = m.git

        def leaves_a_file(root, *args, **kwargs):
            result = git(root, *args, **kwargs)
            if args[:1] == ("checkout",):
                (Path(root) / "server/internal/archguard/zz_left_test.go").write_text("package archguard\n", encoding="utf-8")
            return result
        with mock.patch.object(m, "git", leaves_a_file), self.assertRaises(m.CheckError) as caught:
            m.check(self.root, self.base, head, trusted=lambda t, w: self.fail("the base's ratchet ran"),
                    out=lambda s: None)
        self.assertIn("not the base's after the merge", str(caught.exception))
        self.assertIn("zz_left_test.go", str(caught.exception))

    def advance(self, *files):
        """Commit files (path, text pairs; text None removes the file) on main and make that the base."""
        self.git("checkout", "-q", "main")
        for path, text in zip(files[::2], files[1::2]):
            if text is None:
                (self.root / path).unlink()
                continue
            (self.root / path).parent.mkdir(parents=True, exist_ok=True)
            (self.root / path).write_text(text, encoding="utf-8")
        self.git("add", "-A")
        self.git("commit", "-q", "--no-verify", "-m", "main")
        self.base = self.sha("HEAD")

    def test_finds_the_flag_in_any_archguard_file(self):
        self.advance(m.RATCHET_FILES[0], "package archguard\n", "server/internal/archguard/merge_test.go", self.RATCHET)
        head = self.commit("server/internal/assistant/x.go", "package assistant\n")
        lines = m.check(self.root, self.base, head, runner=lambda t, b: self.fail("the merge's own ratchet ran"),
                        trusted=lambda t, w: (1, MERGE_FAIL), out=lambda s: None)
        self.assertIn("gained x.go", lines[0])

    def test_a_base_that_counts_merges_from_outside_never_falls_back(self):
        # The base's own copy of this script counts merges with the base's ratchet: a ratchet that lost the flag (a
        # rename, a move out of archguard) cannot count the merge, and the PR's own copy does not count it instead.
        self.advance(m.RATCHET_FILES[0], "package archguard\n", m.SCRIPT, (ROOT / m.SCRIPT).read_text(encoding="utf-8"))
        head = self.commit("server/internal/assistant/x.go", "package assistant\n")
        with self.assertRaises(m.CheckError) as caught:
            m.check(self.root, self.base, head, runner=lambda t, b: self.fail("the merge's own ratchet ran"),
                    trusted=lambda t, w: self.fail("no flag"), out=lambda s: None)
        self.assertIn("no file in server/internal/archguard/ at the base defines -assistant-root-merge",
                      str(caught.exception))
        err = io.StringIO()
        with contextlib.redirect_stderr(err):
            self.assertEqual(m.main(["--root", str(self.root), "--base", self.base, "--head", head]), 2)


@unittest.skipIf(shutil.which("go") is None, "go is not on PATH")
class RealRatchetTests(unittest.TestCase):
    """write_side and run_trusted with this repository's own ratchet and Go: TestAssistantRootMerge reads the trees
    where write_side writes them, holds a planted root file, and passes a merge that adds nothing."""

    def test_the_ratchet_reads_what_write_side_writes(self):
        repo = m.changed_ratchets.Repository(ROOT)
        with tempfile.TemporaryDirectory(prefix="merge-assistant-root-test-") as temp:
            for side in ("base", "merged"):
                m.write_side(repo, "HEAD", temp, side)
            code, alone = m.run_trusted(ROOT, temp)
            self.assertRegex(alone, m.MERGE_RAN)
            # HEAD as its own merge: within its limits, or failing by itself (then the base's failure).
            self.assertEqual(m.verdict(code, alone, lambda: alone)[0], [], alone[-3000:])
            planted = Path(temp, "merged/internal/assistant/zz_planted.go")
            planted.write_text("package assistant\n\nfunc planted() {}\n", encoding="utf-8")
            code, output = m.run_trusted(ROOT, temp)
            self.assertRegex(output, m.MERGE_RAN)
            lines, _ = m.verdict(code, output, lambda: alone)
            self.assertTrue(lines, output[-3000:])
            self.assertIn("internal/assistant gained zz_planted.go", lines[0])
            # A baseline lowered below the count, as an older main's lowering leaves it once main has grown: no count
            # rises, and the merge is refused whether HEAD passes src_lines by itself or fails it by less.
            planted.unlink()
            lists = Path(temp, "merged/internal/archguard/testdata/assistant_root.txt")
            lists.write_text(re.sub(r"(?m)^src_lines(\s+)\d+", r"src_lines\g<1>1", lists.read_text(encoding="utf-8"), count=1), encoding="utf-8")
            code, output = m.run_trusted(ROOT, temp)
            self.assertRegex(output, m.MERGE_RAN)
            lines, _ = m.verdict(code, output, lambda: alone)
            self.assertTrue(lines, output[-3000:])
            self.assertIn("RULE assistant-root-src-lines", lines[0])
            self.assertIn(DROP, lines[-1])

    def test_refuses_an_allowance_row_removed_while_its_name_is_in_the_tree(self):
        # A row admits a name in the tree: removing it lowers the limit by one with no list marker and no count above
        # the merge base's, so it goes the way a lowered baseline does, and the remedy names it.
        repo = m.changed_ratchets.Repository(ROOT)
        with tempfile.TemporaryDirectory(prefix="merge-assistant-root-test-") as temp:
            for side in ("base", "merged"):
                m.write_side(repo, "HEAD", temp, side)
            code, output = m.run_trusted(ROOT, temp)
            counted = re.search(r"\bsrc_files (\d+) \(baseline \d+(?: \+ (\d+) allowances in the tree)?", output)
            count, admitted = int(counted.group(1)), int(counted.group(2) or 0)
            rows = Path(temp, "base/internal/archguard/testdata/assistant_root_pending.txt").read_text(encoding="utf-8")
            name = sorted(p.name for p in Path(temp, "base/internal/assistant").iterdir()
                          if not p.name.endswith("_test.go") and p.name not in rows)[0]
            # The base: at its limit with one more row in the tree, the name's (count = baseline + admitted + 1).
            for side in ("base", "merged"):
                lists = Path(temp, side, "internal/archguard/testdata")
                baseline = lists / "assistant_root.txt"
                baseline.write_text(re.sub(r"(?m)^src_files(\s+)\d+",
                                           r"src_files\g<1>{0}".format(count - admitted - 1), baseline.read_text(encoding="utf-8"),
                                           count=1), encoding="utf-8")
                pending = lists / "assistant_root_pending.txt"
                pending.write_text(pending.read_text(encoding="utf-8") + "src_files 1 {0}\n".format(name), encoding="utf-8")
            code, alone = m.run_trusted(ROOT, temp)
            self.assertRegex(alone, m.MERGE_RAN)
            self.assertNotIn("RULE assistant-root-files ", alone)
            pending = Path(temp, "merged/internal/archguard/testdata/assistant_root_pending.txt")
            pending.write_text(pending.read_text(encoding="utf-8").replace("src_files 1 {0}\n".format(name), ""), encoding="utf-8")
            code, output = m.run_trusted(ROOT, temp)
            self.assertRegex(output, m.MERGE_RAN)
            lines, _ = m.verdict(code, output, lambda: alone)
            self.assertIn("RULE assistant-root-files internal/assistant has {0} source files, above its limit {1}"
                          .format(count, count - 1), lines[0], output[-3000:])
            self.assertIn("the base passes assistant-root-files on its own", lines[-1])
            self.assertIn(DROP, lines[-1])

    def test_a_real_failure_without_a_rule_line_could_not_be_checked(self):
        # The real ratchet on a root package that does not parse fails without a RULE line. Counting the base alone,
        # that is "could not check" (exit 2); the merge run reads the same base/ first, so there it is refused.
        repo = m.changed_ratchets.Repository(ROOT)
        with tempfile.TemporaryDirectory(prefix="merge-assistant-root-test-") as temp:
            for side in ("base", "merged"):
                m.write_side(repo, "HEAD", temp, side)
                # The ratchet parses a file that declares a type or names Service: this one does not parse.
                Path(temp, side, "internal/assistant/zz_broken.go").write_text("package assistant\n\ntype {\n", encoding="utf-8")
            code, output = m.run_trusted(ROOT, temp)
            self.assertNotEqual(code, 0, output[-3000:])
            self.assertRegex(output, m.MERGE_RAN)
            self.assertIn("zz_broken.go", output)
            self.assertEqual(m.rule_lines(output), [])
            with self.assertRaises(m.CheckError) as caught:
                m.alone_output(code, output)
            self.assertIn("failed on the base alone without a RULE line", str(caught.exception))
            lines, _ = m.verdict(code, output, lambda: self.fail("the base was counted alone"))
            self.assertIn("the ratchet failed without a RULE line", lines[0])


if __name__ == "__main__":
    unittest.main()

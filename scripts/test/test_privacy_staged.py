"""Non-merge --staged scans answer only for newly added lines (#28761)."""

import sys
from pathlib import Path
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))

from test_privacy_check import UNAPPROVED_URL, StagedScanTestBase


class OrdinaryStagedTests(StagedScanTestBase):
    """For a non-merge commit, --staged answers only for lines the index adds to HEAD."""

    def test_an_existing_hit_outside_the_new_lines_does_not_block_a_clean_addition(self):
        self.commit("existing.md", "first line on secretbox\nsecond line\n")
        (self.repo / "existing.md").write_text(
            "first line on secretbox\nsecond line\nthird line, clean and new\n")
        self.git("add", "existing.md")
        self.assert_clean(self.scan("--staged"))
        # The real pre-commit and commit-msg hooks let the commit through.
        self.git("commit", "-q", "-m", "clean addition")

    def test_a_new_matching_line_fails_at_its_staged_line_and_the_hook_refuses_the_commit(self):
        self.commit("existing.md", "first line on secretbox\nsecond line\n")
        (self.repo / "existing.md").write_text(
            "first line on secretbox\nsecond line\nthird line, clean and new\nfourth line on secretbox\n")
        self.git("add", "existing.md")
        self.assert_hits(self.scan("--staged"), "existing.md:4")
        self.assertNotEqual(self.run_command("git", "commit", "-q", "-m", "new hit").returncode, 0)

    def test_a_new_file_with_a_hit_fails(self):
        (self.repo / "added.md").write_text("clean first line\nsecond line on secretbox\n")
        self.git("add", "added.md")
        self.assert_hits(self.scan("--staged"), "added.md:2")

    def test_a_renamed_file_answers_only_for_its_new_lines(self):
        body = ["line %d of a longer note" % n for n in range(2, 11)]
        self.commit("long.md", "line 1 on secretbox\n" + "\n".join(body) + "\n")
        self.git("mv", "long.md", "moved.md")
        with (self.repo / "moved.md").open("a") as file:
            file.write("line 11, clean and new\n")
        self.git("add", "moved.md")
        self.assert_clean(self.scan("--staged"))
        with (self.repo / "moved.md").open("a") as file:
            file.write("line 12 on secretbox\n")
        self.git("add", "moved.md")
        self.assert_hits(self.scan("--staged"), "moved.md:12")

    def test_deleted_lines_are_not_scanned(self):
        self.commit("removed.md", "first line\nsecretbox line to remove\nthird line\n")
        (self.repo / "removed.md").write_text("first line\nthird line\n")
        self.git("add", "removed.md")
        self.assert_clean(self.scan("--staged"))
        self.git("commit", "-q", "-m", "remove a line")

    def test_a_first_commit_without_head_scans_every_staged_file(self):
        self.commit("already.md", "an earlier staged file on secretbox\n")
        self.git("checkout", "-q", "--orphan", "unborn")
        self.assert_hits(self.scan("--staged"), "already.md:1")

    def test_a_mode_change_falls_back_to_the_whole_file(self):
        self.commit("mode.md", "an existing line on secretbox\n")
        self.git("update-index", "--chmod=+x", "mode.md")
        self.assert_hits(self.scan("--staged"), "mode.md:1")

    def test_an_existing_lockfile_source_finding_outside_added_lines_passes(self):
        self.write_lock(UNAPPROVED_URL)
        self.git("add", "web/package-lock.json")
        self.git("commit", "-q", "--no-verify", "-m", "old lockfile")
        with self.lock.open("a") as file:
            file.write("\n")
        self.git("add", "web/package-lock.json")
        self.assert_clean(self.scan("--staged"))

    def test_a_gitlink_is_not_compared_as_two_text_blobs(self):
        first = self.git("rev-parse", "HEAD").stdout.strip()
        self.git("update-index", "--add", "--cacheinfo", "160000,%s,vendor/tool" % first)
        self.git("commit", "-q", "--no-verify", "-m", "add gitlink")
        self.commit("clean.md", "a clean second commit\n")
        second = self.git("rev-parse", "HEAD").stdout.strip()
        self.git("update-index", "--cacheinfo", "160000,%s,vendor/tool" % second)
        self.assert_clean(self.scan("--staged"))


if __name__ == "__main__":
    unittest.main()

"""--range answers only for the lines a pushed range adds, from its merge base to its head (#28969)."""

import subprocess
import sys
from pathlib import Path
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))

from test_privacy_check import UNAPPROVED_URL, StagedScanTestBase


class RangeAddedLineTests(StagedScanTestBase):
    """Synthetic repositories with a clean private word configured only in the isolated test HOME."""

    def setUp(self):
        super().setUp()
        self.mark_base()

    def mark_base(self):
        """Make the current commit the stale/public base ref used by pre-push and the range scan."""
        head = self.git("rev-parse", "HEAD").stdout.strip()
        self.git("update-ref", "refs/remotes/origin/master", head)

    def scan_range(self, head="HEAD"):
        return self.scan("--range", "origin/master..%s" % head)

    def test_an_existing_hit_outside_clean_additions_passes_and_pre_push_allows_the_push(self):
        self.commit("existing.md", "first line on secretbox\nsecond line\n")
        self.mark_base()
        (self.repo / "existing.md").write_text(
            "first line on secretbox\nsecond line\nthird line, clean and new\n")
        self.git("add", "existing.md")
        # The real pre-commit and commit-msg hooks let the clean addition through.
        self.git("commit", "-q", "-m", "clean addition")
        self.assert_clean(self.scan_range())
        remote = self.root / "remote.git"
        self.run_command("git", "init", "-q", "--bare", str(remote))
        pushed = self.run_command("git", "push", "-q", str(remote), "topic")
        self.assertEqual(pushed.returncode, 0, pushed.stdout + pushed.stderr)

    def test_a_new_matching_line_fails_at_its_head_line(self):
        (self.repo / "shared.md").write_text(
            "first line\nsecond line\nthird line\nfourth line on secretbox\n")
        self.git("add", "shared.md")
        self.git("commit", "-q", "--no-verify", "-m", "new hit")
        self.assert_hits(self.scan_range(), "shared.md:4")

    def test_a_new_file_with_a_hit_fails(self):
        self.commit("added.md", "clean first line\nsecond line on secretbox\n")
        self.assert_hits(self.scan_range(), "added.md:2")

    def test_a_renamed_file_answers_only_for_its_new_lines_but_its_new_path_is_checked(self):
        body = ["line %d of a longer note" % n for n in range(2, 11)]
        self.commit("long.md", "line 1 on secretbox\n" + "\n".join(body) + "\n")
        self.mark_base()
        self.git("mv", "long.md", "moved.md")
        with (self.repo / "moved.md").open("a") as file:
            file.write("line 11, clean and new\n")
        self.git("add", "moved.md")
        self.git("commit", "-q", "--no-verify", "-m", "rename and clean addition")
        self.assert_clean(self.scan_range())
        with (self.repo / "moved.md").open("a") as file:
            file.write("line 12 on secretbox\n")
        self.git("add", "moved.md")
        self.git("commit", "-q", "--no-verify", "-m", "another addition")
        self.assert_hits(self.scan_range(), "moved.md:12")

    def test_a_rename_to_a_private_path_is_still_reported(self):
        self.commit("long.md", "a clean first line\na clean second line\n")
        self.mark_base()
        self.git("mv", "long.md", "secretbox-moved.md")
        self.git("commit", "-q", "--no-verify", "-m", "rename")
        self.assert_hits(self.scan_range(), "secretbox-moved.md:path")

    def test_deleted_lines_are_not_scanned(self):
        self.commit("removed.md", "first line\nsecretbox line to remove\nthird line\n")
        self.mark_base()
        (self.repo / "removed.md").write_text("first line\nthird line\n")
        self.git("add", "removed.md")
        self.git("commit", "-q", "--no-verify", "-m", "remove a line")
        self.assert_clean(self.scan_range())

    def test_several_commits_are_compared_from_the_base_to_the_final_head(self):
        self.commit("multi.md", "one\n")
        self.mark_base()
        self.commit("multi.md", "one\ntwo clean\n", message="first")
        self.commit("multi.md", "one\ntwo clean\nthree on secretbox\n", message="second")
        self.assert_hits(self.scan_range(), "multi.md:3")

    def test_a_merge_from_the_public_base_does_not_reattribute_its_lines(self):
        base_text = "first line\nsecond line\nthird line\n"
        self.mark_base()  # Keep the remote-tracking ref at the older base: the merged main tip is newer.
        self.commit("shared.md", base_text + "topic clean line\n")
        self.git("checkout", "-q", "master")
        self.commit("shared.md", "first line\nsecond line on secretbox\nthird line\n", message="main change")
        self.git("checkout", "-q", "topic")
        merged = self.run_command("git", "merge", "--no-ff", "master", "-m", "merge public base")
        self.assertEqual(merged.returncode, 0, merged.stdout + merged.stderr)
        # The upstream line is present in the merge result but was recorded on the main side.
        self.assert_clean(self.scan_range())
        with (self.repo / "shared.md").open("a") as file:
            file.write("topic line on secretbox\n")
        self.git("add", "shared.md")
        self.git("commit", "-q", "--no-verify", "-m", "topic addition after the merge")
        self.assert_hits(self.scan_range(), "shared.md:5")

    def test_a_topic_merge_into_main_still_answers_for_the_topic_changes(self):
        self.commit("topic.md", "clean first line\nsecretbox second line\n")
        self.git("checkout", "-q", "master")
        merged = self.run_command("git", "merge", "--no-ff", "topic", "-m", "merge topic into main")
        self.assertEqual(merged.returncode, 0, merged.stdout + merged.stderr)
        # The local main ref now contains head, so it cannot certify the newly merged topic parent as old main.
        self.assert_hits(self.scan_range(), "topic.md:2")

    def test_a_mode_change_falls_back_to_the_whole_file(self):
        self.commit("mode.md", "an existing line on secretbox\n")
        self.mark_base()
        self.git("update-index", "--chmod=+x", "mode.md")
        self.git("commit", "-q", "--no-verify", "-m", "make it executable")
        self.assert_hits(self.scan_range(), "mode.md:1")

    def test_a_binary_file_and_a_gitlink_do_not_become_text_hunks(self):
        (self.repo / "binary.dat").write_bytes(b"\0secretbox\n")
        self.git("add", "binary.dat")
        commit = self.git("rev-parse", "HEAD").stdout.strip()
        self.git("update-index", "--add", "--cacheinfo", "160000,%s,vendor/tool" % commit)
        self.git("commit", "-q", "--no-verify", "-m", "binary and gitlink")
        self.assert_clean(self.scan_range())

    def test_an_existing_lockfile_source_finding_outside_added_lines_passes(self):
        self.write_lock(UNAPPROVED_URL)
        self.git("add", "web/package-lock.json")
        self.git("commit", "-q", "--no-verify", "-m", "old lockfile")
        self.mark_base()
        with self.lock.open("a") as file:
            file.write("\n")
        self.git("add", "web/package-lock.json")
        self.git("commit", "-q", "--no-verify", "-m", "trailing newline")
        self.assert_clean(self.scan_range())

    def test_unrelated_histories_scan_the_whole_head(self):
        (self.repo / "shared.md").write_text("first line on secretbox\nsecond line\nthird line\n")
        (self.repo / "orphan.md").write_text("clean first line\nsecond line on secretbox\n")
        self.git("add", "shared.md", "orphan.md")
        tree = self.git("write-tree").stdout.strip()
        env = self.env
        orphan = subprocess.run(["git", "commit-tree", tree, "-m", "orphan root"], cwd=self.repo, env=env,
                                capture_output=True, text=True, timeout=30)
        self.assertEqual(orphan.returncode, 0, orphan.stdout + orphan.stderr)
        self.assert_hits(self.scan_range(orphan.stdout.strip()), "orphan.md:2", "shared.md:1")


if __name__ == "__main__":
    unittest.main()

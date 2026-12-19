"""Tests for scripts/test/assistant_root_pending.py: the allowance rows of the assistant root ratchet, what a PR's diff
adds, the fold, and the names it reads through server/internal/archguard/assistant_root_test.go."""
from pathlib import Path
import shutil
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import assistant_root_pending as arp  # noqa: E402

ROOT = arp.ROOT


class AddedFilesTests(unittest.TestCase):
    def test_added_and_moved_in_count_and_the_rest_does_not(self):
        status = "\n".join([
            "A\tserver/internal/assistant/new.go",
            "A\tserver/internal/assistant/new_test.go",
            "A\tserver/internal/assistant/knowledge/digest.go",  # a subpackage is another package
            "A\tserver/internal/assistant/testdata/x.json",
            "M\tserver/internal/assistant/service.go",
            "D\tserver/internal/assistant/gone.go",
            "R100\tserver/internal/assistant/old.go\tserver/internal/assistant/renamed.go",  # within the root
            "R090\tserver/internal/other/moved.go\tserver/internal/assistant/moved.go",  # into the root
            "R100\tserver/internal/assistant/out.go\tserver/internal/assistant/sub/out.go",  # out of the root
            "C075\tserver/internal/assistant/a.go\tserver/internal/assistant/copy.go",
        ])
        self.assertEqual(arp.added_files(status), ["new.go", "new_test.go", "moved.go", "copy.go"])
        self.assertEqual([arp.file_key(n) for n in ("a.go", "a_test.go")], ["src_files", "test_files"])


class RowsTests(unittest.TestCase):
    def test_a_grant_column_is_kept(self):
        grant = "grant-22545-7410414641"
        rows, _, problems = arp.read_rows("src_files 22626 owner_messages_wire.go %s\n"
                                          "src_files 22626 x.go grant-x\n" % grant)
        self.assertEqual(rows, [("src_files", "22626", "owner_messages_wire.go", grant)])
        self.assertEqual(len(problems), 1)
        self.assertIn("src_files 22626 owner_messages_wire.go " + grant, arp.compose([], 9, rows))
        kept, baseline, report = arp.fold(rows, {"src_files": 3}, {("src_files", "owner_messages_wire.go")},
                                          lambda ref: False)
        self.assertEqual((kept, baseline["src_files"]), ([], 4))

    def test_rows_read_sorted_and_problems_named(self):
        rows, cutoff, problems = arp.read_rows("# lead\ncutoff 22570\nsrc_files 12 b.go\n"
                                               "service_fields issue-9 owned  # reserved\ntest_files 3 a_test.go\n"
                                               "src_files pr-1 c.go\ncutoff 9\nservice_fields 4 kb.sent\n")
        self.assertEqual(rows, [("src_files", "12", "b.go"), ("service_fields", "issue-9", "owned"),
                                ("test_files", "3", "a_test.go"), ("service_fields", "4", "kb.sent")])
        self.assertEqual(cutoff, 22570)
        self.assertEqual(len(problems), 2)
        self.assertIn("line 6", problems[0])
        self.assertIn("line 7", problems[1])
        self.assertEqual(arp.compose(["# lead"], 22570, rows + [("src_files", "4", "b.go"), ("src_files", "12", "b.go")]),
                         "# lead\ncutoff 22570\nsrc_files 12 b.go\nsrc_files 4 b.go\ntest_files 3 a_test.go\n"
                         "service_fields 4 kb.sent\nservice_fields issue-9 owned\n")

    def test_the_committed_file_reads_and_reserves_the_owner_words_wiring(self):
        rows, cutoff, problems = arp.read_rows((ROOT / arp.PENDING).read_text())
        self.assertEqual(problems, [])
        self.assertGreater(cutoff, 22545)
        self.assertIn(("src_files", "issue-22393", "ownerwords_wire.go"), rows)
        self.assertIn(("service_fields", "issue-22393", "ownerwords"), rows)
        self.assertEqual(rows, arp.sort_rows(rows))

    def test_changed_sources_are_the_root_non_test_files_still_there(self):
        status = "\n".join([
            "M\tserver/internal/assistant/kb.go",
            "A\tserver/internal/assistant/new.go",
            "M\tserver/internal/assistant/kb_test.go",
            "D\tserver/internal/assistant/gone.go",
            "M\tserver/internal/assistant/knowledge/digest.go",
            "R090\tserver/internal/assistant/old.go\tserver/internal/assistant/moved.go",
        ])
        self.assertEqual(arp.changed_sources(status), [arp.ROOT_PKG + n for n in ("kb.go", "new.go", "moved.go")])


class WriteRefusesADriftedCheckoutTests(unittest.TestCase):
    """pending --write sets the baseline from the checkout and the rows from --base: a checkout whose root package is
    not --base's (here a base with a test file the checkout lacks) is refused before anything is read from GitHub."""

    def test_refused(self):
        calls = []

        def run(args, timeout, tries=1, cwd=None):
            calls.append(args)
            if args[:2] == ["git", "rev-parse"]:
                return "0123abc\n"
            if args[:2] == ["git", "diff"]:
                return "server/internal/assistant/inbox_agent_prefix_test.go\nserver/internal/assistant/sub/x.go\n"
            if args[:2] == ["git", "ls-files"]:
                return ""
            raise AssertionError("ran %r" % (args,))

        saved = (arp.name_freezes.run, arp.name_freezes.on_base)
        arp.name_freezes.run, arp.name_freezes.on_base = run, lambda base, path: False
        try:
            self.assertEqual(arp.root_drift("0123abc"), ["inbox_agent_prefix_test.go"])
            self.assertEqual(arp.main(["pending", "--write", "--base", "0123abc"]), 1)
        finally:
            arp.name_freezes.run, arp.name_freezes.on_base = saved
        self.assertFalse(any(args[0] == "gh" for args in calls))

    def test_the_baseline_is_set_in_place(self):
        text = "# h\nsrc_files        1055\nsrc_lines        412665  # printed\n"
        self.assertEqual(arp.read_baseline(text), {"src_files": 1055, "src_lines": 412665})
        self.assertEqual(arp.set_baseline(text, {"src_files": 1056, "src_lines": 9}),
                         "# h\nsrc_files        1056\nsrc_lines        9       # printed\n")


class FoldTests(unittest.TestCase):
    def test_landed_rows_fold_closed_ones_drop_open_ones_stay(self):
        rows = [("src_files", "1", "landed.go"), ("src_files", "2", "closed.go"), ("src_files", "3", "open.go"),
                ("service_fields", "issue-9", "owned"), ("test_files", "4", "shared_test.go"),
                ("test_files", "5", "shared_test.go")]
        present = {("src_files", "landed.go"), ("test_files", "shared_test.go"), ("src_files", "other.go")}
        still_open = {"3", "5"}.__contains__
        kept, baseline, report = arp.fold(rows, {"src_files": 10, "test_files": 20, "service_fields": 30}, present,
                                          still_open)
        self.assertEqual(kept, [("src_files", "3", "open.go"), ("test_files", "5", "shared_test.go")])
        # landed.go folds; closed.go and the closed issue's field drop; shared_test.go keeps its open PR's row, so its
        # name still counts once and the baseline does not take it in.
        self.assertEqual(baseline, {"src_files": 11, "test_files": 20, "service_fields": 30})
        self.assertEqual(report, [
            "dropped src_files closed.go (2): closed, not in the tree",
            "folded src_files landed.go (1): in the tree, src_files 11",
            "dropped test_files 4 shared_test.go (closed; another ref still open)",
            "dropped service_fields owned (issue-9): closed, not in the tree",
        ])

    def test_a_fold_keeps_every_limit(self):
        rows = [("src_files", "1", "a.go"), ("src_files", "2", "a.go"), ("src_files", "3", "b.go")]
        kept, baseline, _ = arp.fold(rows, {"src_files": 10}, {("src_files", "a.go")}, lambda ref: False)
        self.assertEqual(kept, [])
        self.assertEqual(baseline["src_files"] + len({r[2] for r in kept}), 11)  # b.go never landed: its room goes


@unittest.skipUnless(shutil.which("go"), "go is not on PATH")
class GoNamesTests(unittest.TestCase):
    """The names come from the archguard test itself, so they are the ones the ratchet counts."""

    def test_the_test_reads_each_tree_and_the_checkout(self):
        with tempfile.TemporaryDirectory(prefix="assistant-root-names-") as work:
            names, counts = arp.go_names(work, {"head": {
                "service.go": "package assistant\n\ntype Service struct {\n\tsync.Mutex\n\ta, b int\n"
                              "\tc func(\n\t\tx int,\n\t) error\n}\n",
                "service_test.go": "package assistant\n",
            }})
        self.assertEqual(names["head"], {("src_files", "service.go"), ("test_files", "service_test.go"),
                                         ("service_fields", "Mutex"), ("service_fields", "a"),
                                         ("service_fields", "b"), ("service_fields", "c")})
        self.assertIn(("src_files", "service.go"), names["self"])
        baseline = arp.read_baseline((ROOT / arp.BASELINE).read_text())
        self.assertEqual(set(counts), set(baseline))
        for key in ("src_files", "test_files", "service_fields"):
            self.assertEqual(counts[key], sum(1 for k, _ in names["self"] if k == key))


if __name__ == "__main__":
    unittest.main()

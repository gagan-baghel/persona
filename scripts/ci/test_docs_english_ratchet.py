"""Lines of Chinese, Japanese or Korean text in docs/ can stay or fall, never rise (#22564).

The cases build throwaway trees; one case checks this checkout's committed baseline.
"""
import contextlib
import io
import json
from pathlib import Path
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import docs_english_ratchet as ratchet

ROOT = Path(__file__).resolve().parents[2]


def tree(files, baseline=None):
    root = Path(tempfile.mkdtemp(prefix="docs-english-ratchet-"))
    for rel, text in files.items():
        path = root / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding="utf-8")
    if baseline is not None:
        path = root / ratchet.BASELINE_REL
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(json.dumps(baseline), encoding="utf-8")
    return root


class CountTests(unittest.TestCase):
    def test_lines_with_cjk_count_once_and_marked_or_english_lines_do_not(self):
        text = "\n".join([
            "# Voice",
            "The button reads 发送 (Send).",
            "日本語の行と中文的行",
            "Full-width punctuation：counts too",
            "Korean 한국어 counts",
            "| 设置 | Settings | 設定 | <!-- i18n-ignore -->",
            "Plain English, em dash — and curly “quotes” are fine.",
        ])
        self.assertEqual(ratchet.count_lines(text), 4)

    def test_only_markdown_outside_the_archive_is_counted(self):
        root = tree({"docs/a.md": "中文\n", "docs/archive/old.md": "中文\n", "docs/shots/data.json": "\"中文\"\n",
                     "README.zh-CN.md": "中文\n"})
        self.assertEqual(ratchet.scan(root), {"docs/a.md": 1})


class CheckTests(unittest.TestCase):
    def run_main(self, root, *args):
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            code = ratchet.main(["--root", str(root), *args])
        return code, out.getvalue(), err.getvalue()

    def test_a_new_line_fails(self):
        root = tree({"docs/a.md": "# A\n中文\n", "docs/b.md": "# B\n"}, {"docs/a.md": 1})
        self.assertEqual(self.run_main(root)[0], 0)
        (root / "docs/b.md").write_text("# B\n新的一行\n", encoding="utf-8")
        code, _, err = self.run_main(root)
        self.assertEqual(code, 1)
        self.assertIn("docs/b.md: 1 line(s) with Chinese, Japanese or Korean text, baseline 0", err)

    def test_a_fall_passes_with_a_notice(self):
        code, out, _ = self.run_main(tree({"docs/a.md": "English\n"}, {"docs/a.md": 3}))
        self.assertEqual(code, 0)
        self.assertIn("under the baseline", out)

    def test_update_lowers_and_refuses_to_raise(self):
        root = tree({"docs/a.md": "中文\n"}, {"docs/a.md": 2, "docs/gone.md": 1})
        self.assertEqual(self.run_main(root, "--update")[0], 0)
        self.assertEqual(json.loads((root / ratchet.BASELINE_REL).read_text(encoding="utf-8")), {"docs/a.md": 1})
        (root / "docs/b.md").write_text("中文\n", encoding="utf-8")
        code, _, err = self.run_main(root, "--update")
        self.assertEqual(code, 1)
        self.assertIn("refusing to raise docs/b.md", err)

    def test_a_broken_baseline_cannot_run(self):
        for baseline in ({"docs/archive/x.md": 1}, {"web/x.md": 1}, {"docs/a.md": -1}):
            with self.subTest(baseline=baseline):
                self.assertEqual(self.run_main(tree({}, baseline))[0], 2)

    def test_this_checkout_passes(self):
        self.assertEqual(ratchet.check(ROOT), [])


if __name__ == "__main__":
    unittest.main()

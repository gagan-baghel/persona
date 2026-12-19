"""Hard-coded web design values and networkidle waits can stay or fall, never rise (#22564).

The cases build throwaway trees; two cases check this checkout's committed baselines.
"""
import contextlib
import io
import json
from pathlib import Path
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import web_e2e_wait_ratchet as waits  # noqa: E402
import web_token_ratchet as tokens  # noqa: E402

ROOT = Path(__file__).resolve().parents[2]


def tree(files, ratchet, baseline=None):
    root = Path(tempfile.mkdtemp(prefix="web-token-ratchet-"))
    for rel, text in files.items():
        path = root / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding="utf-8")
    if baseline is not None:
        path = root / ratchet.baseline_rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(json.dumps(baseline), encoding="utf-8")
    return root


def run(ratchet, root, *args):
    out, err = io.StringIO(), io.StringIO()
    with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
        code = ratchet.main(["--root", str(root), *args], "x.py", "test")
    return code, out.getvalue(), err.getvalue()


class CountTests(unittest.TestCase):
    def counts(self, text):
        return tokens.RATCHET.counts(text)

    def test_hex_colors_count_and_issue_numbers_and_comments_do_not(self):
        text = "\n".join([
            'const a = "#1f6feb"; const b = { color: "#FFF" }; const c = "#00000080";',
            "// see #1f6feb and #2026",
            "/* #abcdef */",
            'const d = "issue #2026 and #13434"; const e = "&#123;"; const url = "https://x.test/#cafe";',
            'const f = "text-[#ff9500]";',
        ])
        self.assertEqual(self.counts(text)["hex"], 4)

    def test_arbitrary_radius_shadow_and_motion_count_and_tokens_do_not(self):
        text = ('<div className="rounded-[7px] rounded-tl-[10px] rounded-card shadow-[0_0_0_1px_var(--accent)] '
                'shadow-card duration-150 duration-[400ms] animate-[fade-in_220ms_both] ease-[cubic-bezier(0,0,1,1)]" />')
        found = self.counts(text)
        self.assertEqual((found["radius"], found["shadow"], found["motion"]), (2, 1, 3))

    def test_sticky_with_overflow_hidden_in_one_class_list(self):
        self.assertEqual(self.counts('<div className="sticky top-0 overflow-hidden" />')["sticky"], 1)
        self.assertEqual(self.counts('<div className="sticky top-0 overflow-clip" />')["sticky"], 0)
        self.assertEqual(self.counts('<div className="overflow-hidden"><i className="sticky" /></div>')["sticky"], 0)
        self.assertEqual(self.counts('<div className="non-sticky overflow-hidden-x" />')["sticky"], 0)

    def test_token_files_and_tests_are_not_counted(self):
        self.assertFalse(tokens.covers("web/src/styles.css"))
        self.assertFalse(tokens.covers("web/src/ui/look.ts"))
        self.assertFalse(tokens.covers("web/src/views/App.test.tsx"))
        self.assertTrue(tokens.covers("web/src/views/App.tsx"))
        self.assertTrue(tokens.covers("web/src/views/app.css"))

    def test_networkidle_counts_in_e2e_scripts_only(self):
        self.assertTrue(waits.covers("scripts/test/web_team_e2e.py"))
        self.assertTrue(waits.covers("web/e2e/start-page.mjs"))
        self.assertFalse(waits.covers("scripts/test/test_privacy_check.py"))
        self.assertFalse(waits.covers("scripts/test/sub/web_x_e2e.py"))
        self.assertEqual(waits.RATCHET.counts('page.wait_for_load_state("networkidle")\n')["networkidle"], 1)


class CheckTests(unittest.TestCase):
    def test_a_new_hex_fails_with_the_fix(self):
        root = tree({"web/src/App.tsx": 'const c = "#123abc";\n'}, tokens.RATCHET, {})
        code, _, err = run(tokens.RATCHET, root)
        self.assertEqual(code, 1)
        self.assertIn("web/src/App.tsx: 1 hex color literal(s), baseline 0; use a color token", err)

    def test_a_new_networkidle_fails(self):
        root = tree({"web/e2e/page.mjs": 'await p.waitForLoadState("networkidle");\n'}, waits.RATCHET, {})
        code, _, err = run(waits.RATCHET, root)
        self.assertEqual(code, 1)
        self.assertIn("web/e2e/page.mjs: 1 networkidle wait(s), baseline 0", err)

    def test_at_or_under_the_baseline_passes_and_a_fall_gets_a_notice(self):
        files = {"web/src/App.tsx": '<i className="rounded-[7px]" />\n'}
        self.assertEqual(run(tokens.RATCHET, tree(files, tokens.RATCHET, {"radius": {"web/src/App.tsx": 1}}))[0], 0)
        code, out, _ = run(tokens.RATCHET, tree(files, tokens.RATCHET, {"radius": {"web/src/App.tsx": 3}}))
        self.assertEqual(code, 0)
        self.assertIn("under the baseline", out)

    def test_categories_do_not_trade(self):
        root = tree({"web/src/App.tsx": '<i className="shadow-[0_1px_red]" />\n'}, tokens.RATCHET,
                    {"radius": {"web/src/App.tsx": 3}})
        self.assertEqual(run(tokens.RATCHET, root)[0], 1)

    def test_update_lowers_moves_and_refuses_to_raise(self):
        root = tree({"web/src/A.tsx": '<i className="rounded-[7px]" />\n',
                     "web/src/B.tsx": '<i className="rounded-[1px]" />\n'}, tokens.RATCHET,
                    {"radius": {"web/src/A.tsx": 3}})
        self.assertEqual(run(tokens.RATCHET, root, "--update")[0], 0)  # B took one of the two A lost
        self.assertEqual(json.loads((root / tokens.BASELINE_REL).read_text())["radius"],
                         {"web/src/A.tsx": 1, "web/src/B.tsx": 1})
        (root / "web/src/A.tsx").write_text('<i className="rounded-[7px] rounded-[8px]" />\n')
        code, _, err = run(tokens.RATCHET, root, "--update")
        self.assertEqual(code, 1)
        self.assertIn("refusing to raise web/src/A.tsx", err)

    def test_a_broken_baseline_cannot_run(self):
        for bad in ({"colors": {}}, {"hex": {"elsewhere/x.ts": 1}}, {"hex": {"web/src/A.tsx": -1}}):
            root = tree({}, tokens.RATCHET, bad)
            self.assertEqual(run(tokens.RATCHET, root)[0], 2, bad)

    def test_a_missing_baseline_fails(self):
        self.assertEqual(run(tokens.RATCHET, tree({}, tokens.RATCHET))[0], 1)

    def test_this_checkout_passes(self):
        self.assertEqual(tokens.RATCHET.check(ROOT), [])
        self.assertEqual(waits.RATCHET.check(ROOT), [])


if __name__ == "__main__":
    unittest.main()

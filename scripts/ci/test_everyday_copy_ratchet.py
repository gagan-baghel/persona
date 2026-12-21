"""Everyday web copy jargon and anti-patterns can stay or fall, never rise (#18027).

Positive cases cover every rule; negative cases cover code-only text, CSS colours, URL fragments,
tests and the explicit diagnostic allowlist. Throwaway trees exercise the baseline and CLI.
"""
import contextlib
import io
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import everyday_copy_ratchet as ratchet

ROOT = Path(__file__).resolve().parents[2]
WEB = "web/src/views/Demo.tsx"


def tree(files, baseline=None):
    root = Path(tempfile.mkdtemp(prefix="everyday-copy-ratchet-"))
    for rel, text in files.items():
        path = root / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding="utf-8")
    if baseline is not None:
        path = root / ratchet.BASELINE_REL
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(ratchet.render(baseline), encoding="utf-8")
    return root


def rules(found):
    return [item.rule for item in found]


class FindingTests(unittest.TestCase):
    def test_every_jargon_word_is_caught_in_catalog_copy(self):
        for word in ("herdr", "Orca", "botmux", "personad"):
            with self.subTest(word=word):
                found = ratchet.catalog_findings(json.dumps({"copy": "Ask " + word + " for help"}))
                self.assertEqual(rules(found), ["engineering jargon"])
                self.assertEqual(found[0].text, word)

    def test_inline_jsx_attributes_expressions_and_templates_are_copy(self):
        found = ratchet.source_findings("""
export const Demo = () => <>
  <p>herdr and <span>Orca</span></p>
  <p>{\"botmux\"}</p>
  <a title=\"See #12345\">details</a>
</>;
toast.error(`personad failed: ${reason}`);
""")
        self.assertEqual(sorted(rules(found)), sorted(["engineering jargon"] * 4 + ["raw issue number"]))

    def test_conditional_display_attribute_expressions_are_copy(self):
        source = 'export const Demo = () => <input aria-label={busy ? "herdr" : "Orca"} title={"See #12345"} />;'
        found = ratchet.source_findings(source)
        self.assertEqual(sorted(rules(found)), sorted(["engineering jargon", "engineering jargon", "raw issue number"]))
        self.assertEqual(ratchet.source_findings('export const Demo = () => <input title={t("herdr.key")} />;'), [])

    def test_display_helpers_include_nested_expressions(self):
        found = ratchet.source_findings('toast.error(format(reason) || "herdr unavailable");')
        self.assertEqual(rules(found), ["engineering jargon"])
        self.assertEqual(ratchet.source_findings('toast.error(t("herdr.key"));'), [])
        source = 'function Demo() { toast(t("key"), "error"); return (<div data-testid="botmux-switch" id="personad" />); }'
        self.assertEqual(ratchet.source_findings(source), [])

    def test_ordinary_words_in_jsx_copy_are_not_code(self):
        found = ratchet.source_findings("export const Demo = () => <p>for botmux</p>;")
        self.assertEqual(rules(found), ["engineering jargon"])

    def test_jargon_boundaries_and_non_display_code_do_not_match(self):
        catalog = json.dumps({"copy": "Orcaful herdr2 botmuxer personadx are unrelated words"})
        self.assertEqual(ratchet.catalog_findings(catalog), [])
        source = """
// herdr Orca botmux personad #12345 window.confirm()
import { tree } from \"./lib/herdr-tree\";
const engine = \"herdr\";
const diagnostic = \"window.confirm()\";
"""
        self.assertEqual(ratchet.source_findings(source), [])

    def test_translation_keys_and_jsx_expression_code_are_not_visible_copy(self):
        source = """
export const Demo = () => <div>
  {t("herdr-notice.orca_hint")}
  {trace && session.botmux_external ? <span>{session.personad_status}</span> : null}
</div>;
const rows = machines.filter((m) => herdrWatched(m));
"""
        self.assertEqual(ratchet.source_findings(source), [])

    def test_jsx_nested_inside_a_rich_translation_argument_is_still_copy(self):
        for source, word in (
            ('tRich("auth.command", { command: <span>personad hub setup</span> });', "personad"),
            ('tRich("key", { command: <span title="herdr">help</span> });', "herdr"),
            ('tRich("key", { command: <span>{"personad"}</span> });', "personad"),
        ):
            with self.subTest(source=source):
                found = ratchet.source_findings(source)
                self.assertEqual(rules(found), ["engineering jargon"])
                self.assertEqual(found[0].text, word)

    def test_raw_issue_numbers_skip_css_colours_and_url_fragments(self):
        catalog = json.dumps({
            "issue": "See #12345 for details",
            "color": "#112233",
            "style": "color: #112233; background: #aabbcc",
            "fragment": "https://example.test/help#12345",
            "relative": "/help/topic#67890",
        })
        found = ratchet.catalog_findings(catalog)
        self.assertEqual(rules(found), ["raw issue number"])
        self.assertEqual(found[0].text, "#12345")
        self.assertEqual(rules(ratchet.source_findings("export const Demo = () => <p>#1234</p>;")), ["raw issue number"])
        self.assertEqual(ratchet.source_findings("const color = \"#112233\";"), [])

    def test_window_confirm_is_a_call_not_a_comment_or_string(self):
        found = ratchet.source_findings("window /* explanation */ . confirm(\"Continue?\");")
        self.assertEqual(rules(found), ["window.confirm"])
        self.assertEqual(ratchet.source_findings("// window.confirm('x')\nconst s = \"window.confirm('x')\";"), [])
        self.assertEqual(ratchet.source_findings("export const Demo = () => <p>window.confirm(</p>;"), [])
        self.assertEqual(rules(ratchet.source_findings("export const Demo = () => <p>{window.confirm('x')}</p>;")),
                         ["window.confirm"])

    def test_hardcoded_chinese_backend_errors_are_caught(self):
        for text in ("setError(\"后端请求失败，请稍后重试\");", "const message = \"服务器连接异常\";",
                     "export const Demo = () => <p>网络请求超时</p>;"):
            with self.subTest(text=text):
                self.assertEqual(rules(ratchet.source_findings(text)), ["hard-coded Chinese backend error"])

    def test_translated_errors_and_backend_output_matching_are_not_hardcoded_copy(self):
        self.assertEqual(ratchet.catalog_findings(json.dumps({"error": "后端请求失败，请稍后重试"})), [])
        self.assertEqual(ratchet.source_findings("if (text.startsWith(\"API 错误：\")) return;"), [])
        self.assertEqual(ratchet.source_findings("const words = [\"错误\", \"失败\", \"异常\"];"), [])


class ScopeTests(unittest.TestCase):
    def test_tests_mocks_css_and_files_outside_the_surface_are_skipped(self):
        root = tree({
            "web/src/Demo.test.tsx": "export const Demo = () => <p>herdr</p>;",
            "web/src/Demo.mock.tsx": "export const Demo = () => <p>herdr</p>;",
            "web/src/admin/mock.ts": "setError(\"后端请求失败\");",
            "web/src/App.css": "a { color: #112233; }",
            "web/src/Demo.tsx": "// window.confirm('x')\nexport {};\n",
            "docs/copy.md": "herdr #12345 window.confirm()",
        }, {})
        self.assertEqual(ratchet.scan(root), {})

    def test_exact_diagnostic_views_and_their_catalogs_are_allowlisted(self):
        root = tree({
            "web/src/views/chat/BotmuxMessages.tsx": "export const Raw = () => <p>botmux</p>;",
            "web/src/i18n/locales/en/chat-botmux.json": json.dumps({"raw": "botmux raw"}),
            "web/src/i18n/locales/en/settings-devmode.json": json.dumps({"title": "personad diagnostics"}),
            WEB: "export const Demo = () => <p>botmux</p>;",
            "web/src/i18n/locales/en/demo.json": json.dumps({"copy": "botmux"}),
            "web/src/i18n/locales/en/nested/chat-botmux.json": json.dumps({"copy": "botmux"}),
        }, {})
        self.assertEqual(ratchet.scan(root), {WEB: 1, "web/src/i18n/locales/en/demo.json": 1,
                                               "web/src/i18n/locales/en/nested/chat-botmux.json": 1})

    def test_count_findings_uses_the_same_json_and_source_counters(self):
        catalog = json.dumps({"copy": "herdr #12345"})
        self.assertEqual(ratchet.count_findings(catalog), len(ratchet.catalog_findings(catalog)))
        source = "window.confirm('x');"
        self.assertEqual(ratchet.count_findings(source), len(ratchet.source_findings(source)))


class RatchetTests(unittest.TestCase):
    def run_main(self, root, *args):
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            code = ratchet.main(["--root", str(root), *args])
        return code, out.getvalue(), err.getvalue()

    def test_at_the_baseline_and_a_reduced_count_pass(self):
        root = tree({WEB: "export const Demo = () => <p>herdr</p>;"}, {WEB: 1})
        self.assertEqual(ratchet.check(root, env={}), [])
        notes = []
        root = tree({WEB: "export const Demo = () => <p>plain language</p>;"}, {WEB: 1})
        self.assertEqual(ratchet.check(root, env={}, notes=notes), [])
        self.assertEqual(len(notes), 1)

    def test_a_rise_and_a_new_file_fail_with_actionable_output(self):
        root = tree({WEB: "export const Demo = () => <p>herdr Orca</p>;"}, {WEB: 1})
        code, _, err = self.run_main(root)
        self.assertEqual(code, 1)
        self.assertIn("2 everyday-copy violation(s), baseline 1", err)
        self.assertIn("plain localized copy", err)
        root = tree({WEB: "export const Demo = () => <p>herdr</p>;"}, {})
        self.assertIn(WEB, ratchet.check(root, env={})[0])

    def test_update_lowers_and_refuses_to_raise_or_add(self):
        root = tree({WEB: "export const Demo = () => <p>herdr</p>;"}, {WEB: 2, "web/src/Gone.tsx": 1})
        self.assertEqual(self.run_main(root, "--update")[0], 0)
        self.assertEqual(json.loads((root / ratchet.BASELINE_REL).read_text(encoding="utf-8")), {WEB: 1})
        (root / "web/src/New.tsx").write_text("window.confirm('x');", encoding="utf-8")
        code, _, err = self.run_main(root, "--update")
        self.assertEqual(code, 1)
        self.assertIn("refusing to raise web/src/New.tsx", err)
        self.assertEqual(json.loads((root / ratchet.BASELINE_REL).read_text(encoding="utf-8")), {WEB: 1})

    def test_a_broken_or_missing_baseline_is_not_invented(self):
        root = tree({}, None)
        self.assertIn("baseline missing", ratchet.check(root, env={})[0])
        (root / ratchet.BASELINE_REL).parent.mkdir(parents=True, exist_ok=True)
        (root / ratchet.BASELINE_REL).write_text("[]", encoding="utf-8")
        self.assertEqual(self.run_main(root)[0], 2)
        (root / ratchet.BASELINE_REL).write_text(json.dumps({ratchet.ALLOWLIST.copy().pop(): 1}), encoding="utf-8")
        self.assertEqual(self.run_main(root)[0], 2)

    def test_a_changed_file_cannot_refill_room_below_its_baseline_with_a_base(self):
        root = tree({WEB: "export const Demo = () => <p>herdr</p>;"}, {WEB: 2})
        def git(*args):
            return subprocess.run(["git", "-C", str(root), *args], check=True, capture_output=True, encoding="utf-8").stdout.strip()
        git("init", "-q", "-b", "main")
        git("config", "user.email", "t@example.com")
        git("config", "user.name", "t")
        git("add", "-A")
        git("commit", "-q", "-m", "main")
        git("update-ref", "refs/remotes/origin/main", "HEAD")
        git("checkout", "-q", "-b", "change")
        (root / WEB).write_text("export const Demo = () => <p>herdr Orca</p>;", encoding="utf-8")
        self.assertEqual(ratchet.check(root, env={}), [])  # the baseline alone still has room
        found = ratchet.check(root, base="origin/main", env={})
        self.assertEqual(len(found), 1)
        self.assertIn("1 at the merge base", found[0])

    def test_manually_added_or_raised_baseline_entries_are_rejected_with_a_base(self):
        root = tree({WEB: "export const Demo = () => <p>plain</p>;"}, {})
        def git(*args):
            return subprocess.run(["git", "-C", str(root), *args], check=True, capture_output=True, encoding="utf-8").stdout.strip()
        git("init", "-q", "-b", "main")
        git("config", "user.email", "t@example.com")
        git("config", "user.name", "t")
        git("add", "-A")
        git("commit", "-q", "-m", "main")
        git("update-ref", "refs/remotes/origin/main", "HEAD")
        git("checkout", "-q", "-b", "change")
        (root / WEB).write_text("export const Demo = () => <p>herdr</p>;", encoding="utf-8")
        (root / ratchet.BASELINE_REL).write_text(ratchet.render({WEB: 1}), encoding="utf-8")
        self.assertEqual(ratchet.check(root, env={}), [])  # the new allowance hides the violation without a base
        label = git("rev-parse", "origin/main")[:12]
        self.assertEqual(ratchet.check(root, base="origin/main", env={}),
                         ratchet.raised_against({WEB: 1}, {}, label))
        self.assertIn("baseline raises", ratchet.raised_against({WEB: 2}, {WEB: 1}, label)[0])

    def test_this_checkout_passes(self):
        self.assertEqual(ratchet.check(ROOT, env={}), [])


if __name__ == "__main__":
    unittest.main()

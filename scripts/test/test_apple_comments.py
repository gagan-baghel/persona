"""The code comments under apple/ are in English (#5055).

Runs `scripts/i18n/apple_comments.py check` on the repository, and checks its comment lexer: string literals are not
comments, paired corner brackets preserve a documentation heading or matched text, and stripping comments leaves the code.
"""
from pathlib import Path
import subprocess
import sys
import unittest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts" / "i18n"))

import apple_comments  # noqa: E402


class RepositoryTest(unittest.TestCase):
    def test_apple_comments_are_english(self):
        r = subprocess.run([sys.executable, str(ROOT / "scripts/i18n/apple_comments.py"), "check"],
                           capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stdout[-4000:] + r.stderr[-2000:])


class LexerTest(unittest.TestCase):
    def test_strings_are_not_comments(self):
        src = 'let a = "// 不是注释 /* 也不是 */"\nlet b = #"原样 // 字"#\nlet c = """\n  // 多行里的\n  """\n'
        self.assertEqual(apple_comments.problems("a.swift", src), [])

    def test_comments_inside_interpolations_and_nested_blocks(self):
        src = 'let a = "\\(x /* 中文 */)"\n/* outer /* 内层 */ still */\n'
        self.assertEqual([p.split(":")[0] for p in apple_comments.problems("a.swift", src)], ["1", "2"])

    def test_quoted_headings_are_kept(self):
        ok = '/// See spec/README.md「夹具约定」; the hub sends 「终端等你处理」.\n'
        self.assertEqual(apple_comments.problems("a.swift", ok), [])
        self.assertEqual(len(apple_comments.problems("a.swift", "// The 形象's icon\n")), 1)
        self.assertEqual(len(apple_comments.problems("a.swift", "// 日本語のコメント\n")), 1)

    def test_yaml_and_html(self):
        self.assertEqual(len(apple_comments.problems("p.yml", 'a: "# 不是" # 是注释\n')), 1)
        self.assertEqual(apple_comments.problems("p.yml", 'a: "值 # 中"\n'), [])
        self.assertEqual(len(apple_comments.problems("r.html", "<p>正文</p><!-- 注释 -->")), 1)

    def test_strip_keeps_the_code(self):
        src = 'let a = 1 // 一\n/* 二 */ let b = "// 三"\n'
        self.assertEqual(apple_comments.strip(src), 'let a = 1 \n let b = "// 三"\n')

    def test_js_single_quoted_and_template_literals(self):
        src = (
            "const u = 'https://example.com';\n"
            "const a = '// 中文';\n"
            "const b = `prefix // 中文 ${x /* 中文注释 */} ${y ? '// 假' : `// 假`}`;\n"
        )
        self.assertEqual([p.split(":")[0] for p in apple_comments.problems("a.js", src)], ["3"])
        self.assertEqual(apple_comments.problems("a.ts", "const s: string = '// 中文';\n"), [])
        self.assertEqual(
            apple_comments.strip("const u = 'https://example.com'; // 中文\n", "a.js"),
            "const u = 'https://example.com'; \n",
        )

    def test_escaped_c_char_literals(self):
        self.assertEqual([p.split(":")[0] for p in apple_comments.problems("a.m", 'char q = \'\\"\'; // 中文\n')], ["1"])
        self.assertEqual([p.split(":")[0] for p in apple_comments.problems("a.c", "char s = '\\''; // 中文\n")], ["1"])
        self.assertEqual(apple_comments.strip('char q = \'\\"\'; // 中文\n', "a.m"), 'char q = \'\\"\'; \n')

    def test_escaped_quotes_in_hash_comments(self):
        self.assertEqual(apple_comments.problems("p.sh", 'msg="escaped \\" # 中文"\n'), [])
        self.assertEqual(
            apple_comments.strip('msg="escaped \\" # ok" # 中文\n', "p.sh"),
            'msg="escaped \\" # ok" \n',
        )
        self.assertEqual([p.split(":")[0] for p in apple_comments.problems("p.sh", 'msg="escaped \\"" # 中文\n')], ["1"])
        self.assertEqual([p.split(":")[0] for p in apple_comments.problems("p.yml", 'msg: "trail \\\\" # 中文\n')], ["1"])
        self.assertEqual(apple_comments.problems("p.py", "msg = 'it\\'s # 中文'\n"), [])
        self.assertEqual(apple_comments.problems("p.yml", "msg: 'it''s # 中文'\n"), [])

    def test_js_regex_literals_do_not_hide_comments_or_corrupt_strip(self):
        src = (
            "const a = /\\/\\*/; // 中文一\n"
            "const b = /[/*]/; // 中文二\n"
            "const c = /https?:\\/\\//; // 中文三\n"
            "const d = /'/; // 中文四\n"
            "const q = a / b; // 中文五\n"
        )
        self.assertEqual([p.split(":")[0] for p in apple_comments.problems("a.js", src)], ["1", "2", "3", "4", "5"])
        self.assertEqual(
            apple_comments.strip("const c = /https?:\\/\\//; // 中文\nconst a = /\\/\\*/; // 注释\n", "a.ts"),
            "const c = /https?:\\/\\//; \nconst a = /\\/\\*/; \n",
        )

    def test_python_multiline_strings_and_non_spaced_comments(self):
        doc = 'doc = """\n# 中文标题\n"""\n'
        self.assertEqual(apple_comments.problems("p.py", doc), [])
        self.assertEqual(apple_comments.strip(doc, "p.py"), doc)
        src = "x = '''a\nb''' # 中文注释\ny = 1# 无空格注释\n"
        self.assertEqual([p.split(":")[0] for p in apple_comments.problems("p.py", src)], ["2", "3"])
        self.assertEqual(apple_comments.strip(src, "p.py"), "x = '''a\nb''' \ny = 1\n")

    def test_yaml_plain_scalar_apostrophes_and_quotes_do_not_hide_comments(self):
        src = "description: don't break # 中文注释\nnote: 5\" screen # 屏幕说明\n"
        self.assertEqual([p.split(":")[0] for p in apple_comments.problems("p.yml", src)], ["1", "2"])
        self.assertEqual(apple_comments.strip(src, "p.yml"), "description: don't break \nnote: 5\" screen \n")


if __name__ == "__main__":
    unittest.main()

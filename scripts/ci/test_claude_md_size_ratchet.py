"""CLAUDE.md's length and the cross-module pitfall shortlist can stay or fall, never rise (#22564).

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
import claude_md_size_ratchet as ratchet

ROOT = Path(__file__).resolve().parents[2]
PITFALLS = """# Common pitfalls

## Most common pitfalls

- one
  continued
- two
* three

### Not counted below a sub-heading? Still the same section
- four

## Next section
- not counted
"""


def tree(claude_lines=3, pitfalls=PITFALLS, baseline=None):
    root = Path(tempfile.mkdtemp(prefix="claude-md-size-ratchet-"))
    (root / "CLAUDE.md").write_text("".join("line {0}\n".format(n) for n in range(claude_lines)), encoding="utf-8")
    if pitfalls is not None:
        (root / "docs/lessons").mkdir(parents=True)
        (root / ratchet.PITFALLS_DOC).write_text(pitfalls, encoding="utf-8")
    if baseline is not None:
        (root / "scripts/ci").mkdir(parents=True)
        (root / ratchet.BASELINE_REL).write_text(json.dumps(baseline), encoding="utf-8")
    return root


def counts(lines, bullets):
    return {ratchet.LINES_KEY: lines, ratchet.PITFALLS_KEY: bullets}


class CountTests(unittest.TestCase):
    def test_top_level_bullets_of_the_section_count(self):
        self.assertEqual(ratchet.pitfall_bullets(PITFALLS), 4)

    def test_a_missing_heading_cannot_run(self):
        with self.assertRaises(ratchet.SizeError):
            ratchet.pitfall_bullets("# Pitfalls\n- one\n")

    def test_fenced_code_blocks_do_not_end_section_or_count_as_bullets(self):
        doc = """# Common pitfalls

```markdown
## Most common pitfalls
- example bullet before the real section
```

## Most common pitfalls

- first pitfall:
  ```bash
# shell comment must not terminate the section
- not a bullet
* also not a bullet
+ still not a bullet
  ```
- second pitfall:
  ~~~yaml
# another comment inside a tilde fence
- yaml item
  ~~~
- third pitfall:
  ```inline``` is a code span, not a fence
````markdown
```
# comment inside longer fence
- inner bullet
````
- fourth pitfall

## Next section
- outside
"""
        self.assertEqual(ratchet.pitfall_bullets(doc), 4)

    def test_hash_comment_inside_fence_does_not_bypass_ratchet(self):
        doc = """# Common pitfalls

## Most common pitfalls

- first pitfall
```sh
# shell comment at column 0
- flag example
```
- second pitfall
- third pitfall
"""
        self.assertEqual(ratchet.pitfall_bullets(doc), 3)


class CheckTests(unittest.TestCase):
    def run_main(self, root, *args):
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            code = ratchet.main(["--root", str(root), *args])
        return code, out.getvalue(), err.getvalue()

    def test_at_the_baseline_passes(self):
        self.assertEqual(self.run_main(tree(3, baseline=counts(3, 4)))[0], 0)

    def test_a_longer_claude_md_fails(self):
        code, _, err = self.run_main(tree(4, baseline=counts(3, 4)))
        self.assertEqual(code, 1)
        self.assertIn("CLAUDE.md lines: 4, baseline 3", err)

    def test_a_new_pitfall_bullet_fails(self):
        code, _, err = self.run_main(tree(3, PITFALLS.replace("- two", "- two\n- new"), counts(3, 4)))
        self.assertEqual(code, 1)
        self.assertIn("bullets: 5, baseline 4", err)

    def test_a_fall_passes_with_a_notice_and_update_lowers_but_never_raises(self):
        root = tree(2, baseline=counts(3, 4))
        code, out, _ = self.run_main(root)
        self.assertEqual(code, 0)
        self.assertIn("under the baseline", out)
        self.assertEqual(self.run_main(root, "--update")[0], 0)
        self.assertEqual(json.loads((root / ratchet.BASELINE_REL).read_text(encoding="utf-8")), counts(2, 4))
        (root / "CLAUDE.md").write_text("a\nb\nc\n", encoding="utf-8")
        code, _, err = self.run_main(root, "--update")
        self.assertEqual(code, 1)
        self.assertIn("refusing to raise CLAUDE.md lines from 2 to 3", err)

    def test_a_broken_baseline_or_tree_cannot_run(self):
        self.assertEqual(self.run_main(tree(3, baseline={ratchet.LINES_KEY: 3}))[0], 2)
        self.assertEqual(self.run_main(tree(3, baseline=counts(3, -1)))[0], 2)
        self.assertEqual(self.run_main(tree(3, pitfalls=None, baseline=counts(3, 4)))[0], 2)

    def test_this_checkout_passes(self):
        self.assertEqual(ratchet.check(ROOT), [])


if __name__ == "__main__":
    unittest.main()

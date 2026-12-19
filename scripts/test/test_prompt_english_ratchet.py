import importlib.util
from pathlib import Path
import tempfile
import subprocess
import json
import os
import sys
import unittest

ROOT = Path(__file__).resolve().parents[2]
SOURCE = ROOT / "scripts" / "ci" / "prompt_english_ratchet.py"
HELPER = SOURCE.parent / "ratchet_base.py"  # the ratchet imports it from its own directory


def install(script):
    """Copy the ratchet and the helper it imports to script's place in a fixture repository."""
    script.parent.mkdir(parents=True, exist_ok=True)
    script.write_text(SOURCE.read_text())
    (script.parent / HELPER.name).write_text(HELPER.read_text())


def git(root, *args):
    subprocess.run(["git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com",
                    "-c", "core.hooksPath=/dev/null", "-c", "commit.gpgSign=false", *args],
                   cwd=root, check=True, capture_output=True, timeout=60)


class PromptEnglishRatchetTests(unittest.TestCase):
    def setUp(self):
        spec = importlib.util.spec_from_file_location("prompt_english_ratchet", SOURCE)
        self.ratchet = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.ratchet)

    def scan(self, files):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory) / "server/internal/prompts"
            for name, text in files.items():
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(text)
            return self.ratchet.scan_prompts(root.parents[2])

    def test_scan_tracks_every_cjk_prompt_including_language_branches(self):
        got = self.scan({
            "agents/plain.md": "English instructions",
            "agents/old.md": "用中文写",
            "agents/localized.md": '{{if .Language}}Write in {{.Language}}{{else}}用中文写{{end}}',
            "kb/one.md": "日本語の説明",
            "kb/notes.txt": "中文不在 .md 里",
        })
        self.assertEqual(got, {
            "agents": ["agents/localized.md", "agents/old.md"],
            "kb": ["kb/one.md"],
        })

    def test_builtin_skills_allow_no_cjk(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "server/internal/assistantskills/builtin/good").mkdir(parents=True)
            (root / "server/internal/assistantskills/builtin/good/SKILL.md").write_text("# Good\n")
            (root / "server/internal/assistantskills/builtin/bad").mkdir(parents=True)
            (root / "server/internal/assistantskills/builtin/bad/SKILL.md").write_text("# 坏\n")
            got = self.ratchet.scan_skills(root)
        self.assertEqual(got, ["server/internal/assistantskills/builtin/bad/SKILL.md"])

    def test_baseline_counts_and_paths_are_checked(self):
        with self.assertRaises(ValueError):
            self.ratchet.decode_baseline({"agents": {"count": 2, "files": ["agents/a.md"]}})
        with self.assertRaises(ValueError):
            self.ratchet.decode_baseline({"agents": {"count": 1, "files": ["other/a.md"]}})
        with self.assertRaises(ValueError):
            self.ratchet.decode_baseline({"agents": {"count": 1, "files": ["agents/a.txt"]}})

    def test_same_count_cannot_hide_a_new_file(self):
        old = {"agents": ["agents/old.md"]}
        new = {"agents": ["agents/new.md"]}
        self.assertTrue(self.ratchet.increases(new, old))
        with self.assertRaises(ValueError):
            self.ratchet.lowered(new, old)

    def test_update_only_lowers(self):
        old = {"agents": ["agents/a.md", "agents/b.md"]}
        new = {"agents": ["agents/a.md"]}
        self.assertEqual(self.ratchet.lowered(new, old), new)
        with self.assertRaises(ValueError):
            self.ratchet.lowered({"agents": ["agents/c.md"]}, old)


class PromptEnglishRatchetCliTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix="prompt-english-")
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.script = self.root / "scripts/ci/prompt_english_ratchet.py"
        install(self.script)
        self.prompts = self.root / "server/internal/prompts/agents"
        self.skills = self.root / "server/internal/assistantskills/builtin/example"
        self.prompts.mkdir(parents=True)
        self.skills.mkdir(parents=True)
        (self.prompts / "old.md").write_text("用中文写")
        (self.skills / "SKILL.md").write_text("# Example\n\nEnglish.\n")
        self.baseline = self.root / "scripts/ci/prompt_english_baseline.json"
        self.baseline.write_text(json.dumps({"agents": {"count": 1, "files": ["agents/old.md"]}}))
        git(self.root, "init", "-q", "-b", "main")
        git(self.root, "add", ".")
        git(self.root, "commit", "-q", "-m", "baseline")
        self.env = {key: value for key, value in os.environ.items()
                    if key not in ("PERSONA_CI_SOURCE_ROOT", "CI_BASE_SHA")}

    def run_ratchet(self, *args):
        return subprocess.run([sys.executable, str(self.script), "--base", "main", *args], cwd=self.root,
                              env=self.env, capture_output=True, text=True, timeout=120)

    def test_a_new_cjk_prompt_fails_even_with_a_language_branch(self):
        (self.prompts / "new.md").write_text('{{if .Language}}Write in {{.Language}}{{else}}用中文写{{end}}')
        result = self.run_ratchet()
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertIn("new CJK-bearing prompts: agents/new.md", result.stdout)

    def test_a_cjk_builtin_skill_fails(self):
        (self.skills / "SKILL.md").write_text("# 示例\n")
        result = self.run_ratchet()
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertIn("built-in skills are English only", result.stdout)

    def test_update_lowers_the_baseline_and_refuses_a_raise(self):
        (self.prompts / "old.md").write_text("English instructions")
        self.assertEqual(self.run_ratchet("--update").returncode, 0)
        self.assertEqual(json.loads(self.baseline.read_text()), {})
        git(self.root, "commit", "-q", "-am", "clean the prompt")
        (self.prompts / "new.md").write_text("用中文写")
        self.assertEqual(self.run_ratchet("--update").returncode, 1)
        self.assertEqual(json.loads(self.baseline.read_text()), {})

    def test_editing_the_baseline_cannot_raise_it(self):
        (self.prompts / "new.md").write_text("用中文写")
        self.baseline.write_text(json.dumps({"agents": {"count": 2, "files": ["agents/new.md", "agents/old.md"]}}))
        result = self.run_ratchet()
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertIn("new CJK-bearing prompts: agents/new.md", result.stdout)

    def test_a_missing_baseline_is_not_created_by_update(self):
        self.baseline.unlink()
        result = self.run_ratchet("--update")
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertIn("baseline missing", result.stdout)
        self.assertFalse(self.baseline.exists())

    def test_a_prompt_cleaned_at_the_merge_base_may_not_gain_cjk(self):
        (self.prompts / "old.md").write_text("English instructions")
        self.baseline.write_text(json.dumps({"agents": {"count": 1, "files": ["agents/old.md"]}}))
        git(self.root, "add", ".")
        git(self.root, "commit", "-q", "-m", "clean it")
        git(self.root, "checkout", "-q", "-b", "change")
        (self.prompts / "old.md").write_text("用中文写")
        git(self.root, "commit", "-q", "-am", "regress")
        result = self.run_ratchet()
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertIn("prompts the merge base had cleaned gained CJK again: agents/old.md", result.stdout)


class PromptEnglishRatchetWiringTests(unittest.TestCase):
    def test_the_ratchet_is_wired_into_the_guards_and_baseline_tools(self):
        guards = (ROOT / "scripts/ci/guards.sh").read_text()
        lower = (ROOT / "scripts/ci/lower_baselines.py").read_text()
        check_fast = (ROOT / "scripts/ci/check_fast_map.py").read_text()
        self.assertIn("python3 scripts/ci/prompt_english_ratchet.py", guards)
        self.assertIn("prompt_english_ratchet.py", lower)
        self.assertIn("prompt_english_ratchet.py", check_fast)
        self.assertIn("scripts/test/test_prompt_english_ratchet.py", check_fast)


if __name__ == "__main__":
    unittest.main()

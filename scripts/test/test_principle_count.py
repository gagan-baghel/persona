"""Every stated count of the product design principles matches docs/design/PRINCIPLES.md (#22564).

PRINCIPLES.md numbers its principles as `## N. Title` headings. Any tracked Markdown file (docs, CLAUDE.md files,
Agent definitions, skills, the PR template) may restate how many there are ("the seven principles",
"`docs/design/PRINCIPLES.md` 1 to 7"); when a principle is added or removed those copies go stale
(.claude/agents/frontend-motion.md once said "six"). This counts the headings and fails
on any whole-set claim that disagrees:

- "the/these <number> [product] [design] principles", the number in words or digits, must equal the count;
- "PRINCIPLES.md 1 to N" (also "1-N", "1–N"), the checklist form naming every principle, must end at the count;
- any "PRINCIPLES 1 to N" range must not end past it. A shorter range there names a subset ("PRINCIPLES 1 to 3").

Point-in-time records under docs/archive keep the count of their day.
"""
import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
PRINCIPLES = "docs/design/PRINCIPLES.md"
HEADING = re.compile(r"^##\s+(\d+)\.\s+\S", re.M)
WORDS = {word: number for number, word in enumerate(
    "zero one two three four five six seven eight nine ten eleven twelve".split())}
NUMBER = r"(\d+|" + "|".join(WORDS) + r")"
STATED = re.compile(r"\b(?:the|these)\s+" + NUMBER + r"\s+(?:product\s+)?(?:design\s+)?principles\b", re.I)
RANGE = re.compile(r"PRINCIPLES(\.md)?`?\s*(?:principles\s+)?1\s*(?:to|-|–)\s*(\d+)\b")
SOURCES = ("*.md",)  # a git pathspec: every tracked Markdown file at any depth, .claude/ and .github/ included
# A git hook exports where its repository is; the throwaway repository below must not write there.
ENV = {key: value for key, value in os.environ.items() if not key.startswith("GIT_")}


def principle_count(root=ROOT):
    numbers = [int(n) for n in HEADING.findall((Path(root) / PRINCIPLES).read_text(encoding="utf-8"))]
    if numbers != list(range(1, len(numbers) + 1)):
        raise ValueError(f"{PRINCIPLES}: principle headings are not numbered 1 to N: {numbers}")
    return len(numbers)


def as_number(token):
    return int(token) if token.isdigit() else WORDS[token.lower()]


def line_problems(line, count):
    found = []
    for match in STATED.finditer(line):
        if as_number(match.group(1)) != count:
            found.append(f"says {match.group(0)!r}, {PRINCIPLES} has {count}")
    for match in RANGE.finditer(line):
        end = int(match.group(2))
        if end > count or (match.group(1) and end != count):
            found.append(f"says {match.group(0)!r}, {PRINCIPLES} has {count}")
    return found


def sources(root=ROOT):
    listed = subprocess.run(["git", "ls-files", "-z", "--", *SOURCES], cwd=root, check=True, capture_output=True,
                            text=True).stdout
    return sorted(name for name in listed.split("\0")
                  if name and not name.startswith("docs/archive/") and name != PRINCIPLES and (Path(root) / name).is_file())


def problems(root=ROOT):
    count = principle_count(root)
    found = []
    for name in sources(root):
        for number, line in enumerate((Path(root) / name).read_text(encoding="utf-8", errors="replace").splitlines(), 1):
            found += [f"{name}:{number}: {problem}" for problem in line_problems(line, count)]
    return found


class PrincipleCountTests(unittest.TestCase):
    def test_this_checkout_agrees_with_principles_md(self):
        self.assertEqual([], problems(), "update the stated count of principles to match " + PRINCIPLES)

    def test_principles_md_is_numbered_from_one(self):
        self.assertGreater(principle_count(), 0)

    def test_matching_claims_pass(self):
        for line in ("These seven principles decide product questions.",
                     "`docs/design/PRINCIPLES.md` holds the seven product principles",
                     "the 7 design principles", "PRINCIPLES.md 1 to 7", "`docs/design/PRINCIPLES.md` 1 to 7, each marked",
                     "which is right under PRINCIPLES 1 to 3", "principles 1–4 and 6", "two principles conflict"):
            with self.subTest(line=line):
                self.assertEqual([], line_problems(line, 7))

    def test_stale_claims_fail(self):
        for line in ("Read the six principles first.", "These eight product principles", "PRINCIPLES.md 1 to 6",
                     "`docs/design/PRINCIPLES.md` 1–6", "under PRINCIPLES 1 to 8"):
            with self.subTest(line=line):
                self.assertEqual(1, len(line_problems(line, 7)))

    def test_a_tree_with_a_stale_agent_fails(self):
        with tempfile.TemporaryDirectory(prefix="principle-count-") as directory:
            root = Path(directory)
            files = {PRINCIPLES: "# Principles\n\n## 1. A\n\n## 2. B\n\n## Cases\n",
                     ".claude/agents/ui.md": "Follow the three principles.\n",
                     "docs/archive/old.md": "Follow the three principles.\n", "CLAUDE.md": "The two principles.\n"}
            for name, text in files.items():
                (root / name).parent.mkdir(parents=True, exist_ok=True)
                (root / name).write_text(text, encoding="utf-8")
            for command in (["git", "init", "-q"], ["git", "add", "-A"]):
                subprocess.run(command, cwd=root, env=ENV, check=True, capture_output=True)
            self.assertEqual([".claude/agents/ui.md:1: says 'the three principles', docs/design/PRINCIPLES.md has 2"],
                             problems(root))


if __name__ == "__main__":
    unittest.main()

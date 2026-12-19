"""Each AGENTS.md links to the CLAUDE.md in its own directory (#12723, #31805).

Read the Git index so the same checks work on systems without symlink support. With core.symlinks off,
the checkout holds a plain file containing the target name while Git still records the symlink.
"""
from pathlib import Path, PurePosixPath
import os
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
LINK = "AGENTS.md"
TARGET = "CLAUDE.md"
SYMLINK = "120000"
REGULAR = "100644"
FIX = f"make it the symlink again: ln -sf {TARGET} {LINK} && git add {LINK}"
# A git hook exports where its repository is; the throwaway repositories below must not write there.
GIT_LOCATION = ("GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
                "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_COMMON_DIR")
ENV = {key: value for key, value in os.environ.items() if key not in GIT_LOCATION}


def git(root, *args, data=None):
    return subprocess.run(["git", *args], cwd=root, env=ENV, input=data, check=True, capture_output=True,
                          timeout=30).stdout


def index_entries(root):
    """Read the mode and blob of each guide. All stages of a conflict are nonzero."""
    entries = {}
    listing = git(root, "ls-files", "-s", "-z", "--", f":(glob)**/{LINK}", f":(glob)**/{TARGET}")
    for record in listing.decode("utf-8", "surrogateescape").split("\0"):
        if record:
            meta, name = record.split("\t", 1)
            mode, blob, stage = meta.split()
            entries[PurePosixPath(name)] = (mode, blob) if stage == "0" else ("unmerged", None)
    return entries


def problems(root=ROOT):
    """Require the root pair and check every directory where either guide is tracked."""
    found = []
    entries = index_entries(root)
    directories = {path.parent for path in entries}
    directories.add(PurePosixPath("."))
    for directory in sorted(directories):
        link, target = directory / LINK, directory / TARGET
        fix = f"from {directory}, {FIX}" if directory.parts else FIX
        mode, blob = entries.get(link, (None, None))
        if mode is None:
            found.append(f"{link} is not tracked: {fix}")
        elif mode == "unmerged":
            found.append(f"{link} is unmerged: {fix}")
        elif mode != SYMLINK:
            found.append(f"{link} is recorded with mode {mode}, not as a symlink ({SYMLINK}): {fix}")
        else:
            dest = git(root, "cat-file", "-p", blob)
            if dest != TARGET.encode():
                found.append(f"{link} points to {dest.decode('utf-8', 'replace')!r}, not exactly {TARGET!r}: {fix}")

        mode, blob = entries.get(target, (None, None))
        if mode != REGULAR:
            found.append(f"{target} is not tracked as a regular file ({REGULAR}), so {link} points at no rules")
        elif directory.parts:
            # The existing server domain guide is 48 lines. The root has its own size ratchet.
            limit = 48 if directory == PurePosixPath("server/internal") else 40
            lines = len(git(root, "cat-file", "-p", blob).splitlines())
            if lines > limit:
                found.append(f"{target} has {lines} lines, limit {limit}. Move details to the topic docs.")
    return found


class AgentsMdTests(unittest.TestCase):
    def test_agents_md_is_a_symlink_to_claude_md(self):
        self.assertEqual([], problems())

    def record(self, root, path, mode, text):
        """Put path into root's index with this mode and text, whatever the working tree holds (so a symlink needs
        no filesystem support)."""
        blob = git(root, "hash-object", "-w", "--stdin", data=text.encode()).decode().strip()
        git(root, "update-index", "--add", "--cacheinfo", f"{mode},{blob},{path}")

    def repository(self, link=None, target=(REGULAR, "# Rules\n")):
        """A throwaway repository whose index holds CLAUDE.md and AGENTS.md as given ((mode, text), None for none)."""
        directory = tempfile.TemporaryDirectory(prefix="agents-md-")
        self.addCleanup(directory.cleanup)
        root = Path(directory.name)
        git(root, "init", "-q")
        if target:
            self.record(root, TARGET, *target)
            (root / TARGET).write_text(target[1])
        if link:
            self.record(root, LINK, *link)
        return root

    def test_a_checkout_without_symlinks_still_passes(self):
        root = self.repository(link=(SYMLINK, TARGET))
        # What git writes when it cannot make a symlink: a plain file holding the target's name.
        (root / LINK).write_text(TARGET)
        self.assertEqual([], problems(root))

    def test_nested_guides_need_their_own_pair_in_both_directions(self):
        root = self.repository(link=(SYMLINK, TARGET))
        self.record(root, "one/deep/CLAUDE.md", REGULAR, "# Rules\n")
        self.record(root, "two/AGENTS.md", SYMLINK, TARGET)
        found = problems(root)
        self.assertEqual(2, len(found), found)
        self.assertIn("one/deep/AGENTS.md is not tracked", found[0])
        self.assertIn("two/CLAUDE.md is not tracked", found[1])

    def test_nested_guides_must_link_locally_and_stay_short(self):
        root = self.repository(link=(SYMLINK, TARGET))
        self.record(root, "sub/CLAUDE.md", REGULAR, "line\n" * 40)
        self.record(root, "sub/AGENTS.md", SYMLINK, "../CLAUDE.md")
        self.assertIn("sub/AGENTS.md points to", problems(root)[0])
        self.record(root, "sub/AGENTS.md", SYMLINK, TARGET)
        self.assertEqual([], problems(root))
        self.record(root, "sub/CLAUDE.md", REGULAR, "line\n" * 41)
        self.assertIn("sub/CLAUDE.md has 41 lines", problems(root)[0])

    def test_a_copy_another_target_or_no_link_is_caught(self):
        cases = {
            "a copy": ((REGULAR, "# Rules\n"), "not as a symlink"),
            "an executable file": (("100755", TARGET), "not as a symlink"),
            "a path to it": ((SYMLINK, "./" + TARGET), "not exactly"),
            "a trailing newline": ((SYMLINK, TARGET + "\n"), "not exactly"),
            "another doc": ((SYMLINK, "docs/README.md"), "not exactly"),
            "no AGENTS.md": (None, "not tracked"),
        }
        for name, (link, message) in cases.items():
            with self.subTest(name):
                found = problems(self.repository(link=link))
                self.assertEqual(1, len(found), found)
                self.assertIn(message, found[0])

    def test_an_unmerged_link_is_caught(self):
        root = self.repository()
        blob = git(root, "hash-object", "-w", "--stdin", data=TARGET.encode()).decode().strip()
        git(root, "update-index", "--index-info",
            data="".join(f"{SYMLINK} {blob} {stage}\t{LINK}\n" for stage in (1, 2, 3)).encode())
        self.assertEqual([f"{LINK} is unmerged: {FIX}"], problems(root))

    def test_a_link_to_a_missing_or_linked_claude_md_is_caught(self):
        for name, target in (("no CLAUDE.md", None), ("CLAUDE.md a symlink", (SYMLINK, "docs/README.md"))):
            with self.subTest(name):
                found = problems(self.repository(link=(SYMLINK, TARGET), target=target))
                self.assertEqual(1, len(found), found)
                self.assertIn(f"{TARGET} is not tracked as a regular file", found[0])


if __name__ == "__main__":
    unittest.main()

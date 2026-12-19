#!/usr/bin/env python3
"""Fail when a web source file grows its hard-coded design values (#22564).

The web takes colors, corner radii, shadows and motion from its tokens (web/src/styles.css and the theme files named
in TOKEN_FILES; docs/design/DESIGN_SYSTEM.md section 2). This counts, per file under web/src (tests excluded, the
token files themselves exempt), each kind of value written past them:

  hex      a hex color literal (`#1f6feb`, `#fff`; comments and four-digit issue numbers are not counted)
  radius   an arbitrary Tailwind radius (`rounded-[7px]`, `rounded-tl-[10px]`); use `rounded-card` / `rounded-control`
  shadow   an arbitrary Tailwind shadow (`shadow-[0_0_0_1px_var(--accent)]`); use a `--shadow-*` token
  motion   an arbitrary Tailwind duration, delay, easing or animation (`duration-[400ms]`, `animate-[fade-in_220ms…]`)
  sticky   a class list with both `sticky` and `overflow-hidden`: an `overflow-hidden` box is the scroll container a
           sticky child sticks to, so it never sticks; clip with `overflow-clip` (docs/lessons/web.md, #2017)

The committed counts (scripts/ci/web_token_baseline.json, category -> file -> count) may stay or go down, never up,
and a file with no entry starts at zero, so a new file cannot add one. A file under its baseline passes with a notice:
lowering it is tidying anyone can do, with --update here or scripts/ci/lower_baselines.py for every count ratchet
(docs/operations/testing.md, "Count ratchets"). --update rewrites the baseline downward and drops what no longer has
any; it refuses to raise a count, lets a file with no entry take only what left other files of the same category in
the change (a split or a move), and will not create a baseline.

The engine (Ratchet) is shared with scripts/ci/web_e2e_wait_ratchet.py.
"""
import argparse
import json
from pathlib import Path
import re
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
import ratchet_base  # noqa: E402

ROOT = ratchet_base.source_root(__file__)

_BLOCK_COMMENT = re.compile(r"/\*.*?\*/", re.S)
_LINE_COMMENT = re.compile(r"(?m)(^|[\s;{}(,])//.*$")
_STRING = re.compile(r"""(["'`])(?:(?!\1)[^\\\n]|\\.)*\1""")


def strip_comments(text):
    """text without /* */ and // comments (a // right after a word character, as in a URL, is kept)."""
    text = _BLOCK_COMMENT.sub(lambda match: "\n" * match.group(0).count("\n"), text)
    return _LINE_COMMENT.sub(r"\1", text)


def count_regex(pattern, comments=True):
    """A counter: matches of pattern, in the text with its comments stripped unless comments is true."""
    def count(text):
        return len(pattern.findall(text if comments else strip_comments(text)))
    return count


def _sticky_overflow(text):
    return sum(1 for match in _STRING.finditer(strip_comments(text))
               if re.search(r"(?<![\w-])sticky(?![\w-])", match.group(0))
               and re.search(r"(?<![\w-])overflow-hidden(?![\w-])", match.group(0)))


class Category:
    def __init__(self, key, what, fix, count):
        self.key, self.what, self.fix, self.count = key, what, fix, count


class RatchetError(Exception):
    """The check could not be run (broken baseline)."""


class Ratchet:
    """Per-category, per-file counts held to a committed baseline that may only fall."""

    def __init__(self, name, baseline_rel, categories, covers, roots):
        self.name, self.baseline_rel, self.covers, self.roots = name, baseline_rel, covers, roots
        self.categories = {category.key: category for category in categories}

    def counts(self, text):
        return {key: category.count(text) for key, category in self.categories.items()}

    def scan(self, root):
        """category -> repo-relative path -> positive count."""
        root = Path(root)
        found = {key: {} for key in self.categories}
        for top in self.roots:
            base = root / top
            if not base.is_dir():
                continue
            for path in sorted(base.rglob("*")):
                rel = path.relative_to(root).as_posix()
                if not path.is_file() or not self.covers(rel):
                    continue
                for key, count in self.counts(path.read_text(encoding="utf-8", errors="replace")).items():
                    if count:
                        found[key][rel] = count
        return found

    def render(self, counts):
        kept = {key: {path: n for path, n in sorted(counts.get(key, {}).items()) if n > 0} for key in self.categories}
        return json.dumps(kept, indent=1, sort_keys=True) + "\n"

    def parse_baseline(self, text, label):
        try:
            data = json.loads(text)
        except json.JSONDecodeError as error:
            raise RatchetError("{0}: {1} is not valid JSON ({2})".format(self.name, label, error.msg))
        if not isinstance(data, dict):
            raise RatchetError("{0}: {1} must be a JSON object of category to file to count".format(self.name, label))
        counts = {key: {} for key in self.categories}
        for key, files in data.items():
            if key not in self.categories:
                raise RatchetError("{0}: {1} has an unknown category {2!r}".format(self.name, label, key))
            if not isinstance(files, dict):
                raise RatchetError("{0}: {1} category {2} must map files to counts".format(self.name, label, key))
            for path, value in files.items():
                if not isinstance(path, str) or not self.covers(path):
                    raise RatchetError("{0}: {1} has a file the check does not count: {2!r}".format(self.name, label, path))
                if isinstance(value, bool) or not isinstance(value, int) or value < 0:
                    raise RatchetError("{0}: {1} count for {2} {3} must be a non-negative integer".format(
                        self.name, label, key, path))
                if value > 0:
                    counts[key][path] = value
        return counts

    def violations(self, actual, baseline):
        found = []
        for key, category in self.categories.items():
            allowed = baseline.get(key, {})
            for path, got in sorted(actual.get(key, {}).items()):
                if got > allowed.get(path, 0):
                    found.append("{0}: {1} {2}, baseline {3}; {4}".format(
                        path, got, category.what, allowed.get(path, 0), category.fix))
        return found

    def lowerable(self, actual, baseline):
        return ["{0}: {1} {2}, baseline {3}".format(path, actual.get(key, {}).get(path, 0), self.categories[key].what, n)
                for key in self.categories for path, n in sorted(baseline.get(key, {}).items())
                if actual.get(key, {}).get(path, 0) < n]

    def plan_update(self, old, actual):
        """The lowered baseline, or (None, refusals). Per category, a new file may take only what others lost."""
        refusals, planned = [], {}
        for key, category in self.categories.items():
            was, now = old.get(key, {}), actual.get(key, {})
            pool = sum(max(0, n - now.get(path, 0)) for path, n in was.items())
            for path in sorted(now):
                got, allowed = now[path], was.get(path, 0)
                if got <= allowed:
                    continue
                if allowed:
                    refusals.append("{0}: refusing to raise {1} {2} from {3} to {4}".format(
                        self.name, path, category.what, allowed, got))
                elif got <= pool:
                    pool -= got
                else:
                    refusals.append("{0}: refusing to add {1} with {2} {3}; only {4} left other files in this change"
                                    .format(self.name, path, got, category.what, pool))
            planned[key] = {path: n for path, n in now.items() if n > 0}
        return (None, refusals) if refusals else (planned, [])

    def baseline_path(self, root):
        return Path(root) / self.baseline_rel

    def check(self, root, notes=None):
        path = self.baseline_path(root)
        if not path.is_file():
            return ["{0}: baseline missing ({1}); refusing to invent counts".format(self.name, self.baseline_rel)]
        actual, baseline = self.scan(root), self.parse_baseline(path.read_text(encoding="utf-8"), self.baseline_rel)
        if notes is not None:
            notes.extend(self.lowerable(actual, baseline))
        return self.violations(actual, baseline)

    def update(self, root):
        path = self.baseline_path(root)
        if not path.is_file():
            raise RatchetError("{0}: no baseline at {1}; refusing to create one".format(self.name, self.baseline_rel))
        planned, refusals = self.plan_update(self.parse_baseline(path.read_text(encoding="utf-8"), self.baseline_rel),
                                             self.scan(root))
        if refusals:
            return refusals
        rendered = self.render(planned)
        if path.read_text(encoding="utf-8") != rendered:
            path.write_text(rendered, encoding="utf-8")
            print("{0}: lowered the baseline".format(self.name))
        else:
            print("{0}: baseline already matches".format(self.name))
        return []

    def main(self, argv, script, description):
        parser = argparse.ArgumentParser(description=description)
        parser.add_argument("--root", default=str(ROOT), help="repository root (default: this checkout)")
        parser.add_argument("--update", action="store_true", help="lower the baseline; refuses to raise or to add a file")
        parser.add_argument("--init", action="store_true", help="write the first baseline from the tree (only when none exists)")
        args = parser.parse_args(argv)
        try:
            if args.init:
                path = self.baseline_path(args.root)
                if path.exists():
                    raise RatchetError("{0}: {1} exists; use --update".format(self.name, self.baseline_rel))
                path.write_text(self.render(self.scan(args.root)), encoding="utf-8")
                print("{0}: wrote the first baseline".format(self.name))
                return 0
            notes = []
            problems = self.update(args.root) if args.update else self.check(args.root, notes=notes)
        except RatchetError as error:
            print(error, file=sys.stderr)
            return 2
        if problems:
            print("\n".join(problems), file=sys.stderr)
            return 1
        if not args.update:
            ratchet_base.print_notice(self.name, notes, "python3 " + script + " --update")
            baseline = self.parse_baseline(self.baseline_path(args.root).read_text(encoding="utf-8"), self.baseline_rel)
            print("{0}: {1} in the baseline, none above it".format(self.name, ", ".join(
                "{0} {1}".format(sum(baseline[key].values()), key) for key in self.categories)))
        return 0


SOURCE = "web/src"
SUFFIXES = (".ts", ".tsx", ".css")
# Where the tokens are defined: values here are the tokens, not uses past them.
TOKEN_FILES = frozenset({
    "web/src/styles.css",
    "web/src/ui/look.ts",
    "web/src/ui/share-tokens.css",
    "web/src/ui/share-tokens.ts",
    "web/src/views/theme.ts",
})
BASELINE_REL = "scripts/ci/web_token_baseline.json"

CATEGORIES = (
    Category("hex", "hex color literal(s)",
             "use a color token from web/src/styles.css (docs/design/DESIGN_SYSTEM.md 2.1)",
             count_regex(re.compile(r"(?<![\w&/#])#(?:[0-9a-fA-F]{8}|[0-9a-fA-F]{6}|[0-9a-fA-F]{3,4})(?![\w-])(?<!#\d\d\d\d)"),
                         comments=False)),
    Category("radius", "arbitrary rounded-[…] value(s)",
             "use rounded-card, rounded-control or another radius token (docs/design/DESIGN_SYSTEM.md 2.4)",
             count_regex(re.compile(r"(?<![\w-])rounded(?:-[a-z]{1,2})?-\[[^\]\s]+\]"), comments=False)),
    Category("shadow", "arbitrary shadow-[…] value(s)",
             "use a --shadow-* token (docs/design/DESIGN_SYSTEM.md 2.6)",
             count_regex(re.compile(r"(?<![\w-])shadow-\[[^\]\s]+\]"), comments=False)),
    Category("motion", "arbitrary duration/delay/ease/animate-[…] value(s)",
             "use the standard durations and the --ease-* tokens (docs/design/DESIGN_SYSTEM.md 2.7)",
             count_regex(re.compile(r"(?<![\w-])(?:duration|delay|ease|animate)-\[[^\]\s]+\]"), comments=False)),
    Category("sticky", "class list(s) with both sticky and overflow-hidden",
             "clip with overflow-clip, which is not a scroll container (docs/lessons/web.md, #2017)",
             _sticky_overflow),
)


def is_test(name):
    return ".test." in name or ".spec." in name or name.endswith(".d.ts")


def covers(path):
    parts = path.split("/")
    return (path.startswith(SOURCE + "/") and path.endswith(SUFFIXES) and not is_test(parts[-1])
            and "node_modules" not in parts and path not in TOKEN_FILES)


RATCHET = Ratchet("web token ratchet", BASELINE_REL, CATEGORIES, covers, (SOURCE,))


def main(argv=None):
    return RATCHET.main(argv, "scripts/ci/web_token_ratchet.py", __doc__.splitlines()[0])


if __name__ == "__main__":
    sys.exit(main())

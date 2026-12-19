#!/usr/bin/env python3
"""Fail when a maintained doc gains a line of Chinese, Japanese or Korean text (#22564).

`docs/` is English only (CLAUDE.md, "Language"; docs/design/DESIGN_SYSTEM.md section 1.2 rule 6). This counts, per
Markdown file under docs/ (docs/archive excluded: dated records keep their day's words), the lines that contain a Han,
kana, Hangul or full-width character. The committed counts (scripts/ci/docs_english_baseline.json) may stay or go
down, never up, and a file with no entry starts at zero, so a new doc must be English.

What legitimately stays is data that must match something real: a Chinese UI string or a model prompt quoted to
explain it, a glossary of the three languages. Those lines are in the baseline today; a new one carries an
`i18n-ignore` marker on the same line (an HTML comment, `<!-- i18n-ignore -->`, renders as nothing), which is the
repository's marker for such data. Non-Markdown files under docs/ (captured JSON, SVG and HTML prototypes) are data
and are not counted.

Only a rise fails. A file under its baseline passes with a notice: lowering the baseline is tidying anyone can do,
with --update here or scripts/ci/lower_baselines.py for every count ratchet (docs/operations/testing.md, "Count
ratchets"). --update rewrites the baseline downward and drops files that no longer have any; it refuses to raise a
count or add a file, and will not create a baseline.
"""
import argparse
import json
from pathlib import Path
import re
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
import ratchet_base  # noqa: E402

ROOT = ratchet_base.source_root(__file__)
SOURCE = "docs"
EXCLUDED = ("docs/archive/",)
BASELINE_REL = "scripts/ci/docs_english_baseline.json"
NAME = "docs English-only ratchet"
# Han (with extension A and compatibility), kana, Hangul, CJK and full-width punctuation.
CJK = re.compile("[\u3000-\u303f\u3040-\u30ff\u3400-\u4dbf\u4e00-\u9fff\uac00-\ud7af\uf900-\ufaff\uff00-\uffef]")
MARKER = "i18n-ignore"


class DocsEnglishError(Exception):
    """The check could not be run (broken baseline)."""


def count_lines(text):
    """Lines with CJK text and no i18n-ignore marker."""
    return sum(1 for line in text.splitlines() if CJK.search(line) and MARKER not in line)


def covers(rel):
    return rel.startswith(SOURCE + "/") and rel.endswith(".md") and not rel.startswith(EXCLUDED)


def scan(root):
    """Positive counts keyed by repo-relative path. Files with none are absent."""
    root = Path(root)
    counts = {}
    base = root / SOURCE
    if not base.is_dir():
        return counts
    for path in sorted(base.rglob("*.md")):
        rel = path.relative_to(root).as_posix()
        if not path.is_file() or not covers(rel):
            continue
        found = count_lines(path.read_text(encoding="utf-8", errors="replace"))
        if found:
            counts[rel] = found
    return counts


def render(counts):
    kept = {path: count for path, count in sorted(counts.items()) if count > 0}
    return json.dumps(kept, indent=1, sort_keys=True, ensure_ascii=False) + "\n"


def parse_baseline(text, label):
    try:
        data = json.loads(text)
    except json.JSONDecodeError as error:
        raise DocsEnglishError("{0}: {1} is not valid JSON ({2})".format(NAME, label, error.msg))
    if not isinstance(data, dict):
        raise DocsEnglishError("{0}: {1} must be a JSON object of file to count".format(NAME, label))
    counts = {}
    for key, value in data.items():
        if not isinstance(key, str) or not covers(key):
            raise DocsEnglishError("{0}: {1} has a key outside the counted docs: {2!r}".format(NAME, label, key))
        if isinstance(value, bool) or not isinstance(value, int) or value < 0:
            raise DocsEnglishError("{0}: {1} count for {2} must be a non-negative integer".format(NAME, label, key))
        if value > 0:
            counts[key] = value
    return counts


def violations(actual, baseline):
    """Files over the baseline. Missing on either side counts as zero; a file under it passes (lowerable)."""
    return [
        "{0}: {1} line(s) with Chinese, Japanese or Korean text, baseline {2}; docs are English only. Translate it, "
        "or mark a quoted string that must match real data with <!-- i18n-ignore --> on its line".format(
            path, got, baseline.get(path, 0))
        for path, got in sorted(actual.items()) if got > baseline.get(path, 0)
    ]


def lowerable(actual, baseline):
    return ["{0}: {1} line(s), baseline {2}".format(path, actual.get(path, 0), allowed)
            for path, allowed in sorted(baseline.items()) if actual.get(path, 0) < allowed]


def check(root, notes=None):
    path = Path(root) / BASELINE_REL
    if not path.is_file():
        return ["{0}: baseline missing ({1})".format(NAME, BASELINE_REL)]
    actual, baseline = scan(root), parse_baseline(path.read_text(encoding="utf-8"), BASELINE_REL)
    if notes is not None:
        notes.extend(lowerable(actual, baseline))
    return violations(actual, baseline)


def update(root):
    path = Path(root) / BASELINE_REL
    if not path.is_file():
        raise DocsEnglishError("{0}: no baseline at {1}; refusing to create one".format(NAME, BASELINE_REL))
    old, actual = parse_baseline(path.read_text(encoding="utf-8"), BASELINE_REL), scan(root)
    refusals = ["{0}: refusing to raise {1} from {2} to {3}".format(NAME, p, old.get(p, 0), n)
                for p, n in sorted(actual.items()) if n > old.get(p, 0)]
    if refusals:
        return refusals
    rendered = render(actual)
    if path.read_text(encoding="utf-8") != rendered:
        path.write_text(rendered, encoding="utf-8")
        print("{0}: lowered the baseline to {1} file(s)".format(NAME, len(actual)))
    else:
        print("{0}: baseline already matches ({1} file(s))".format(NAME, len(actual)))
    return []


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--root", default=str(ROOT), help="repository root (default: this checkout)")
    parser.add_argument("--update", action="store_true", help="lower the baseline; refuses to raise or to add a file")
    args = parser.parse_args(argv)
    try:
        notes = []
        problems = update(args.root) if args.update else check(args.root, notes=notes)
    except DocsEnglishError as error:
        print(error, file=sys.stderr)
        return 2
    if problems:
        print("\n".join(problems), file=sys.stderr)
        return 1
    if not args.update:
        ratchet_base.print_notice(NAME, notes, "python3 scripts/ci/docs_english_ratchet.py --update")
        baseline = parse_baseline((Path(args.root) / BASELINE_REL).read_text(encoding="utf-8"), BASELINE_REL)
        print("{0}: {1} line(s) in {2} file(s) in the baseline, none above it".format(
            NAME, sum(baseline.values()), len(baseline)))
    return 0


if __name__ == "__main__":
    sys.exit(main())

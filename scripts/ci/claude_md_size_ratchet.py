#!/usr/bin/env python3
"""Fail when CLAUDE.md or the cross-module pitfall shortlist grows (#22564).

Every Agent reads CLAUDE.md first, so it stays short: rules live in their topic docs and in checks, and CLAUDE.md points
at them. Only the pitfalls people hit most across modules get a bullet in docs/lessons/common.md "Most common
pitfalls"; the rest go to their topic file under docs/lessons/. The committed counts
(scripts/ci/claude_md_size_baseline.json) are CLAUDE.md's line count and that section's top-level bullet count; they may
stay or go down, never up. A new rule replaces an old line, or goes into a check and a topic doc.

Only a rise fails. A count under its baseline passes with a notice: lower it with --update here or
scripts/ci/lower_baselines.py (docs/operations/testing.md, "Count ratchets"). --update refuses to raise a count.
"""
import argparse
import json
from pathlib import Path
import re
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
import ratchet_base  # noqa: E402

ROOT = ratchet_base.source_root(__file__)
BASELINE_REL = "scripts/ci/claude_md_size_baseline.json"
NAME = "CLAUDE.md size ratchet"
CLAUDE_MD = "CLAUDE.md"
PITFALLS_DOC = "docs/lessons/common.md"
PITFALLS_HEADING = "Most common pitfalls"
LINES_KEY = "CLAUDE.md lines"
PITFALLS_KEY = "docs/lessons/common.md \"Most common pitfalls\" bullets"
KEYS = (LINES_KEY, PITFALLS_KEY)
HEADING = re.compile(r"^(#{1,6})\s+(.*?)\s*#*\s*$")
FENCE_OPEN = re.compile(r"^\s*(`{3,}|~{3,})(.*)$")
FIX = {
    LINES_KEY: "move the detail into its topic doc or a check and leave CLAUDE.md a one-line pointer",
    PITFALLS_KEY: "put the pitfall in its topic file under docs/lessons/ instead, or replace a bullet it outranks",
}


class SizeError(Exception):
    """The check could not be run (missing file or heading, broken baseline)."""


def pitfall_bullets(text):
    """Top-level bullets in the "Most common pitfalls" section, up to the next heading of the same or a higher level."""
    level, count = None, 0
    fence_char, fence_len = None, 0
    for line in text.splitlines():
        if fence_char is not None:
            stripped = line.strip()
            if len(stripped) >= fence_len and set(stripped) == {fence_char}:
                fence_char, fence_len = None, 0
            continue
        fence = FENCE_OPEN.match(line)
        if fence:
            marker, info = fence.group(1), fence.group(2)
            if marker[0] != "`" or "`" not in info:
                fence_char, fence_len = marker[0], len(marker)
                continue
        heading = HEADING.match(line)
        if heading:
            if level is not None and len(heading.group(1)) <= level:
                break
            if level is None and heading.group(2) == PITFALLS_HEADING:
                level = len(heading.group(1))
            continue
        if level is not None and re.match(r"^[-*+]\s", line):
            count += 1
    if level is None:
        raise SizeError("{0}: {1} has no \"{2}\" heading".format(NAME, PITFALLS_DOC, PITFALLS_HEADING))
    return count


def scan(root):
    root = Path(root)
    for rel in (CLAUDE_MD, PITFALLS_DOC):
        if not (root / rel).is_file():
            raise SizeError("{0}: {1} is missing".format(NAME, rel))
    return {
        LINES_KEY: len((root / CLAUDE_MD).read_text(encoding="utf-8").splitlines()),
        PITFALLS_KEY: pitfall_bullets((root / PITFALLS_DOC).read_text(encoding="utf-8")),
    }


def parse_baseline(text, label):
    try:
        data = json.loads(text)
    except json.JSONDecodeError as error:
        raise SizeError("{0}: {1} is not valid JSON ({2})".format(NAME, label, error.msg))
    if not isinstance(data, dict) or set(data) != set(KEYS):
        raise SizeError("{0}: {1} must be a JSON object with exactly {2}".format(NAME, label, ", ".join(KEYS)))
    for key, value in data.items():
        if isinstance(value, bool) or not isinstance(value, int) or value < 0:
            raise SizeError("{0}: {1} count for {2} must be a non-negative integer".format(NAME, label, key))
    return data


def render(counts):
    return json.dumps({key: counts[key] for key in KEYS}, indent=1) + "\n"


def check(root, notes=None):
    path = Path(root) / BASELINE_REL
    if not path.is_file():
        return ["{0}: baseline missing ({1})".format(NAME, BASELINE_REL)]
    actual, baseline = scan(root), parse_baseline(path.read_text(encoding="utf-8"), BASELINE_REL)
    if notes is not None:
        notes.extend("{0}: {1}, baseline {2}".format(key, actual[key], baseline[key])
                     for key in KEYS if actual[key] < baseline[key])
    return ["{0}: {1}, baseline {2}; {3}".format(key, actual[key], baseline[key], FIX[key])
            for key in KEYS if actual[key] > baseline[key]]


def update(root):
    path = Path(root) / BASELINE_REL
    if not path.is_file():
        raise SizeError("{0}: no baseline at {1}; refusing to create one".format(NAME, BASELINE_REL))
    old, actual = parse_baseline(path.read_text(encoding="utf-8"), BASELINE_REL), scan(root)
    refusals = ["{0}: refusing to raise {1} from {2} to {3}".format(NAME, key, old[key], actual[key])
                for key in KEYS if actual[key] > old[key]]
    if refusals:
        return refusals
    rendered = render(actual)
    if path.read_text(encoding="utf-8") != rendered:
        path.write_text(rendered, encoding="utf-8")
        print("{0}: lowered the baseline".format(NAME))
    else:
        print("{0}: baseline already matches".format(NAME))
    return []


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--root", default=str(ROOT), help="repository root (default: this checkout)")
    parser.add_argument("--update", action="store_true", help="lower the baseline; refuses to raise a count")
    args = parser.parse_args(argv)
    try:
        notes = []
        problems = update(args.root) if args.update else check(args.root, notes=notes)
    except SizeError as error:
        print(error, file=sys.stderr)
        return 2
    if problems:
        print("\n".join(problems), file=sys.stderr)
        return 1
    if not args.update:
        ratchet_base.print_notice(NAME, notes, "python3 scripts/ci/claude_md_size_ratchet.py --update")
        actual = scan(args.root)
        print("{0}: {1}".format(NAME, ", ".join("{0} {1}".format(key, actual[key]) for key in KEYS)))
    return 0


if __name__ == "__main__":
    sys.exit(main())

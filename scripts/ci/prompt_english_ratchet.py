#!/usr/bin/env python3
"""Keep model prompts and built-in skills English single-source (#31001).

Human-facing product copy stays trilingual through the localization resources. Model-facing prompts
(server/internal/prompts) are English single-source: where a prompt generates user-facing prose, it states the
output language explicitly instead of carrying whole zh-Hans / ja instruction branches. Built-in skills
(server/internal/assistantskills/builtin) are engineering documentation and must be English too.

This ratchet is the permanent downward-only guard:

- A built-in skill Markdown file (`builtin/**/*.md`) with any CJK character fails; there is no baseline.
- Every prompt Markdown template with any CJK character is recorded by directory and filename in
  scripts/ci/prompt_english_baseline.json. A new CJK-bearing file fails even when it has an `if .Language` branch:
  the model-facing source is English, not three translated instruction sets.
- The committed baseline may stay or go down, never up. It is also compared with the base (--base, else
  CI_BASE_SHA, else origin/main) when the file exists there, so editing the JSON cannot raise the allowance.
  With a base given, a prompt the merge base had already cleaned may not gain CJK again while the baseline still
  lists it (scripts/ci/ratchet_base.py).
- Only a new CJK-bearing file fails. A resolved file still in the baseline passes with a notice: lowering the
  baseline is tidying anyone can do, with --update here or scripts/ci/lower_baselines.py for every count ratchet
  (docs/operations/testing.md, "Count ratchets"). --update refuses to raise the baseline or to add a file.

Source data, quoted strings, protocol markers and parser-bound identifiers stay exactly as they are; this is a
language-of-instructions guard, not a translation-quality check.
"""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
import ratchet_base  # noqa: E402

ROOT = ratchet_base.source_root(__file__)
PROMPTS = "server/internal/prompts"
SKILLS = "server/internal/assistantskills/builtin"
BASELINE = "scripts/ci/prompt_english_baseline.json"
NAME = "prompt English single-source ratchet"
# Han (with extension A and compatibility), kana, Hangul, CJK and full-width punctuation.
CJK = re.compile("[\u3000-\u303f\u3040-\u30ff\u3400-\u4dbf\u4e00-\u9fff\uac00-\ud7af\uf900-\ufaff\uff00-\uffef]")


def scan_texts(texts):
    """The names with CJK text among {name relative to PROMPTS or SKILLS: text}."""
    return sorted(name for name, text in texts.items() if CJK.search(text))


def scan_prompts(root):
    """CJK-bearing prompt templates by directory {directory: sorted names relative to PROMPTS}."""
    root = Path(root) / PROMPTS
    counts = {}
    if not root.is_dir():
        return counts
    for path in sorted(root.rglob("*.md")):
        rel = path.relative_to(root).as_posix()
        if CJK.search(path.read_text(encoding="utf-8")):
            counts.setdefault(str(Path(rel).parent), []).append(rel)
    return counts


def scan_skills(root):
    """Built-in skill Markdown files with CJK text, as repository paths. Any one is a failure."""
    root = Path(root) / SKILLS
    if not root.is_dir():
        return []
    return sorted((Path(SKILLS) / path.relative_to(root).as_posix()).as_posix()
                  for path in root.rglob("*.md") if CJK.search(path.read_text(encoding="utf-8")))


def decode_baseline(data):
    if not isinstance(data, dict):
        raise ValueError("baseline must be a directory map")
    result = {}
    for directory, entry in data.items():
        if not isinstance(directory, str) or not isinstance(entry, dict) or set(entry) != {"count", "files"}:
            raise ValueError("invalid baseline entry")
        files = entry["files"]
        if not isinstance(files, list) or any(not isinstance(f, str) for f in files):
            raise ValueError("invalid baseline files")
        if type(entry["count"]) is not int or entry["count"] != len(files) or files != sorted(set(files)):
            raise ValueError("baseline count or ordering does not match files")
        if any(Path(f).is_absolute() or ".." in Path(f).parts or str(Path(f).parent) != directory or not f.endswith(".md") for f in files):
            raise ValueError("baseline path is outside its directory")
        if files:
            result[directory] = files
    return result


def encoded(counts):
    return {directory: {"count": len(files), "files": files} for directory, files in sorted(counts.items())}


def increases(actual, baseline):
    return sorted(f for directory, files in actual.items() for f in files if f not in baseline.get(directory, []))


def lowered(actual, baseline):
    added = increases(actual, baseline)
    if added:
        raise ValueError("new CJK-bearing prompts: " + ", ".join(added))
    return actual


def _git(*args):
    try:
        return subprocess.run(["git", *args], cwd=ROOT, capture_output=True, text=True, timeout=60)
    except subprocess.TimeoutExpired:
        raise ValueError("git " + " ".join(args[:3]) + " timed out")


def base_text(base, path):
    """The file's text at base, or None when base has no such file.

    Whether the file is there comes from the tree, not from reading it: CI's guards checkout is blobless (#12753), so
    the base's copy of a changed baseline is fetched on first read, and a failed fetch must not count as absence.
    """
    listed = _git("ls-tree", "-z", "--full-tree", base, "--", path)
    if listed.returncode:
        raise ValueError("cannot read the tree of ratchet base " + base)
    if not any(entry.partition("\t")[2] == path for entry in listed.stdout.split("\0")):
        return None
    shown = _git("show", base + ":" + path)
    if shown.returncode:
        raise ValueError("cannot read {0}:{1}: {2}".format(base, path, shown.stderr.strip()))
    return shown.stdout


def resolved(actual, baseline):
    """Files the baseline lists that carry no CJK now (or are gone): lowering it would drop them."""
    return sorted(f for directory, files in baseline.items() for f in files if f not in actual.get(directory, []))


def cleaned_at_base(actual, baseline, merge_base):
    """Listed CJK files the merge base had already cleaned, which the change brings back."""
    if merge_base is None or not any(path.startswith(PROMPTS + "/") for path in merge_base.changed()):
        return []  # with no prompt touched since the merge base, it has the same CJK files
    names = [name for name in merge_base.files(PROMPTS) if name.endswith(".md")]
    texts = merge_base.texts(names, errors="strict")
    before = set(scan_texts({name[len(PROMPTS) + 1:]: text for name, text in texts.items()}))
    return sorted(f for directory, files in actual.items() for f in files
                  if f in baseline.get(directory, []) and f not in before)


def skill_violations(files):
    return ["{0}: built-in skills are English only; translate this Markdown file".format(path) for path in files]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--update", action="store_true", help="lower the baseline; refuses to raise or add a file")
    parser.add_argument("--base", help="base ref (default: CI_BASE_SHA, else origin/main). The merge-base limit "
                                       "needs one; the check that the baseline was not raised falls back to origin/main")
    args = parser.parse_args()
    path = ROOT / BASELINE
    # The check that the baseline itself was not raised always needs an earlier copy: an explicit base, else
    # CI_BASE_SHA, else origin/main. The merge-base limit uses only a given base (scripts/ci/ratchet_base.py).
    prior_ref = args.base or os.environ.get("CI_BASE_SHA") or "origin/main"
    try:
        if not path.is_file():
            raise ValueError("baseline missing ({0}); create it with a reviewed change, never with --update".format(BASELINE))
        baseline = decode_baseline(json.loads(path.read_text(encoding="utf-8")))
        actual = scan_prompts(ROOT)
        skills = scan_skills(ROOT)
        if _git("cat-file", "-e", prior_ref).returncode:
            raise ValueError("cannot read ratchet base " + prior_ref)
        prior = base_text(prior_ref, BASELINE)
        if prior is not None:
            lowered(baseline, decode_baseline(json.loads(prior)))
        lowered(actual, baseline)
        back = cleaned_at_base(actual, baseline, ratchet_base.resolve(ROOT, args.base))
        if back:
            raise ValueError("prompts the merge base had cleaned gained CJK again: " + ", ".join(back)
                             + "; the baseline still lists them, but a new CJK-bearing template may not appear")
        if skills:
            raise ValueError("\n".join(skill_violations(skills)))
        if args.update:
            path.write_text(json.dumps(encoded(actual), ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
        elif actual != baseline:
            gone = resolved(actual, baseline)
            print("{0}: {1} clean prompt(s) still in the baseline; lowering it is tidying anyone can do, not this "
                  "change's job: python3 scripts/ci/lower_baselines.py, or python3 {2} --update: {3}".format(
                      NAME, len(gone), BASELINE.rsplit("/", 1)[-1], ", ".join(gone)))
    except (OSError, ValueError, UnicodeDecodeError, ratchet_base.BaseError) as error:
        print("FAIL {0}: {1}".format(NAME, error))
        return 1
    print("PASS {0}: {1} CJK-bearing template(s) in {2} directories, {3} built-in skill file(s) clean".format(
        NAME, sum(map(len, actual.values())), len(actual), len(list((ROOT / SKILLS).rglob("*.md")))
        if (ROOT / SKILLS).is_dir() else 0))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

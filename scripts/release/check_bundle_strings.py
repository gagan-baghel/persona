#!/usr/bin/env python3
"""Fail if a built app carries placeholder purpose strings (App Review rejects them automatically).

A string catalog (InfoPlist.xcstrings) without an entry for the source language compiles the key itself into
<source>.lproj/InfoPlist.strings, e.g. "NSFaceIDUsageDescription" = "NSFaceIDUsageDescription", and that is what
English users and App Review see. Checks Info.plist and every *.lproj/InfoPlist.strings in the bundle.

  python3 scripts/release/check_bundle_strings.py path/to/Folia.app
"""
import plistlib
import subprocess
import sys
from pathlib import Path


def load_strings(path: Path) -> dict:
    out = subprocess.run(
        ["plutil", "-convert", "xml1", "-o", "-", str(path)],
        capture_output=True,
        check=True,
        timeout=60,
    ).stdout
    data = plistlib.loads(out)
    if not isinstance(data, dict):
        raise ValueError(f"{path.name}: root is not a dictionary")
    return data


def _is_bad_purpose_string(key: str, value) -> bool:
    return not isinstance(value, str) or not value.strip() or value.strip() == key


def _bundles(app: Path) -> list:
    found = [app]
    contents = app / "Contents" if (app / "Contents").is_dir() else app
    for sub in ("PlugIns", "Watch", "Extensions"):
        directory = contents / sub
        if not directory.is_dir() or directory.is_symlink():
            continue
        for child in sorted(directory.iterdir()):
            if child.suffix in (".app", ".appex") and child.is_dir() and not child.is_symlink():
                found.extend(_bundles(child))
    return found


def check(app: Path) -> list:
    contents = app / "Contents" if (app / "Contents").is_dir() else app  # Mac Catalyst bundles nest under Contents/
    resources = contents / "Resources" if (contents / "Resources").is_dir() else contents
    info = plistlib.loads((contents / "Info.plist").read_bytes())
    if not isinstance(info, dict):
        return [f"{app.name} Info.plist: root is not a dictionary"]
    problems = []
    for k, v in info.items():
        if k.endswith("UsageDescription") and _is_bad_purpose_string(k, v):
            problems.append(f"Info.plist: {k} = {v!r}")
    lprojs = sorted(resources.glob("*.lproj/InfoPlist.strings"))
    for f in lprojs:
        try:
            strings = load_strings(f)
        except ValueError as err:
            problems.append(f"{f.parent.name}/InfoPlist.strings: {err}")
            continue
        for k, v in strings.items():
            if _is_bad_purpose_string(k, v):
                problems.append(f"{f.parent.name}/InfoPlist.strings: {k} = {v!r}")
    usage_keys = [k for k in info if k.endswith("UsageDescription")]
    print(f"{app.name}: {len(usage_keys)} purpose strings in Info.plist, {len(lprojs)} InfoPlist.strings files")
    return [f"{app.name} {p}" for p in problems]


def main(app: Path) -> int:
    # App extensions (share, widgets, Safari) and embedded Watch apps carry their own Info.plist and InfoPlist.strings.
    problems = [p for b in _bundles(app) for p in check(b)]
    for p in problems:
        print("  ❌", p)
    return 1 if problems else 0


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    sys.exit(main(Path(sys.argv[1])))

"""Check public Core placement parity and legacy default exposure (#28869)."""
import argparse
from collections import Counter, defaultdict
import json
from pathlib import Path
import re
import sys

import ratchet_base
from . import pages, parity, slots
from .parity import PlacementError
from .lexical import ARRAY, ID, closing_tokens, object_fields, source_without_comments, tokens

ROOT = ratchet_base.source_root()
BASELINE_REL = "scripts/ci/ui_placement_baseline.json"
SIDEBAR = "web/src/lib/sidebar-pages.ts"
SIDEBAR_CATALOG = "web/src/views/SidebarParts.tsx"
OVERVIEW = "web/src/lib/overview-cards.ts"
LEGACY_LISTS = {
    SIDEBAR: {"TOP_PAGES": r"new\s+Set(?:<string>)?\s*\(\s*({array})\s*\)"},
    OVERVIEW: {"SECTIONS": r"({array})(?:\s+as\s+const)?", "ALWAYS_SHOWN": r"({array})"},
}
LEGACY_CONSTANTS = {
    "web/src/lib/personal-todos-address.ts": "PERSONAL_TODOS_PAGE",
}
EXTENSIONS = "server/extensions"
CACHE_MONITOR = f"{EXTENSIONS}/cache-monitor/manifest.json"
GO_ROOT = "server/internal"
MANIFEST_ROOT = "integrations"
MANIFEST_NAMES = {"persona-extension.json", "persona-plugin.json"}


def object_json(text, path):
    try:
        data = json.loads(text)
    except json.JSONDecodeError as error:
        raise PlacementError(f"{path}: {error}") from error
    if not isinstance(data, dict):
        raise PlacementError(f"{path}: expected a JSON object")
    return data


def parse_baseline(text, source=BASELINE_REL):
    baseline = object_json(text, source)
    for path, entries in baseline.items():
        if not isinstance(entries, dict) or any(type(n) is not int or n < 1 for n in entries.values()):
            raise PlacementError(f"{source}: expected positive finding counts for {path}")
    return baseline


def required_sources():
    return {*LEGACY_LISTS, *LEGACY_CONSTANTS, SIDEBAR_CATALOG, CACHE_MONITOR}


def legacy_list(source, path, name, shape):
    pattern = r"\bconst\s+" + name + r"\b[^=\n]*=\s*" + shape.replace("{array}", ARRAY) + r"\s*;"
    match = re.search(pattern, source)
    if match is None:
        raise PlacementError(f"{path}: keep {name} a static list while the legacy feed is active")
    line = source.count("\n", 0, match.start()) + 1
    return {f"{name}/{entry[1:-1]}": [line] for entry in re.findall(r"""["'][\w:/.-]+["']""", match[1])}


def legacy_source(path):
    if path in LEGACY_LISTS or path in LEGACY_CONSTANTS or path == SIDEBAR_CATALOG:
        return True
    file = Path(path)
    if {"testdata", "vendor", "node_modules"}.intersection(file.parts):
        return False
    return (
        (path.startswith(GO_ROOT + "/") and path.endswith(".go")
         and not path.endswith("_test.go"))
        or (path.startswith(MANIFEST_ROOT + "/") and file.name in MANIFEST_NAMES)
        or (file.name == "manifest.json" and file.parent.parent.as_posix() == EXTENSIONS)
    )


def has_legacy_placement(text):
    return "overview_card" in text or "nav_page" in text


def legacy_defaults(path, text):
    findings = defaultdict(list)
    if path in LEGACY_LISTS or path in LEGACY_CONSTANTS:
        source = source_without_comments(text)
        for name, shape in LEGACY_LISTS.get(path, {}).items():
            findings.update(legacy_list(source, path, name, shape))
        if path in LEGACY_CONSTANTS:
            name = LEGACY_CONSTANTS[path]
            match = re.search(r"\b" + name + r"\s*=\s*" + ID, source)
            if match is None:
                raise PlacementError(f"{path}: keep the legacy {name} a literal ID")
            findings[f"{name}/{match[1]}"].append(source.count("\n", 0, match.start()) + 1)
    if path == SIDEBAR_CATALOG:
        lexed = tokens(text)
        words = [match[0] for match in lexed]
        for at, fields in object_fields(words, closing_tokens(words), {"k", "top"}):
            if fields.get("top") != ["true"]:
                continue
            key = "".join(fields.get("k", [])).strip("'\"")
            # The personal to-dos split contributes top via a guarded spread.
            if not key and words[at - 10:at] == ["split", "&", "&", "m.key", "=", "=", "=", "PERSONAL_TODOS_PAGE", "&", "&"]:
                key = "PERSONAL_TODOS_PAGE"
            findings[f"top/{key or '(missing key)'}/true"].append(text.count("\n", 0, lexed[at].start()) + 1)
    if path.endswith(".go") and has_legacy_placement(text):
        lexed = tokens(text)
        words = [match[0] for match in lexed]
        for at, fields in object_fields(words, closing_tokens(words), {"ID", "Placement", "Group"}):
            placement = "".join(fields.get("Placement", [])).strip('"\x60')
            if placement == "overview_card" or (placement == "nav_page" and fields.get("Group", ["nil"]) != ["nil"]):
                entry = "".join(fields.get("ID", [])).strip('"\x60') or "(missing ID)"
                findings[f"{placement}/{entry}"].append(text.count("\n", 0, lexed[at].start()) + 1)
    if path.endswith(".json"):
        manifest = object_json(text, path)
        for entry in manifest.get("contributes", {}).get("ui", []):
            placement = entry.get("placement")
            # A legacy sidebar promotes grouped extension pages. Ungrouped pages stay under More.
            if placement == "overview_card" or (placement == "nav_page" and entry.get("group")):
                findings[f"{placement}/{manifest['id']}/{entry['id']}"].append(1)
        if path == CACHE_MONITOR:
            # The migrated card (#31072) must keep its identity. Any other default still counts.
            card = "overview_card/cache-monitor/summary"
            if len(findings.pop(card, [])) != 1:
                raise PlacementError(f"{path}: expected exactly one {card}")
    return findings


def counts(findings):
    return Counter({key: len(lines) for key, lines in findings.items()})


def violations(path, findings, limit):
    messages = []
    for key, number in sorted((counts(findings) - Counter(limit)).items()):
        line = sorted(findings[key])[-number]
        messages.append(f"{path}:{line}: {key} exceeds its UI placement baseline by {number}. "
                        "Publish new defaults through placements.")
    return messages


def baseline_raises(before, after):
    return [f"{BASELINE_REL}: {path}: baseline grows for {key}"
            for path, entries in sorted(after.items())
            for key in sorted(Counter(entries) - Counter(before.get(path, {})))]


def scan(root):
    paths = required_sources()
    for pattern in (f"{GO_ROOT}/**/*.go", f"{MANIFEST_ROOT}/**/persona-*.json", f"{EXTENSIONS}/*/manifest.json"):
        paths.update(rel for p in root.glob(pattern)
                     if legacy_source(rel := p.relative_to(root).as_posix()))
    return {path: legacy_defaults(path, (root / path).read_text(encoding="utf-8"))
            for path in sorted(paths)}


def parity_paths(root):
    views = {file.relative_to(root).as_posix() for file in (root / parity.WEB_VIEWS).rglob("*-placements.ts")}
    catalog = {path for file in (root / parity.CATALOG).glob("*.go")
               if parity.catalog_source(path := file.relative_to(root).as_posix())}
    return parity.SOURCES | views | catalog


def parity_failures(sources):
    return parity.failures(sources)


def check_parity(root):
    return parity_failures({p: (root / p).read_text(encoding="utf-8") for p in sorted(parity_paths(root))})


def check(root, base_ref=None, update=False):
    baseline = parse_baseline((root / BASELINE_REL).read_text(encoding="utf-8"))
    catalog = slots.Catalog((root / slots.PATH).read_bytes())
    for path in pages.parse((root / pages.PATH).read_bytes(), catalog.source_paths):
        file = root / path
        pages.check_source(path, file.read_bytes() if file.is_file() and file.resolve() == root.resolve() / path else None)
    actual = scan(root)
    limits = dict(baseline)
    problems = check_parity(root)
    base = ratchet_base.resolve(root, base_ref)
    if base:
        previous = base.texts([BASELINE_REL, slots.PATH])
        if slots.PATH in previous:
            original = slots.Catalog(previous[slots.PATH])
            moves = catalog.moves_from(original)
            paths = {path for pair in moves.items() for path in pair if slots.valid_source(path)}
            before = {path: text.encode() for path, text in base.texts(paths).items()}
            after = {path: (root / path).read_bytes() for path in paths
                     if (root / path).is_file() and (root / path).resolve() == root.resolve() / path}
            problems.extend(original.losses(catalog, before=before, after=after))
        if BASELINE_REL in previous:
            problems.extend(baseline_raises(parse_baseline(previous[BASELINE_REL]), baseline))
            changed = actual.keys() & base.changed() & baseline.keys()
            sources = base.texts(changed)
            for path in changed:
                prior = counts(legacy_defaults(path, sources[path])) if path in sources else Counter()
                limits[path] = Counter(baseline[path]) & prior
    for path, entries in actual.items():
        problems.extend(violations(path, entries, limits.get(path, {})))
    if update and not problems:
        reduced = {path: counts(entries) for path, entries in actual.items() if entries}
        (root / BASELINE_REL).write_text(json.dumps(reduced, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    if not problems:
        print("UI placement ratchet: public bindings and legacy defaults verified")
    return problems


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--root", type=Path, default=ROOT, help="repository root")
    parser.add_argument("--base", help="hold changes to this merge base (default: CI_BASE_SHA when set)")
    parser.add_argument("--update", action="store_true", help="lower the baseline")
    args = parser.parse_args(argv)
    try:
        problems = check(args.root, args.base, args.update)
    except (OSError, ValueError, KeyError, TypeError, AttributeError, ratchet_base.BaseError) as error:
        print(error, file=sys.stderr)
        return 2
    if problems:
        print("\n".join(problems), file=sys.stderr)
        return 1
    return 0

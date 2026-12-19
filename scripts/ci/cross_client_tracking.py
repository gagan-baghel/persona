#!/usr/bin/env python3
"""Validate spec/cross-client-tracking.yaml and deterministically render docs/cross-client-tracking.md.

Usage:
    python3 scripts/ci/cross_client_tracking.py --write   # validate YAML and regenerate docs/cross-client-tracking.md
    python3 scripts/ci/cross_client_tracking.py --check   # validate YAML, repo paths, and byte-exact generated doc
"""
import argparse
from pathlib import Path, PurePosixPath
import re
import sys

import yaml

ROOT = Path(__file__).resolve().parents[2]
DEFAULT_SPEC = Path("spec/cross-client-tracking.yaml")
DEFAULT_DOC = Path("docs/cross-client-tracking.md")
ISSUE_URL_BASE = "https://github.com/nwverse/persona/issues"

PLATFORMS = (
    ("server", "Server"),
    ("web", "Web"),
    ("ios", "iOS"),
    ("android", "Android"),
    ("harmony", "Harmony"),
)
PLATFORM_KEYS = tuple(key for key, _ in PLATFORMS)

STATUS_VALUES = ("shipped", "experiment", "gap", "n/a")
KIND_VALUES = ("feature", "api-migration", "sync-fix", "arch-migration")
PRIORITY_VALUES = ("P0", "P1", "P2")

TOP_LEVEL_KEYS = frozenset({"schema_version", "items"})
ITEM_REQUIRED_KEYS = frozenset({
    "id",
    "title",
    "priority",
    "kind",
    "client_changes",
    "impact",
    "rollout",
    "clients",
    "exit_bar",
    "evidence",
})
ITEM_OPTIONAL_KEYS = frozenset({"desktop_note"})
ITEM_ALLOWED_KEYS = ITEM_REQUIRED_KEYS | ITEM_OPTIONAL_KEYS
CLIENT_ENTRY_KEYS = frozenset({"status", "note"})
EVIDENCE_KEYS = frozenset({"issues", "paths"})

ID_RE = re.compile(r"^[a-z0-9]+(?:-[a-z0-9]+)*$")


class UniqueKeyLoader(yaml.SafeLoader):
    """SafeLoader subclass that rejects duplicate mapping keys at any depth."""


def _construct_unique_mapping(loader, node, deep=False):
    mapping = {}
    for key_node, value_node in node.value:
        key = loader.construct_object(key_node, deep=deep)
        if key in mapping:
            raise yaml.constructor.ConstructorError(
                "while constructing a mapping",
                node.start_mark,
                f"found duplicate key {key!r}",
                key_node.start_mark,
            )
        mapping[key] = loader.construct_object(value_node, deep=deep)
    return mapping


UniqueKeyLoader.add_constructor(
    yaml.resolver.BaseResolver.DEFAULT_MAPPING_TAG,
    _construct_unique_mapping,
)


def load_yaml_text(text, source="spec/cross-client-tracking.yaml"):
    """Parse YAML using UniqueKeyLoader; raises ValueError on syntax or duplicate-key errors."""
    try:
        data = yaml.load(text, Loader=UniqueKeyLoader)
    except yaml.YAMLError as exc:
        raise ValueError(f"{source}: invalid YAML: {exc}") from exc
    return data


def _is_non_empty_str(value):
    return isinstance(value, str) and bool(value.strip())


def _is_positive_int(value):
    return isinstance(value, int) and not isinstance(value, bool) and value > 0


def _clean_single_line(value):
    return " ".join(value.strip().split())


def _validate_repo_relative_path(path, root, where, errors):
    if not _is_non_empty_str(path):
        errors.append(f"{where}: path must be a non-empty string")
        return
    if path != path.strip():
        errors.append(f"{where}: path {path!r} must not have leading or trailing whitespace")
        return
    if path.startswith("/") or "\\" in path:
        errors.append(f"{where}: path {path!r} must be repository-relative with forward slashes")
        return
    parts = PurePosixPath(path).parts
    if not parts or any(part in ("", ".", "..") for part in parts):
        errors.append(f"{where}: path {path!r} must be normalized and repository-relative")
        return
    if not (root / path).exists():
        errors.append(f"{where}: evidence path does not exist: {path}")


def validate_data(data, root=ROOT):
    """Validate parsed tracking YAML data against schema and repository paths. Returns list of error strings."""
    root = Path(root)
    errors = []
    if not isinstance(data, dict):
        return ["top-level YAML document must be a mapping"]

    extra_top = sorted(set(data) - TOP_LEVEL_KEYS)
    missing_top = sorted(TOP_LEVEL_KEYS - set(data))
    if missing_top:
        errors.append(f"missing top-level key(s): {', '.join(missing_top)}")
    if extra_top:
        errors.append(f"unexpected top-level key(s): {', '.join(extra_top)}")

    if "schema_version" in data:
        version = data["schema_version"]
        if isinstance(version, bool) or version != 1:
            errors.append(f"schema_version must be integer 1, got {version!r}")

    items = data.get("items")
    if not isinstance(items, list) or not items:
        errors.append("items must be a non-empty list")
        return errors

    seen_ids = set()
    for idx, item in enumerate(items):
        where = f"items[{idx}]"
        if not isinstance(item, dict):
            errors.append(f"{where}: must be a mapping")
            continue

        item_id = item.get("id")
        if _is_non_empty_str(item_id):
            where = f"items[{idx}] ({item_id})"

        missing = sorted(ITEM_REQUIRED_KEYS - set(item))
        extra = sorted(set(item) - ITEM_ALLOWED_KEYS)
        if missing:
            errors.append(f"{where}: missing required key(s): {', '.join(missing)}")
        if extra:
            errors.append(f"{where}: unexpected key(s): {', '.join(extra)}")

        if not _is_non_empty_str(item_id) or not ID_RE.fullmatch(item_id):
            errors.append(f"{where}: id must be a non-empty lowercase kebab-case slug, got {item_id!r}")
        elif item_id in seen_ids:
            errors.append(f"{where}: duplicate item id {item_id!r}")
        else:
            seen_ids.add(item_id)

        title = item.get("title")
        if not _is_non_empty_str(title) or "\n" in title:
            errors.append(f"{where}: title must be a non-empty single-line string")

        priority = item.get("priority")
        if priority not in PRIORITY_VALUES:
            errors.append(f"{where}: invalid priority {priority!r} (expected one of {', '.join(PRIORITY_VALUES)})")

        kind = item.get("kind")
        if kind not in KIND_VALUES:
            errors.append(f"{where}: invalid kind {kind!r} (expected one of {', '.join(KIND_VALUES)})")

        changes = item.get("client_changes")
        if not isinstance(changes, list) or not changes:
            errors.append(f"{where}: client_changes must be a non-empty list of strings")
        else:
            for c_idx, change in enumerate(changes):
                if not _is_non_empty_str(change):
                    errors.append(f"{where}.client_changes[{c_idx}]: must be a non-empty string")

        for field in ("impact", "rollout", "exit_bar"):
            if field in item and not _is_non_empty_str(item[field]):
                errors.append(f"{where}.{field}: must be a non-empty string")

        if "desktop_note" in item and not _is_non_empty_str(item["desktop_note"]):
            errors.append(f"{where}.desktop_note: optional desktop_note must be a non-empty string when present")

        clients = item.get("clients")
        if not isinstance(clients, dict):
            errors.append(f"{where}.clients: must be a mapping covering {', '.join(PLATFORM_KEYS)}")
        else:
            missing_platforms = [p for p in PLATFORM_KEYS if p not in clients]
            extra_platforms = sorted(set(clients) - set(PLATFORM_KEYS))
            if missing_platforms:
                errors.append(f"{where}.clients: missing platform(s): {', '.join(missing_platforms)}")
            if extra_platforms:
                errors.append(f"{where}.clients: unexpected platform(s): {', '.join(extra_platforms)}")
            for platform in PLATFORM_KEYS:
                if platform not in clients:
                    continue
                entry = clients[platform]
                p_where = f"{where}.clients.{platform}"
                if not isinstance(entry, dict):
                    errors.append(f"{p_where}: must be a mapping with keys status and note")
                    continue
                extra_c = sorted(set(entry) - CLIENT_ENTRY_KEYS)
                missing_c = sorted(CLIENT_ENTRY_KEYS - set(entry))
                if missing_c:
                    errors.append(f"{p_where}: missing key(s): {', '.join(missing_c)}")
                if extra_c:
                    errors.append(f"{p_where}: unexpected key(s): {', '.join(extra_c)}")
                status = entry.get("status")
                if status not in STATUS_VALUES:
                    errors.append(
                        f"{p_where}.status: invalid status {status!r} (expected one of {', '.join(STATUS_VALUES)})"
                    )
                note = entry.get("note")
                if status == "n/a":
                    if not _is_non_empty_str(note):
                        errors.append(f"{p_where}.note: status 'n/a' requires a non-empty reason")
                elif "note" in entry and not _is_non_empty_str(note):
                    errors.append(f"{p_where}.note: must be a non-empty factual string")

        evidence = item.get("evidence")
        if not isinstance(evidence, dict):
            errors.append(f"{where}.evidence: must be a mapping with keys issues and paths")
        else:
            missing_e = sorted(EVIDENCE_KEYS - set(evidence))
            extra_e = sorted(set(evidence) - EVIDENCE_KEYS)
            if missing_e:
                errors.append(f"{where}.evidence: missing key(s): {', '.join(missing_e)}")
            if extra_e:
                errors.append(f"{where}.evidence: unexpected key(s): {', '.join(extra_e)}")

            issues = evidence.get("issues")
            if not isinstance(issues, list) or not issues:
                errors.append(f"{where}.evidence.issues: must be a non-empty list of positive issue numbers")
            else:
                seen_issues = set()
                for i_idx, issue in enumerate(issues):
                    if not _is_positive_int(issue):
                        errors.append(
                            f"{where}.evidence.issues[{i_idx}]: must be a positive integer, got {issue!r}"
                        )
                    elif issue in seen_issues:
                        errors.append(f"{where}.evidence.issues[{i_idx}]: duplicate issue #{issue}")
                    else:
                        seen_issues.add(issue)

            paths = evidence.get("paths")
            if not isinstance(paths, list) or not paths:
                errors.append(f"{where}.evidence.paths: must be a non-empty list of repository-relative paths")
            else:
                seen_paths = set()
                for p_idx, path in enumerate(paths):
                    _validate_repo_relative_path(path, root, f"{where}.evidence.paths[{p_idx}]", errors)
                    if isinstance(path, str):
                        if path in seen_paths:
                            errors.append(f"{where}.evidence.paths[{p_idx}]: duplicate path {path!r}")
                        else:
                            seen_paths.add(path)

    return errors


def render_markdown(data):
    """Deterministically render validated tracking data to Markdown."""
    items = data["items"]
    lines = [
        "<!-- GENERATED FILE — DO NOT EDIT BY HAND.",
        "     Source: spec/cross-client-tracking.yaml",
        "     Regenerate: python3 scripts/ci/cross_client_tracking.py --write",
        "     Verify:     python3 scripts/ci/cross_client_tracking.py --check -->",
        "",
        "# Cross-client tracking matrix",
        "",
        "> Generated from `spec/cross-client-tracking.yaml`. Edit the YAML source and run "
        "`python3 scripts/ci/cross_client_tracking.py --write` to update this file; verify with "
        "`python3 scripts/ci/cross_client_tracking.py --check`.",
        "",
        "## Scope and status legend",
        "",
        "- **Scope**: Active cross-client features, API migrations, sync fixes, and architecture migrations that "
        "require multi-client alignment. One verifiable goal per row. Single-client experiments do not need to be "
        "registered here (see [Labs](web/web.md#labs) and "
        "[PRINCIPLES.md](design/PRINCIPLES.md#reversible-rollout-for-existing-ui-interaction-changes)).",
        "- **Baseline**: Web defines the normal-use functional baseline, Server contracts govern read/write, "
        "permission, and compatibility semantics, and Desktop inherits Web unless an item includes an explicit "
        "Desktop note for Electron shell differences.",
        "- **Statuses**: `shipped` (default available, including default-on with opt-out) · `experiment` (available "
        "when an opt-in flag is explicitly enabled) · `gap` (missing, partial, or wire-only) · `n/a` (not applicable, "
        "with a required reason in the profile below).",
        "- **Kinds**: `feature` · `api-migration` · `sync-fix` · `arch-migration`.",
        "- **Priorities**: `P0` (evidenced severe service degradation or hard legacy-retirement blocker; empty unless "
        "proven) · `P1` (active high-priority alignment gap or migration) · `P2` (secondary alignment or convergence).",
        "",
        "## Matrix",
        "",
        "| Item | Priority | Kind | Server | Web | iOS | Android | Harmony |",
        "| --- | --- | --- | --- | --- | --- | --- | --- |",
    ]

    for item in items:
        item_id = item["id"]
        clients = item["clients"]
        statuses = " | ".join(f"`{clients[key]['status']}`" for key in PLATFORM_KEYS)
        lines.append(f"| [{item_id}](#{item_id}) | `{item['priority']}` | `{item['kind']}` | {statuses} |")

    lines.extend([
        "",
        "## Item profiles",
        "",
    ])

    for index, item in enumerate(items):
        if index > 0:
            lines.append("")
        item_id = item["id"]
        lines.append(f"### {item_id}")
        lines.append("")
        lines.append(
            f"**Title:** {_clean_single_line(item['title'])} · "
            f"**Priority:** `{item['priority']}` · "
            f"**Kind:** `{item['kind']}`"
        )
        lines.append("")
        lines.append(f"1. **Client changes** (`{item['kind']}`):")
        for change in item["client_changes"]:
            lines.append(f"   - {_clean_single_line(change)}")
        lines.append(f"2. **Impact**: {_clean_single_line(item['impact'])}")
        lines.append(f"3. **Rollout**: {_clean_single_line(item['rollout'])}")
        lines.append("4. **Client status**:")
        for key, label in PLATFORMS:
            entry = item["clients"][key]
            lines.append(f"   - **{label}** (`{entry['status']}`): {_clean_single_line(entry['note'])}")
        if "desktop_note" in item:
            lines.append(f"   - **Desktop**: {_clean_single_line(item['desktop_note'])}")
        lines.append(f"5. **Exit bar**: {_clean_single_line(item['exit_bar'])}")
        issue_links = ", ".join(f"[#{num}]({ISSUE_URL_BASE}/{num})" for num in item["evidence"]["issues"])
        path_refs = ", ".join(f"`{path}`" for path in item["evidence"]["paths"])
        lines.append("6. **Evidence**:")
        lines.append(f"   - Issues: {issue_links}")
        lines.append(f"   - Paths: {path_refs}")

    return "\n".join(lines) + "\n"


def check_files(root=ROOT, spec_rel=DEFAULT_SPEC, doc_rel=DEFAULT_DOC):
    """Validate YAML spec and verify generated Markdown matches byte-for-byte. Returns list of error strings."""
    root = Path(root)
    spec_path = root / spec_rel
    doc_path = root / doc_rel
    if not spec_path.is_file():
        return [f"missing spec file: {spec_rel}"]
    try:
        data = load_yaml_text(spec_path.read_text(encoding="utf-8"), source=str(spec_rel))
    except ValueError as exc:
        return [str(exc)]

    errors = validate_data(data, root=root)
    if errors:
        return errors

    expected = render_markdown(data)
    if not doc_path.is_file():
        return [
            f"missing generated doc {doc_rel}; run: python3 scripts/ci/cross_client_tracking.py --write"
        ]
    actual = doc_path.read_text(encoding="utf-8")
    if actual != expected:
        return [
            f"{doc_rel} is out of date with {spec_rel}; run: python3 scripts/ci/cross_client_tracking.py --write"
        ]
    return []


def write_doc(root=ROOT, spec_rel=DEFAULT_SPEC, doc_rel=DEFAULT_DOC):
    """Validate YAML spec and write deterministic Markdown output. Returns list of error strings."""
    root = Path(root)
    spec_path = root / spec_rel
    doc_path = root / doc_rel
    if not spec_path.is_file():
        return [f"missing spec file: {spec_rel}"]
    try:
        data = load_yaml_text(spec_path.read_text(encoding="utf-8"), source=str(spec_rel))
    except ValueError as exc:
        return [str(exc)]

    errors = validate_data(data, root=root)
    if errors:
        return errors

    rendered = render_markdown(data)
    doc_path.parent.mkdir(parents=True, exist_ok=True)
    doc_path.write_text(rendered, encoding="utf-8")
    return []


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--check", action="store_true", help="validate YAML, repo paths, and generated Markdown")
    mode.add_argument("--write", action="store_true", help="validate YAML and regenerate docs/cross-client-tracking.md")
    parser.add_argument("--root", type=Path, default=ROOT, help="repository root (default: detected repo root)")
    parser.add_argument("--spec", type=Path, default=DEFAULT_SPEC, help="repo-relative YAML spec path")
    parser.add_argument("--doc", type=Path, default=DEFAULT_DOC, help="repo-relative Markdown output path")
    args = parser.parse_args(argv)

    errors = (
        check_files(root=args.root, spec_rel=args.spec, doc_rel=args.doc)
        if args.check
        else write_doc(root=args.root, spec_rel=args.spec, doc_rel=args.doc)
    )
    if errors:
        for error in errors:
            print(f"cross-client-tracking: {error}", file=sys.stderr)
        return 1
    action = "verified" if args.check else "wrote"
    print(f"cross-client-tracking: {action} {args.doc} from {args.spec}")
    return 0


if __name__ == "__main__":
    sys.exit(main())

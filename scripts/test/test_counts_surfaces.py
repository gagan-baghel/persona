"""The counts surface table, spec/fixtures/counts/surfaces.json, kept in step with the code (#11900).

docs/plans/plan-derived-counts.md (section 3.5, step 4) asks for one row per surface that shows a count: the count it
draws, its scope, each client's code symbol and test, and whether drawing the manager's view would show today's number
(`matches`) or not (`differs`, naming the decision that settles it). The guard below holds the table to that:

- its shape: known clients, scopes and counts; a `differs` row names decisions the plan's section 6 lists, a `matches`
  row none; a row that draws a count whose rule waits on a decision differs, naming it;
- every count the counts view carries (schema/wire/counts.schema.json) names its producer, the adapter function in the
  manager that writes it, and only those do; the adapter's own test checks that the function writes exactly the counts
  that name it (step 7a);
- every code symbol is declared in its file, and every test file names its symbol;
- `matches` rows with the same label draw the same count;
- the replays' report surfaces (`replays`) are rows of each lane, read from keys every fixture case has, and a
  lane's mark in a case (`known_differences.<lane>`) on a key a surface reads is in that row's `decisions`;
- a replay's surfaces that draw the same count show one number in every case (the needs-you badge and header, D6);
- the `differs` rows only go down: the README states how many there are, and none is new against the base commit
  but in the change that records a decided refinement of a count it draws (the count's `refined_by`), naming it;
- a hub-fed surface (a row with `view`) names its fallback in no source file of its client but the fallback's own;
- check-fast runs this guard for every file the table names (scripts/ci/check_fast_map.py).

The unit tests run the guard on the real table, then seed each violation into a copy and check that it is caught.

    python3 -B scripts/test/test_counts_surfaces.py
"""

import copy
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts" / "ci"))
import check_fast_map  # noqa: E402

TABLE = "spec/fixtures/counts/surfaces.json"
SCHEMA = "schema/wire/counts.schema.json"
README = "spec/fixtures/counts/README.md"
PLAN = "docs/plans/plan-derived-counts.md"
SUITE = "scripts/test/test_counts_surfaces.py"

# Each client's source: the directories and extensions a fallback must not be named in outside its own file.
CLIENTS = {
    "ios": (("apple/",), (".swift",)),
    "android": (("android/",), (".kt", ".java")),
    "web": (("web/src/",), (".ts", ".tsx")),
    "desktop": (("desktop/src/", "web/src/"), (".ts", ".cts", ".mts", ".tsx")),
    "server": (("server/",), (".go",)),
    "harmony": (("harmony/", "native/app-core/"), (".ets", ".ts", ".rs")),
}
# A test or fixture file, which may name a fallback: the fallback's replay keeps it until the plan's step 13.
_TEST_PATH = re.compile(r"(^|/)(PersonaTests|PersonaUITests|Tests|tests|test|androidTest|testFixtures|testShadow|e2e)/"
                        r"|\.(test|spec)\.[cm]?[jt]sx?$|_test\.go$")
_SKIP_DIRS = {".git", "node_modules", "build", ".build", "dist", "DerivedData", "target", ".gradle"}
SCOPES = {"assistant", "unscoped", "default_manager", "manager", "each_assistant", "all_hubs", "list"}
STATUSES = ("matches", "differs")
ROW_KEYS = {"client", "surface", "label", "shown_on", "count", "scope", "code", "tests", "status", "why"}
COUNT_KEYS = {"rule", "pinned_by", "producer", "waits_on"}
COUNT_OPTIONAL_KEYS = {"refined_by"}
OPTIONAL_KEYS = {"decisions", "local", "view"}
_DECISION = re.compile(r"D[0-9]+")
_PLAN_DECISION = re.compile(r"^- \*\*(D[0-9]+)\*\*", re.M)
_README_COUNT = re.compile(r"`differs` rows today: ([0-9]+)")
_ADAPTER = re.compile(r"^//persona:layer adapter\s*$", re.M)

# How each language declares a name: a dotted symbol's every part must be declared in its file.
_DECLARATIONS = {
    ".swift": r"\b(?:func|var|let|case|class|struct|enum|actor|protocol|extension|typealias)\s+{name}\b",
    ".kt": r"\b(?:fun|val|var|class|object|interface|typealias)\s+(?:<[^>]*>\s*)?(?:[^\s(=:<]*(?:<[^>]*>)?\.)?{name}\b",
    ".java": r"\b(?:class|interface|enum|record|[\w<>\[\]]+)\s+{name}\s*[({=;]",
    ".ts": r"\b(?:function\*?|const|let|var|class|interface|type|enum)\s+{name}\b",
    ".go": r"\bfunc\s+(?:\([^)]*\)\s*)?{name}\b|\btype\s+{name}\b|\b(?:var|const)\s+{name}\b",
    ".rs": r"\b(?:fn|struct|enum|const|static|type|mod|trait)\s+{name}\b",
}
for _ext in (".tsx", ".js", ".mjs", ".cts", ".mts"):
    _DECLARATIONS[_ext] = _DECLARATIONS[".ts"]


def rid(row):
    """A row's id: <client>.<surface>."""
    return f"{row.get('client')}.{row.get('surface')}"


def declared(text, symbol, suffix):
    """Whether every part of a dotted symbol is declared in a source file's text; in Go, <Type>.<Method> is also a
    method the file declares on that type."""
    pattern = _DECLARATIONS.get(suffix)
    if pattern is None:
        return False
    parts = symbol.split(".")
    if suffix == ".go" and len(parts) == 2 and re.search(
            r"\bfunc\s+\(\s*\w*\s*\*?" + re.escape(parts[0]) + r"(?:\[[^\]]*\])?\s*\)\s*" + re.escape(parts[1]) + r"\b",
            text):
        return True
    return all(re.search(pattern.format(name=re.escape(part)), text) for part in parts)


def plan_decisions(plan_text):
    """The decisions the plan's section 6 lists (- **D<n>** …)."""
    start = plan_text.find("## 6.")
    end = plan_text.find("\n## ", start + 1)
    return set(_PLAN_DECISION.findall(plan_text[start:end if end > 0 else None])) if start >= 0 else set()


def differs(table):
    """The ids of the rows that differ."""
    return {rid(row) for row in table.get("surfaces", []) if isinstance(row, dict) and row.get("status") == "differs"}


def shape_problems(table, decisions, root):
    found = []
    if table.get("version") != 1:
        found.append("version: must be 1")
    counts = table.get("counts")
    if not isinstance(counts, dict) or not counts:
        return found + ["counts: missing"]
    for name, count in counts.items():
        if not isinstance(count, dict) or not COUNT_KEYS <= set(count) or set(count) - COUNT_KEYS - COUNT_OPTIONAL_KEYS:
            found.append(f"counts.{name}: needs rule, pinned_by, producer and waits_on, may have refined_by, and "
                         "nothing else")
            continue
        producer = count["producer"]
        if producer is not None and not (isinstance(producer, dict) and set(producer) == {"file", "symbol"}
                                         and all(isinstance(producer[k], str) and producer[k] for k in producer)):
            found.append(f"counts.{name}: producer is {{file, symbol}}, or null while the view does not carry it")
        refined = count.get("refined_by", [])
        if not isinstance(refined, list) or "refined_by" in count and not refined or any(
                d not in decisions for d in refined):
            found.append(f"counts.{name}: refined_by lists decisions of the plan's section 6")
        if count["rule"] is not None and not (isinstance(count["rule"], str) and count["rule"].strip()):
            found.append(f"counts.{name}: rule is a sentence, or null while it waits on a decision")
        if count["pinned_by"] is not None and not (root / str(count["pinned_by"])).is_dir():
            found.append(f"counts.{name}: pinned_by {count['pinned_by']} is not a fixture directory")
        if not isinstance(count["waits_on"], list) or any(d not in decisions for d in count["waits_on"]):
            found.append(f"counts.{name}: waits_on names a decision the plan's section 6 does not list")
        elif count["rule"] is None and not count["waits_on"]:
            found.append(f"counts.{name}: a count with no rule waits on a decision")
    rows = table.get("surfaces")
    if not isinstance(rows, list) or not rows:
        return found + ["surfaces: missing"]
    seen = set()
    for row in rows:
        if not isinstance(row, dict):
            found.append("surfaces: a row is not an object")
            continue
        name = rid(row)
        missing, extra = ROW_KEYS - set(row), set(row) - ROW_KEYS - OPTIONAL_KEYS
        if missing or extra:
            found.append(f"{name}: missing {sorted(missing)}, unknown {sorted(extra)}")
            continue
        if name in seen:
            found.append(f"{name}: listed twice")
        seen.add(name)
        if row["client"] not in CLIENTS:
            found.append(f"{name}: unknown client {row['client']}")
        if row["scope"] not in SCOPES:
            found.append(f"{name}: unknown scope {row['scope']}")
        for key in ("surface", "label", "shown_on", "why"):
            if not isinstance(row[key], str) or not row[key].strip():
                found.append(f"{name}: {key} is empty")
        if not isinstance(row["count"], list) or not row["count"] or any(c not in counts for c in row["count"]):
            found.append(f"{name}: count must list known count ids")
            continue
        if row["status"] not in STATUSES:
            found.append(f"{name}: status must be matches or differs")
            continue
        named = row.get("decisions")
        if row["status"] == "matches" and named is not None:
            found.append(f"{name}: a matches row names no decision")
        if row["status"] == "differs":
            if not isinstance(named, list) or not named:
                found.append(f"{name}: a differs row names the decisions that settle it")
                continue
            for decision in named:
                if not isinstance(decision, str) or not _DECISION.fullmatch(decision) or decision not in decisions:
                    found.append(f"{name}: {decision} is not a decision of the plan's section 6")
        for count in row["count"]:
            waits = counts[count]["waits_on"] if isinstance(counts.get(count), dict) else []
            if isinstance(counts.get(count), dict) and counts[count]["rule"] is None:
                if row["status"] != "differs" or not set(waits) <= set(named or []):
                    found.append(f"{name}: {count} has no rule until {', '.join(waits)}, so the row differs naming it")
        for key in ("code", "tests"):
            entries = row[key]
            if not isinstance(entries, list) or (key == "code" and not entries) or any(
                    not isinstance(e, dict) or set(e) != {"file", "symbol"} for e in entries):
                found.append(f"{name}: {key} lists {{file, symbol}} entries" + (", at least one" if key == "code" else ""))
        view = row.get("view")
        if view is not None and not (isinstance(view, dict) and set(view) == {"fallback"}
                                     and isinstance(view["fallback"], dict)
                                     and set(view["fallback"]) == {"file", "symbol"}):
            found.append(f"{name}: view is {{fallback: {{file, symbol}}}}")
    return found


def symbol_problems(table, root):
    found = []
    for row in table["surfaces"]:
        for entry in row["code"]:
            path = root / entry["file"]
            if not path.is_file():
                found.append(f"{rid(row)}: {entry['file']} does not exist")
            elif not declared(path.read_text(errors="replace"), entry["symbol"], path.suffix):
                found.append(f"{rid(row)}: {entry['file']} declares no {entry['symbol']}")
        for entry in row["tests"]:
            path = root / entry["file"]
            if not path.is_file():
                found.append(f"{rid(row)}: test {entry['file']} does not exist")
            elif not re.search(r"(?<![\w])" + re.escape(entry["symbol"]) + r"(?![\w])", path.read_text(errors="replace")):
                found.append(f"{rid(row)}: test {entry['file']} never names {entry['symbol']}")
    return found


def view_counts(root):
    """The count ids the counts view carries: the fields of its counts and of its totals in the schema."""
    defs = json.loads((root / SCHEMA).read_text(encoding="utf-8")).get("$defs", {})
    return (set((defs.get("CountsViewCounts") or {}).get("properties") or {}),
            set((defs.get("CountsViewTotals") or {}).get("properties") or {}))


def producer_problems(table, root):
    """Every count the view carries names the adapter function in the manager that writes it (D18 of the plan: the
    one place a wire count is written), and only those do. Which counts the function writes is its package's test's."""
    found = []
    if not (root / SCHEMA).is_file():
        return [f"{SCHEMA} does not exist"]
    counts, totals = view_counts(root)
    for name in sorted(counts ^ totals):
        found.append(f"{SCHEMA}: {name} is in one of counts and totals, not both")
    for name in sorted(counts - set(table["counts"])):
        found.append(f"{SCHEMA}: the view carries {name}, which counts does not list")
    for name, count in table["counts"].items():
        producer = count["producer"]
        if producer is None:
            if name in counts:
                found.append(f"counts.{name}: the view carries it ({SCHEMA}), so producer names the function that "
                             "writes it")
            continue
        if name not in counts:
            found.append(f"counts.{name}: names a producer, but the view carries no {name} ({SCHEMA})")
        path = root / producer["file"]
        if not (producer["file"].startswith("server/") and producer["file"].endswith(".go")
                and not producer["file"].endswith("_test.go")):
            found.append(f"counts.{name}: producer {producer['file']} is not a server Go file: the manager writes "
                         "every count")
        elif not path.is_file():
            found.append(f"counts.{name}: producer {producer['file']} does not exist")
        elif not declared(path.read_text(errors="replace"), producer["symbol"], ".go"):
            found.append(f"counts.{name}: producer {producer['file']} declares no {producer['symbol']}")
        elif not any(_ADAPTER.search(p.read_text(errors="replace")) for p in sorted(path.parent.glob("*.go"))
                     if not p.name.endswith("_test.go")):
            found.append(f"counts.{name}: producer {producer['file']} is not in an adapter package "
                         "(//persona:layer adapter): an adapter writes the wire's counts")
    return found


def label_problems(table):
    found, drawn = [], {}
    for row in table["surfaces"]:
        if row["status"] == "matches":
            drawn.setdefault(row["label"], {}).setdefault(tuple(row["count"]), []).append(rid(row))
    for label, ids in sorted(drawn.items()):
        if len(ids) > 1:
            found.append(f"label {label!r}: matches rows draw {len(ids)} counts: "
                         + "; ".join(f"{' + '.join(count)} ({', '.join(rows)})" for count, rows in sorted(ids.items())))
    return found


def _cases(root, fixture):
    directory = root / "spec" / "fixtures" / fixture
    files = sorted(directory.glob("*.json")) if directory.is_dir() else []
    return [case for path in files for case in json.loads(path.read_text()).get("cases", [])]


def replay_problems(table, root):
    found = []
    rows = {rid(row) for row in table["surfaces"]}
    for fixture, replay in (table.get("replays") or {}).items():
        cases = _cases(root, fixture)
        if not cases:
            found.append(f"replays.{fixture}: spec/fixtures/{fixture} has no cases")
            continue
        for lane in replay.get("lanes", []):
            if lane not in CLIENTS:
                found.append(f"replays.{fixture}: unknown lane {lane}")
        for surface, read in (replay.get("surfaces") or {}).items():
            for lane in replay.get("lanes", []):
                if f"{lane}.{surface}" not in rows:
                    found.append(f"replays.{fixture}: {lane} reports {surface}, which is not a row of the table")
            for key in (read.get("value"), read.get("keys")):
                if not key or any(key not in case.get("expected", {}) for case in cases):
                    found.append(f"replays.{fixture}.{surface}: not every case's expected has {key}")
            found += mark_problems(table, fixture, cases, replay, surface, read)
        found += same_count_problems(table, fixture, cases, replay)
    return found


def _number(value):
    """What a surface shows for a case's expected value: a list counts its rows."""
    return len(value) if isinstance(value, list) else value


def same_count_problems(table, fixture, cases, replay):
    """Surfaces one lane reports in a replay that draw the same count show one number in every case's `expected`
    (docs/design/PRINCIPLES.md, "Consistency first"): a needs-you case gives the Agents tab's badge and the section's
    header the same number (D6 of the plan). Marks are today's values and may differ until their decision lands."""
    found = []
    rows = {rid(row): row for row in table["surfaces"]}
    surfaces = replay.get("surfaces") or {}
    pairs = set()
    for lane in replay.get("lanes", []):
        drawn = {}
        for surface in surfaces:
            row = rows.get(f"{lane}.{surface}")
            if row is not None:
                drawn.setdefault(tuple(row["count"]), []).append(surface)
        for count, names in drawn.items():
            pairs.update((count, a, b) for i, a in enumerate(names) for b in names[i + 1:])
    for count, a, b in sorted(pairs):
        for case in cases:
            expected = case.get("expected", {})
            x, y = _number(expected.get(surfaces[a].get("value"))), _number(expected.get(surfaces[b].get("value")))
            if x != y:
                found.append(f"replays.{fixture}: case {case.get('name')} gives {a} {x} and {b} {y}, which both draw "
                             f"{' + '.join(count)}; one count shows one number on every surface that draws it")
    return found


def mark_problems(table, fixture, cases, replay, surface, read):
    """A lane's mark (known_differences.<lane>) that changes a key the surface reads makes the lane's row differ,
    naming the mark's decision: that row cannot match until the decision settles the mark."""
    found = []
    rows = {rid(row): row for row in table["surfaces"]}
    keys = {read.get("value"), read.get("keys")}
    for case in cases:
        expected = case.get("expected", {})
        for lane, mark in (case.get("known_differences") or {}).items():
            row = rows.get(f"{lane}.{surface}")
            if lane not in replay.get("lanes", []) or row is None or not isinstance(mark, dict):
                continue
            replaced = mark.get("replace") or {}
            if not any(key in replaced and replaced[key] != expected.get(key) for key in keys):
                continue
            decision = mark.get("decision")
            if row.get("status") != "differs" or decision not in (row.get("decisions") or []):
                found.append(f"{rid(row)}: {fixture}'s case {case.get('name')} marks it as {decision}, "
                             "which the row's decisions do not name")
    return found


def newly_refined(table, base_table):
    """{count id: the decisions its refined_by lists that the base's does not}: the refinements this change records."""
    base_counts = base_table.get("counts") if isinstance(base_table.get("counts"), dict) else {}
    out = {}
    for name, count in table["counts"].items():
        base = base_counts.get(name) if isinstance(base_counts.get(name), dict) else {}
        added = set(count.get("refined_by", [])) - set(base.get("refined_by") or [])
        if added:
            out[name] = added
    return out


def ratchet_problems(table, readme_text, base_table):
    """The `differs` rows only go down. A decided refinement of a count (D18 of the plan: it keeps its id) may make
    rows that matched differ, but only in the change that adds the decision to the count's refined_by, and only rows
    that name it: once the base lists it, no further row can come to differ by it."""
    found = []
    now = differs(table)
    stated = _README_COUNT.search(readme_text)
    if not stated:
        found.append(f"{README}: no \"`differs` rows today: N\" line")
    elif int(stated.group(1)) != len(now):
        found.append(f"{README}: says {stated.group(1)} `differs` rows; the table has {len(now)}")
    if base_table is not None:
        refined = newly_refined(table, base_table)
        rows = {rid(row): row for row in table["surfaces"]}

        def recorded_here(name):
            row = rows[name]
            return any(decision in refined.get(count, ()) for count in row["count"] for decision in row["decisions"])
        new = sorted(name for name in now - differs(base_table) if not recorded_here(name))
        if new:
            found.append("the `differs` rows only go down; new against the base commit: " + ", ".join(new)
                         + " (a row comes to differ only by a refinement its count's refined_by adds in this change)")
    return found


def client_sources(root, client):
    """A client's source files, tests left out, as repository paths."""
    roots, suffixes = CLIENTS[client]
    for top in roots:
        for directory, subdirs, names in os.walk(root / top):
            subdirs[:] = sorted(d for d in subdirs if d not in _SKIP_DIRS)
            for name in sorted(names):
                path = (Path(directory) / name).relative_to(root).as_posix()
                if path.endswith(suffixes) and not _TEST_PATH.search(path):
                    yield path


def fallback_problems(table, root):
    found = []
    for row in table["surfaces"]:
        view = row.get("view")
        if not view:
            continue
        fallback = view["fallback"]
        path = root / fallback["file"]
        if not path.is_file() or not declared(path.read_text(errors="replace"), fallback["symbol"], path.suffix):
            found.append(f"{rid(row)}: its fallback {fallback['symbol']} is not declared in {fallback['file']}")
            continue
        name = re.compile(r"(?<![\w])" + re.escape(fallback["symbol"].split(".")[-1]) + r"(?![\w])")
        for source in client_sources(root, row["client"]):
            if source != fallback["file"] and name.search((root / source).read_text(errors="replace")):
                found.append(f"{rid(row)}: {source} names its fallback {fallback['symbol']} outside {fallback['file']}")
    return found


def named_files(table):
    files = {entry["file"] for row in table["surfaces"] for key in ("code", "tests") for entry in row[key]}
    files |= {row["view"]["fallback"]["file"] for row in table["surfaces"] if row.get("view")}
    files |= {count["producer"]["file"] for count in table["counts"].values() if count.get("producer")}
    return sorted(files)


def check_fast_problems(table, checks):
    """check-fast runs this guard for the table, its README, the plan, the view's schema and every file the table
    names."""
    wanted = "suite:" + SUITE
    return [f"check-fast does not run {SUITE} for {path} (scripts/ci/check_fast_map.py)"
            for path in [TABLE, README, PLAN, SCHEMA, *named_files(table)] if wanted not in checks(path)]


def problems(root, table, readme_text, plan_text, base_table=None, checks=None):
    """Everything wrong with a table, as messages; [] when it holds."""
    found = shape_problems(table, plan_decisions(plan_text), root)
    if found:
        return found
    found += symbol_problems(table, root)
    found += producer_problems(table, root)
    found += label_problems(table)
    found += replay_problems(table, root)
    found += ratchet_problems(table, readme_text, base_table)
    found += fallback_problems(table, root)
    if checks is not None:
        found += check_fast_problems(table, checks)
    return found


def _git(root, *args):
    return subprocess.run(["git", *args], cwd=root, capture_output=True, text=True, timeout=60)


def base_table(root=ROOT):
    """The table at the base commit (CI_BASE_SHA, else the merge base with origin's default branch), or None: no base
    here, or the table is new there.

    Whether the table is at the base comes from the tree, not from reading it: the scripts shards' checkout is
    blobless (#12753), so the base's copy of a changed table is fetched on first read, and a failed fetch must not
    count as "new there" (which would skip the only-go-down check)."""
    base = os.environ.get("CI_BASE_SHA", "").strip()
    if not base:
        for ref in ("refs/remotes/origin/HEAD", "refs/remotes/origin/main"):
            merge = _git(root, "merge-base", "HEAD", ref)
            if merge.returncode == 0:
                base = merge.stdout.strip()
                break
    if not base:
        return None
    listed = _git(root, "ls-tree", "-z", "--full-tree", base, "--", TABLE)
    if listed.returncode != 0:
        raise RuntimeError(f"cannot read the tree of the base commit {base}: {listed.stderr.strip()}")
    if not any(entry.partition("\t")[2] == TABLE for entry in listed.stdout.split("\0")):
        return None
    shown = _git(root, "show", f"{base}:{TABLE}")
    if shown.returncode != 0:
        raise RuntimeError(f"cannot read {base}:{TABLE}: {shown.stderr.strip()}")
    return json.loads(shown.stdout)


def _read(path):
    return (ROOT / path).read_text(encoding="utf-8")


class RealTableTests(unittest.TestCase):
    def test_the_table_holds(self):
        table = json.loads(_read(TABLE))
        self.assertEqual([], problems(ROOT, table, _read(README), _read(PLAN), base_table(), check_fast_map.checks))

    def test_every_surface_of_the_plans_inventory_is_a_row(self):
        # The plan's section 2 names each place a count is drawn; these are its rows' symbols, one per surface.
        symbols = {entry["symbol"] for row in json.loads(_read(TABLE))["surfaces"] for entry in row["code"]}
        for symbol in ("AppModel.resolvedTabBadges", "AgentsNeedsYou.rows", "InboxStore.unreadCount",
                       "InboxStore.actionCount", "AppModel.todoNavigationCount", "AppModel.assistantBadges",
                       "AppModel.appIconCount", "WatchPet.status", "IntentPicker.waiting", "VisionShell",
                       "ShellCounts.agentRows", "agentNeedsYouRows", "inboxUnreadCount", "ShellCounts.todos",
                       "ShellCounts.waiting", "assistantRequests", "stateCounts", "useScopedCounts", "badgeCount",
                       "ownerBadge", "waitingAgents", "setBadge", "islandState", "AgentsNeedsYou", "linkAttention",
                       "tellInboxNeedsYou", "Counts", "treeCounts", "project_impl"):
            self.assertIn(symbol, symbols)


class BaseTableTests(unittest.TestCase):
    """The base's table in a blobless clone, as the scripts shards check it out (#12753)."""

    def test_a_base_table_that_cannot_be_fetched_is_an_error_not_a_new_table(self):
        with tempfile.TemporaryDirectory() as directory, mock.patch.dict(os.environ):
            os.environ.pop("CI_BASE_SHA", None)
            work = Path(directory)
            source, origin, clone = work / "source", work / "origin.git", work / "clone"
            table = source / TABLE

            def git(*args, cwd=source):
                subprocess.run(["git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com",
                                "-c", "core.hooksPath=/dev/null", *args], cwd=cwd, check=True, capture_output=True,
                               timeout=60)
            source.mkdir()
            (source / "README.md").write_text("fixture\n")
            git("init", "-q", "-b", "main")
            git("add", ".")
            git("commit", "-q", "-m", "no table yet")
            table.parent.mkdir(parents=True)
            table.write_text('{"surfaces": ["base"]}\n')
            git("add", ".")
            git("commit", "-q", "-m", "the table")
            git("checkout", "-q", "-b", "change")
            table.write_text('{"surfaces": ["changed"]}\n')
            git("commit", "-q", "-am", "change the table")
            git("checkout", "-q", "main")
            git("clone", "-q", "--bare", str(source), str(origin), cwd=work)
            git("config", "uploadpack.allowFilter", "true", cwd=origin)
            git("clone", "-q", "--filter=blob:none", "--branch", "change", origin.as_uri(), str(clone), cwd=work)
            git("remote", "set-url", "origin", (work / "gone.git").as_uri(), cwd=clone)
            with self.assertRaisesRegex(RuntimeError, "cannot read"):
                base_table(clone)
            git("remote", "set-url", "origin", origin.as_uri(), cwd=clone)
            self.assertEqual({"surfaces": ["base"]}, base_table(clone))
            # Against a base without the table, the table is new there, which the tree says without a fetch.
            git("remote", "set-url", "origin", (work / "gone.git").as_uri(), cwd=clone)
            git("update-ref", "refs/remotes/origin/main", "refs/remotes/origin/main~1", cwd=clone)
            self.assertIsNone(base_table(clone))


class SeededViolationTests(unittest.TestCase):
    """Each rule, broken on purpose in a small tree of its own."""

    PLAN_TEXT = "# Plan\n\n## 6. Open decisions for maintainers\n\n- **D1** One rule.\n- **D7** The Inbox unit.\n\n## 7. Out\n"
    FILES = {
        "apple/App/Badges.swift": "enum Badges {\n    static func agents() -> Int { 1 }\n}\n",
        "apple/App/Fallback.swift": "enum AgentsFallback {\n    static func badge() -> Int { 1 }\n}\n",
        "apple/App/Other.swift": "let n = 2\n",
        "apple/PersonaTests/BadgesTests.swift": "struct BadgesTests { func a() { _ = AgentsFallback.badge() } }\n",
        "web/src/lib/inbox.ts": "export function badgeCount(items: number[]): number { return items.length; }\n",
        "web/src/lib/inbox.test.ts": "import { badgeCount } from './inbox';\n",
        "server/internal/live/live.go": "package live\n\nfunc (s *Service) needsYou() int { return 1 }\n",
        "server/internal/live/liveadapt/doc.go": "// Package liveadapt.\n//\n//persona:layer adapter\npackage liveadapt\n",
        "server/internal/live/liveadapt/view.go": "package liveadapt\n\nfunc (f *Fleet) View() int { return 1 }\n",
        SCHEMA: json.dumps({"$defs": {"CountsViewCounts": {"properties": {"agents": {}}},
                                      "CountsViewTotals": {"properties": {"agents": {}}}}}),
        "spec/fixtures/cases/cases.json": json.dumps({"version": 1, "cases": [
            {"name": "one", "expected": {"rows": [{"id": "a", "cards": []}], "badge": 1}},
            {"name": "marked", "expected": {"rows": [], "badge": 0},
             "known_differences": {"ios": {"decision": "D1", "why": "Bounded lists.", "replace": {"badge": 1}}}}]}),
    }
    TABLE = {
        "version": 1,
        "counts": {
            "agents": {"rule": "Agents that wait.", "pinned_by": "spec/fixtures/cases",
                       "producer": {"file": "server/internal/live/liveadapt/view.go", "symbol": "Fleet.View"},
                       "waits_on": []},
            "unread": {"rule": "Unread items.", "pinned_by": None, "producer": None, "waits_on": ["D7"]},
            "persona": {"rule": None, "pinned_by": None, "producer": None, "waits_on": ["D1"]},
        },
        "replays": {"cases": {"lanes": ["ios"], "surfaces": {"tab": {"value": "badge", "keys": "rows"}}}},
        "surfaces": [
            {"client": "ios", "surface": "tab", "label": "Agents", "shown_on": "the tab", "count": ["agents"],
             "scope": "assistant", "code": [{"file": "apple/App/Badges.swift", "symbol": "Badges.agents"}],
             "tests": [{"file": "apple/PersonaTests/BadgesTests.swift", "symbol": "BadgesTests"}],
             "status": "differs", "decisions": ["D1"], "why": "Bounded lists."},
            {"client": "server", "surface": "live", "label": "Agents", "shown_on": "the Live Activity",
             "count": ["agents"], "scope": "default_manager",
             "code": [{"file": "server/internal/live/live.go", "symbol": "needsYou"}], "tests": [],
             "status": "matches", "why": "Its rule."},
            {"client": "web", "surface": "inbox", "label": "Inbox", "shown_on": "the sidebar", "count": ["unread"],
             "scope": "assistant", "code": [{"file": "web/src/lib/inbox.ts", "symbol": "badgeCount"}],
             "tests": [{"file": "web/src/lib/inbox.test.ts", "symbol": "badgeCount"}],
             "status": "matches", "why": "Unread."},
            {"client": "ios", "surface": "persona", "label": "Persona", "shown_on": "the Persona tab",
             "count": ["persona"], "scope": "assistant",
             "code": [{"file": "apple/App/Badges.swift", "symbol": "Badges"}], "tests": [],
             "status": "differs", "decisions": ["D1"], "why": "Waits on D1."},
        ],
    }
    README_TEXT = "Rows.\n\n`differs` rows today: 2.\n"

    @classmethod
    def setUpClass(cls):
        cls.temp = tempfile.TemporaryDirectory(prefix="counts-surfaces-")
        cls.root = Path(cls.temp.name)
        for path, text in cls.FILES.items():
            (cls.root / path).parent.mkdir(parents=True, exist_ok=True)
            (cls.root / path).write_text(text)

    @classmethod
    def tearDownClass(cls):
        cls.temp.cleanup()

    def run_guard(self, table=None, readme=None, base=None, checks=None):
        return problems(self.root, table or self.TABLE, self.README_TEXT if readme is None else readme,
                        self.PLAN_TEXT, base, checks)

    def broken(self, change):
        table = copy.deepcopy(self.TABLE)
        change(table)
        return table

    def assertCaught(self, table, *words, **kwargs):
        found = self.run_guard(table, **kwargs)
        self.assertTrue(any(all(word in line for word in words) for line in found), found)

    def test_the_seed_table_holds(self):
        self.assertEqual([], self.run_guard(checks=lambda path: ["suite:" + SUITE]))

    def test_a_missing_file_or_an_undeclared_symbol(self):
        self.assertCaught(self.broken(lambda t: t["surfaces"][0]["code"][0].update(file="apple/App/Gone.swift")),
                          "Gone.swift", "does not exist")
        self.assertCaught(self.broken(lambda t: t["surfaces"][0]["code"][0].update(symbol="Badges.renamed")),
                          "declares no Badges.renamed")
        # A name that is only used, not declared, is not there.
        self.assertCaught(self.broken(lambda t: t["surfaces"][0]["code"][0].update(file="apple/App/Other.swift",
                                                                                   symbol="Badges")),
                          "declares no Badges")
        self.assertCaught(self.broken(lambda t: t["surfaces"][1]["code"][0].update(symbol="Service.gone")),
                          "declares no Service.gone")
        self.assertCaught(self.broken(lambda t: t["surfaces"][0]["tests"][0].update(symbol="GoneTests")),
                          "never names GoneTests")

    def test_matches_rows_with_one_label_draw_one_count(self):
        def same_label(t):
            t["surfaces"][2]["label"] = "Agents"
        self.assertCaught(self.broken(same_label), "label 'Agents'", "2 counts")
        # A differs row under the label is the known difference, not a conflict.
        def differing(t):
            same_label(t)
            t["surfaces"][2].update(status="differs", decisions=["D7"])
        self.assertEqual([], self.run_guard(self.broken(differing), readme="`differs` rows today: 3"))

    def test_differs_rows_only_go_down(self):
        self.assertCaught(self.TABLE, "says 5", "has 2", readme="`differs` rows today: 5")
        self.assertCaught(self.TABLE, "no \"`differs` rows today: N\" line", readme="Rows.\n")
        def new_difference(t):
            t["surfaces"][2].update(status="differs", decisions=["D7"])
        self.assertCaught(self.broken(new_difference), "only go down", "web.inbox",
                          readme="`differs` rows today: 3", base=self.TABLE)
        # Fewer is fine: a row that came to match leaves the list.
        def fewer(t):
            t["surfaces"][0]["status"] = "matches"
            del t["surfaces"][0]["decisions"]
            t["replays"] = {}  # the seed's mark on ios.tab goes with it, as a real one would
        self.assertEqual([], self.run_guard(self.broken(fewer), readme="`differs` rows today: 1", base=self.TABLE))

    def test_a_decided_refinement_lets_rows_differ_only_in_its_own_change(self):
        def refined(t, decision="D1"):
            t["counts"]["agents"]["refined_by"] = ["D1"]
            t["surfaces"][1].update(status="differs", decisions=[decision])
        readme = "`differs` rows today: 3"
        # The change that adds D1 to the count's refined_by may make a row that drew it differ, naming D1.
        self.assertEqual([], self.run_guard(self.broken(refined), readme=readme, base=self.TABLE))
        # Once the base lists the refinement, no further row comes to differ by it.
        base = self.broken(lambda t: t["counts"]["agents"].update(refined_by=["D1"]))
        self.assertCaught(self.broken(refined), "only go down", "server.live", readme=readme, base=base)
        # A row that names another decision is a new difference all the same.
        self.assertCaught(self.broken(lambda t: refined(t, "D7")), "only go down", "server.live", readme=readme,
                          base=self.TABLE)
        # Nor does a refinement of one count let a row that draws another differ.
        def other_count(t):
            t["counts"]["agents"]["refined_by"] = ["D7"]
            t["surfaces"][2].update(status="differs", decisions=["D7"])
        self.assertCaught(self.broken(other_count), "only go down", "web.inbox", readme=readme, base=self.TABLE)
        # refined_by lists decisions of the plan, at least one.
        self.assertCaught(self.broken(lambda t: t["counts"]["agents"].update(refined_by=["D99"])),
                          "counts.agents", "refined_by")
        self.assertCaught(self.broken(lambda t: t["counts"]["agents"].update(refined_by=[])),
                          "counts.agents", "refined_by")
        self.assertCaught(self.broken(lambda t: t["counts"]["agents"].update(extra=1)), "counts.agents",
                          "nothing else")

    def test_every_count_the_view_carries_names_its_producer(self):
        # A planted table missing the producer of a count the view carries.
        self.assertCaught(self.broken(lambda t: t["counts"]["agents"].update(producer=None)),
                          "counts.agents", "the view carries it", "producer")
        # A producer for a count the view does not carry.
        self.assertCaught(self.broken(lambda t: t["counts"]["unread"].update(
            producer={"file": "server/internal/live/liveadapt/view.go", "symbol": "Fleet.View"})),
            "counts.unread", "the view carries no unread")
        # A producer that is not there, not the manager's, or not an adapter's.
        self.assertCaught(self.broken(lambda t: t["counts"]["agents"]["producer"].update(symbol="Fleet.Gone")),
                          "counts.agents", "declares no Fleet.Gone")
        self.assertCaught(self.broken(lambda t: t["counts"]["agents"]["producer"].update(
            file="server/internal/live/liveadapt/gone.go")), "counts.agents", "does not exist")
        self.assertCaught(self.broken(lambda t: t["counts"]["agents"]["producer"].update(
            file="web/src/lib/inbox.ts", symbol="badgeCount")), "counts.agents", "not a server Go file")
        self.assertCaught(self.broken(lambda t: t["counts"]["agents"]["producer"].update(
            file="server/internal/live/live.go", symbol="needsYou")), "counts.agents", "not in an adapter package")
        self.assertCaught(self.broken(lambda t: t["counts"]["agents"].update(producer="Fleet.View")),
                          "counts.agents", "producer is {file, symbol}")
        self.assertCaught(self.broken(lambda t: t["counts"]["agents"].pop("producer")),
                          "counts.agents", "needs rule, pinned_by, producer and waits_on")
        # A count the view carries that the table does not list, and one in counts but not totals.
        schema = self.root / SCHEMA
        try:
            schema.write_text(json.dumps({"$defs": {
                "CountsViewCounts": {"properties": {"agents": {}, "inbox_action": {}}},
                "CountsViewTotals": {"properties": {"agents": {}}}}}))
            self.assertCaught(self.TABLE, SCHEMA, "the view carries inbox_action, which counts does not list")
            self.assertCaught(self.TABLE, SCHEMA, "inbox_action is in one of counts and totals")
        finally:
            schema.write_text(self.FILES[SCHEMA])

    def test_a_differs_row_names_a_decision_of_the_plan(self):
        self.assertCaught(self.broken(lambda t: t["surfaces"][0].pop("decisions")), "names the decisions")
        self.assertCaught(self.broken(lambda t: t["surfaces"][0].update(decisions=["D99"])), "D99")
        self.assertCaught(self.broken(lambda t: t["surfaces"][1].update(decisions=["D1"])), "names no decision")

    def test_a_count_with_no_rule_cannot_match(self):
        def matching(t):
            t["surfaces"][3]["status"] = "matches"
            del t["surfaces"][3]["decisions"]
        self.assertCaught(self.broken(matching), "ios.persona", "no rule until D1")

    def test_the_shape(self):
        self.assertCaught(self.broken(lambda t: t["surfaces"][0].update(client="tvos")), "unknown client tvos")
        self.assertCaught(self.broken(lambda t: t["surfaces"][0].update(scope="planet")), "unknown scope planet")
        self.assertCaught(self.broken(lambda t: t["surfaces"][0].update(count=["agents_typo"])), "known count ids")
        self.assertCaught(self.broken(lambda t: t["surfaces"].append(copy.deepcopy(t["surfaces"][0]))), "listed twice")
        self.assertCaught(self.broken(lambda t: t["surfaces"][0].pop("why")), "missing ['why']")
        self.assertCaught(self.broken(lambda t: t["counts"]["agents"].update(pinned_by="spec/fixtures/gone")),
                          "not a fixture directory")

    def test_the_replays_report_rows_of_the_table(self):
        self.assertCaught(self.broken(lambda t: t["replays"]["cases"]["lanes"].append("android")),
                          "android reports tab")
        self.assertCaught(self.broken(lambda t: t["replays"]["cases"]["surfaces"]["tab"].update(keys="badge_rows")),
                          "badge_rows")

    def test_a_lanes_mark_on_a_surface_is_in_its_rows_decisions(self):
        self.assertCaught(self.broken(lambda t: t["surfaces"][0].update(decisions=["D7"])),
                          "ios.tab", "marked", "D1")

        def matching(t):
            t["surfaces"][0]["status"] = "matches"
            del t["surfaces"][0]["decisions"]
        self.assertCaught(self.broken(matching), "ios.tab", "marked", "D1", readme="`differs` rows today: 1.\n")
        # A mark on a key the surface does not read leaves the row alone.
        self.assertEqual([], mark_problems(self.TABLE, "cases", [
            {"name": "other", "expected": {"rows": [], "badge": 0, "extra": 0},
             "known_differences": {"ios": {"decision": "D7", "replace": {"extra": 1}}}}],
            self.TABLE["replays"]["cases"], "tab", {"value": "badge", "keys": "rows"}))

    def test_surfaces_that_draw_one_count_show_one_number(self):
        def section(t, count="agents"):
            t["surfaces"].append({**copy.deepcopy(t["surfaces"][0]), "surface": "section", "count": [count]})
            t["replays"]["cases"]["surfaces"]["section"] = {"value": "header", "keys": "rows"}
        table = self.broken(section)
        replay = table["replays"]["cases"]
        split = [{"name": "split", "expected": {"rows": [{"id": "a"}, {"id": "b"}], "badge": 1, "header": 2}}]
        found = same_count_problems(table, "cases", split, replay)
        self.assertEqual(1, len(found), found)
        self.assertTrue(all(w in found[0] for w in ("split", "section 2", "tab 1", "agents")), found)
        # One number, or a mark at today's split: nothing to say.
        one = [{"name": "one", "expected": {"rows": [{"id": "a"}, {"id": "b"}], "badge": 1, "header": 1},
                "known_differences": {"ios": {"decision": "D1", "replace": {"header": 2}}}}]
        self.assertEqual([], same_count_problems(table, "cases", one, replay))
        # A list value counts its rows.
        listed = self.broken(lambda t: (section(t), t["replays"]["cases"]["surfaces"]["section"].update(value="rows")))
        self.assertEqual([], same_count_problems(listed, "cases", [
            {"name": "rows", "expected": {"rows": [{"id": "a"}], "badge": 1}}], listed["replays"]["cases"]))
        # Surfaces that draw different counts may differ.
        other = self.broken(lambda t: section(t, "unread"))
        self.assertEqual([], same_count_problems(other, "cases", split, other["replays"]["cases"]))
        # The real table's needs-you replay: the Agents tab's badge and the section's header (D6).
        real = json.loads(_read(TABLE))
        self.assertEqual([], same_count_problems(real, "needs-you", _cases(ROOT, "needs-you"), real["replays"]["needs-you"]))

    def test_a_hub_fed_surface_names_its_fallback_only_in_the_fallback_file(self):
        def fed(t):
            t["surfaces"][0]["view"] = {"fallback": {"file": "apple/App/Fallback.swift", "symbol": "AgentsFallback.badge"}}
        # Its own file and the tests may name it.
        self.assertEqual([], self.run_guard(self.broken(fed)))
        (self.root / "apple/App/Other.swift").write_text("let n = AgentsFallback.badge()\n")
        try:
            self.assertCaught(self.broken(fed), "apple/App/Other.swift names its fallback AgentsFallback.badge")
        finally:
            (self.root / "apple/App/Other.swift").write_text(self.FILES["apple/App/Other.swift"])
        def gone(t):
            t["surfaces"][0]["view"] = {"fallback": {"file": "apple/App/Fallback.swift", "symbol": "AgentsFallback.gone"}}
        self.assertCaught(self.broken(gone), "is not declared")

    def test_check_fast_runs_the_guard_for_every_named_file(self):
        found = self.run_guard(checks=lambda path: [] if path == "web/src/lib/inbox.ts" else ["suite:" + SUITE])
        self.assertEqual([f"check-fast does not run {SUITE} for web/src/lib/inbox.ts (scripts/ci/check_fast_map.py)"],
                         found)

    def test_declarations_by_language(self):
        self.assertTrue(declared("nonisolated extension AgentsNeedsYou {\n static func badge(", "AgentsNeedsYou.badge",
                                 ".swift"))
        self.assertTrue(declared("internal class ShellCounts(\n    fun agentRows(", "ShellCounts.agentRows", ".kt"))
        self.assertTrue(declared("private fun List<NeedsYouRow>.ids(): X", "ids", ".kt"))
        self.assertTrue(declared("export function stateCounts(all) {", "stateCounts", ".ts"))
        self.assertTrue(declared("func (s *Service) tellInboxNeedsYou() {", "tellInboxNeedsYou", ".go"))
        self.assertTrue(declared("func (f *Fleet) View(t fleetcount.Tally) X {", "Fleet.View", ".go"))
        self.assertTrue(declared("func (f Fleet) View() X {", "Fleet.View", ".go"))
        self.assertFalse(declared("func (f *Other) View() X {", "Fleet.View", ".go"))
        self.assertTrue(declared("type treeCounts struct {", "treeCounts", ".go"))
        self.assertTrue(declared("fn counts(base: &[Row]) -> Counts {", "counts", ".rs"))
        self.assertFalse(declared("let n = stateCounts(all)", "stateCounts", ".ts"))
        self.assertFalse(declared("x := needsYou(a)", "needsYou", ".go"))


if __name__ == "__main__":
    unittest.main()

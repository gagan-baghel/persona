#!/usr/bin/env python3
"""Run the largest server packages' tests in concurrent `go test -run` partitions (docs/operations/testing.md, "Hosted CI").

internal/node runs about 2,400 top-level tests one after another and internal/assistant about 4,100 (almost none call
t.Parallel: most swap a package variable or the environment), so each serial run outgrew Go's ten-minute -timeout and
CI's ten-minute step (#5328, #5594, #7644). CI's shards (scripts/ci/server-shards.py), the release build
(scripts/release/build_hub_release.py) and test-server.sh (go_test_partitioned.py) all split them here, so they cannot
drift. Each partition is a whole `go test` process with an exact `-run '^(A|B|…)$'` list: every listed test runs in
exactly one of them, and subtests follow their parent.
"""
import math
import os
from pathlib import Path
import re
import shlex
import subprocess
from dataclasses import dataclass

# The packages split into partitions and how many processes share each one's tests; each partition keeps the caller's
# -p and its own -timeout. internal/node has grown beyond two processes: 4,096 tests took about 569 and 572 seconds in
# its two partitions before the unchanged 600-second lane cut both off while their subtests were still advancing.
# Three keeps every test exactly once. internal/assistant took 570 s serially on the hub machine (#7644); its tests
# mostly wait on timers and Postgres. By 2026-11-22 it had about 7,300 tests and three partitions took 420 to 500 s
# each on the CI machine while using about 13% of a core each; with the test database's fsync off
# (scripts/ci/server.sh), eight took at most 165 s, with the same CPU time. internal/node, likewise mostly waiting
# (4,300 tests, about 1,060 s of test time, under a core and a half of CPU): three took 360 s, six 186 s.
# internal/devices (about 580 tests, 260 s in one process, mostly link-switch timers) and internal/extmgr (about 1,040
# tests, 145 s) were the other shard's longest packages once the database stopped syncing; three each took 106 s and
# 59 s. internal/hub (about 2,000 tests) took 283 s in one process beside the other managers' partitions; three took
# 112 s. internal/voice, now internal/modules/voice (about 300 tests, many playing audio in real time) then held the managers shard: 314 s in one
# process for under ten seconds of CPU; four took 97 s. internal/db (about 440 tests, isolated per process via
# dbtest.Main) took 175 s serially in core-other; four partitions bring it in line with devices and extmgr.
PACKAGES = {"./internal/node": 6, "./internal/assistant": 8, "./internal/hub": 3, "./internal/devices": 4,
            "./internal/extmgr": 3, "./internal/modules/voice": 4, "./internal/db": 4}
# With the CPUs to spare, internal/assistant and internal/node split further (#26368): on the test machine pinned to 16
# CPUs, assistant took 216 s in 8 partitions and 132 s in 16, node 321 s in 6 and 200 s in 12, with the same passes and
# failures. Each process mostly waits on timers and Postgres, but the count still follows the CPUs the run may use: a
# package gets max(PACKAGES, min(UP_TO, CPUs)), so CI's 4-CPU runners keep 8 and 6, and a 16-CPU or larger machine (a
# lane's Mac, the hub's pre-deploy run) gets 16 and 12. internal/node's own split (partition_test.go) follows the
# same rule.
UP_TO = {"./internal/node": 12, "./internal/assistant": 16}
# The PACKAGES whose plain `go test` (no -run) splits itself: internal/node's TestMain lists its tests and runs them in
# concurrent processes of its own binary, as many as partition_count gives here (server/internal/node/partition_test.go,
# #5734, #26368). go_test_partitioned.py leaves them to that split when it expands a `<dir>/...` argument. Named on
# their own or under ./... they are partitioned here.
SPLITS_ITSELF = {"./internal/node"}
# What `go test -run` selects: tests, examples and fuzz seeds. Benchmarks need -bench and are not listed here.
TEST_NAME = re.compile(r"(?:Test|Example|Fuzz)\w*")
# One argv string must stay well below Linux's 128 KiB limit for a single argument (MAX_ARG_STRLEN).
MAX_PATTERN = 100_000

# The assistant root package's shard tags (server/internal/archguard/assistant_shard_test.go) split its tagged test
# files into exclusive clusters. Group 0 uses `-tags assistant_shard` to compile only the untagged test files.
# Compile measurements confirmed the five groups below for the fourteen tagged clusters.
# Every cluster must occur exactly once; assistant_tag_group_specs validates that against the Go source and refuses
# to run if the two disagree, rather than silently compiling the whole package.
ASSISTANT_PACKAGE = "./internal/assistant"
ASSISTANT_SHARD_SOURCE = (Path(__file__).resolve().parents[2] /
                          "server/internal/archguard/assistant_shard_test.go")
ASSISTANT_SHARD_GROUPS = (
    ("inbox", "approvals_asks", "launcher"),
    ("todo", "schedule", "tools_prompts"),
    ("fleet", "models"),
    ("task", "channels_ext", "cards_views"),
    ("supervise", "conversation", "repo_pr"),
)


def parse_shard_clusters(source, variable="assistantShardClusters"):
    """The quoted cluster names in the archguard's []string declaration. Fail closed when the declaration cannot be
    found: a renamed guard must be updated here, not bypassed by falling back to a full-package compile."""
    match = re.search(
        r"var\s+" + re.escape(variable) + r"\s*(?:\[\]string)?\s*=\s*\[\]string\s*\{(?P<body>.*?)\}",
        source, re.S)
    if match is None:
        raise ValueError(f"could not parse {variable} from the assistant shard guard")
    body = re.sub(r"//[^\n]*", "", match.group("body"))
    clusters = re.findall(r'"([^"]+)"', body)
    if not clusters:
        raise ValueError(f"{variable} in the assistant shard guard is empty")
    return tuple(clusters)


def validate_shard_groups(clusters, groups):
    """Every cluster in exactly one group, with no unknown or duplicate entry. Returns normalized tuples; raises
    ValueError naming the mismatch instead of allowing a silent coverage gap."""
    clusters = tuple(clusters)
    if not clusters:
        raise ValueError("the assistant shard cluster list is empty")
    repeated_clusters = sorted({name for name in clusters if clusters.count(name) > 1})
    if repeated_clusters:
        raise ValueError("the assistant shard guard repeats clusters: " + ", ".join(repeated_clusters))
    cluster_set = set(clusters)
    flat = []
    for index, group in enumerate(groups, 1):
        group = tuple(group)
        if not group:
            raise ValueError(f"assistant shard group {index} is empty")
        flat.extend(group)
    seen = set()
    repeated = set()
    for name in flat:
        if name in seen:
            repeated.add(name)
        seen.add(name)
    missing = sorted(cluster_set - seen)
    unknown = sorted(seen - cluster_set)
    if repeated or missing or unknown or len(flat) != len(clusters):
        problems = []
        if missing:
            problems.append("missing=" + ",".join(missing))
        if unknown:
            problems.append("unknown=" + ",".join(unknown))
        if repeated:
            problems.append("repeated=" + ",".join(sorted(repeated)))
        raise ValueError("assistant shard groups do not cover the guard's clusters exactly once (" +
                         "; ".join(problems) + "); refusing to fall back to a full-package compile")
    return tuple(tuple(group) for group in groups)


def assistant_tag_group_specs(source_path=ASSISTANT_SHARD_SOURCE):
    """(label, tags) for group 0 and the five tagged groups. The labels are log/phase suffixes; the tags always
    include assistant_shard and one assistant_<cluster> per cluster in the group."""
    clusters = parse_shard_clusters(Path(source_path).read_text(encoding="utf-8"))
    groups = validate_shard_groups(clusters, ASSISTANT_SHARD_GROUPS)
    specs = [("0", ("assistant_shard",))]
    for index, group in enumerate(groups, 1):
        specs.append((str(index), ("assistant_shard",) + tuple("assistant_" + cluster for cluster in group)))
    return tuple(specs)


def _tag_values(value):
    return [part for part in re.split(r"[,\s]+", value.strip()) if part]


def _tags_from_args(args):
    values = []
    index = 0
    while index < len(args):
        arg = args[index]
        if arg in ("-tags", "--tags"):
            if index + 1 >= len(args):
                raise ValueError(f"{arg} is missing its value while merging build tags")
            values.extend(_tag_values(args[index + 1]))
            index += 2
            continue
        for prefix in ("-tags=", "--tags="):
            if arg.startswith(prefix):
                values.extend(_tag_values(arg[len(prefix):]))
                break
        index += 1
    return values


def merge_tag_flags(flags=(), extra_tags=(), env=None):
    """flags with one trailing -tags argument containing the union of their tags, GOFLAGS tags and extra_tags.
    Appending last makes the merged value win over an earlier -tags in flags or GOFLAGS; unrelated flags and their
    order are untouched. With no extra_tags, flags are returned unchanged so existing commands keep their shape."""
    flags = list(flags)
    extra_tags = [tag for tag in extra_tags if tag]
    if not extra_tags:
        return flags
    environment = os.environ if env is None else env
    tags = _tags_from_args(flags)
    goflags = (environment or {}).get("GOFLAGS", "")
    if goflags:
        try:
            tags.extend(_tags_from_args(shlex.split(goflags)))
        except ValueError:
            raise ValueError("could not parse GOFLAGS while merging build tags; refusing to replace them") from None
    tags.extend(extra_tags)
    merged = list(dict.fromkeys(tags))
    return [*flags, "-tags", ",".join(merged)]


@dataclass(frozen=True)
class TagGroupPartitions:
    """One listed tag group after baseline subtraction: its effective test names and exact -run patterns. Empty
    groups keep an entry with no patterns so callers can print and align every configured phase."""
    label: str
    tags: tuple
    test_names: tuple
    patterns: tuple


def _unique_names(test_names, label, package):
    if len(set(test_names)) != len(test_names):
        raise ValueError(f"go test -list repeated a test name in {package} tag group {label}")
    return list(test_names)


def _minimum_pattern_partitions(test_names, package):
    """The fewest partitions whose exact -run argv stays below MAX_PATTERN. The byte total is only a starting
    estimate (round-robin groups are not byte-balanced), so verify with patterns() and increase if necessary."""
    if not test_names:
        return 0
    name_bytes = sum(len(name.encode("utf-8")) + 1 for name in test_names) + 4  # separators and ^(...)$
    count = min(len(test_names), max(1, (name_bytes + MAX_PATTERN - 1) // MAX_PATTERN))
    while True:
        try:
            patterns(test_names, count, package)
            return count
        except ValueError as error:
            if "too long" not in str(error) or count >= len(test_names):
                raise
            count += 1


def partition_tag_listings(package, listings, *, partitions=None, race=False, cpus=None, select_name=None):
    """Turn sequential (label, tags, listed names) groups into disjoint exact-list partitions.

    The first listing is the baseline (group 0, the untagged tests). Every later group runs only the names that were
    not in that baseline, so untagged tests execute once and a test belonging to one cluster cannot appear in two
    groups. The guard's cluster validation proves file-level coverage; here the name sets are checked as well.

    partitions is the total process budget for the package (by default partition_count for the combined test count).
    Non-empty groups receive at least one partition and the remaining budget is distributed by largest remainder in
    proportion to their effective test counts. An explicit budget and every non-race budget are hard limits that fail
    closed; only an implicit race budget may grow to the group/argument-size minimum, because --max-procs controls
    simultaneous processes. select_name, when given, filters every effective group after subtraction (for example a
    later tag-specific -run regex).
    """
    if not listings:
        raise ValueError(f"{package}: no tag-group listings to partition")
    baseline_label, _, baseline_raw = listings[0]
    baseline = _unique_names(list(baseline_raw), baseline_label, package)
    baseline_set = set(baseline)
    effective = [baseline]
    seen = set()
    for label, _, raw in listings[1:]:
        names = _unique_names(list(raw), label, package)
        missing = baseline_set - set(names)
        if missing:
            sample = ", ".join(sorted(missing)[:5])
            raise ValueError(f"{package} tag group {label} is missing {len(missing)} untagged test(s) from group 0 "
                             f"(first: {sample}); refusing to guess at coverage")
        only_group = [name for name in names if name not in baseline_set]
        overlap = seen.intersection(only_group)
        if overlap:
            sample = ", ".join(sorted(overlap)[:5])
            raise ValueError(f"{package} test names occur in more than one tagged group (first: {sample})")
        seen.update(only_group)
        effective.append(only_group)
    if select_name is not None:
        effective = [[name for name in names if select_name(name)] for names in effective]

    counts = [len(names) for names in effective]
    if not any(counts):
        raise ValueError(f"{package}: every tag group listed no tests; refusing to report an empty successful run")
    active = [index for index, count in enumerate(counts) if count]
    if partitions is None:
        budget = partition_count(package, sum(counts), race=race, cpus=cpus)
    else:
        budget = partitions
    if not isinstance(budget, int) or budget <= 0:
        raise ValueError(f"{package}: invalid partition budget {budget!r}")
    # An explicit budget and every non-race budget are hard limits: failing closed tells the caller to adjust the
    # group constant or the budget. An implicit -race budget is only a scaling target; different tag sets cannot be
    # merged into one test binary, so it may grow to cover each non-empty group (run_commands' --max-procs still
    # bounds simultaneous test processes).
    strict_budget = partitions is not None or not race
    if strict_budget and budget < len(active):
        raise ValueError(f"{package}: partition budget {budget} is smaller than its {len(active)} non-empty tag "
                         "groups; refusing to leave a group unrun")
    # A large group can need more than one partition merely to keep its -run argument under Linux's per-argument
    # limit. Reserve those floors before distributing any spare capacity by test count.
    minimums = [0] * len(counts)
    for index in active:
        minimums[index] = _minimum_pattern_partitions(effective[index], package)
    required = sum(minimums)
    if budget < required:
        if not strict_budget:
            budget = required
        else:
            raise ValueError(f"{package}: the tag groups need {required} partitions to keep every exact -run list "
                             f"below {MAX_PATTERN} bytes, but the total budget is {budget}; adjust the group constant "
                             "or the partition budget instead of weakening coverage")
    # Do not allocate empty partitions when there are fewer tests than the normal budget.
    budget = min(budget, sum(counts))
    allocations = minimums[:]
    remaining = budget - required
    if remaining:
        total = sum(counts[index] for index in active)
        quotas = {index: remaining * counts[index] for index in active}
        floors = {index: quotas[index] // total for index in active}
        for index in active:
            allocations[index] += floors[index]
        left = remaining - sum(floors.values())
        order = sorted(active, key=lambda index: (-(quotas[index] % total), -counts[index], index))
        for index in order[:left]:
            allocations[index] += 1

    result = []
    for (label, tags, _), names, count in zip(listings, effective, allocations):
        group_patterns = patterns(names, count, package) if names else []
        result.append(TagGroupPartitions(str(label), tuple(tags), tuple(names), tuple(group_patterns)))
    return result


def names(listing):
    """The runnable names in `go test -list .*` output; the trailing `ok <package>` line and benchmarks are not."""
    return [line.strip() for line in listing.splitlines() if TEST_NAME.fullmatch(line.strip())]


def patterns(test_names, partitions=2, package="the package"):
    """Exact -run patterns, round-robin so the slow tests (listed together by file) spread across partitions."""
    if not test_names:
        raise ValueError("go test -list found no tests in %s: refusing to run an empty partition" % package)
    if len(set(test_names)) != len(test_names):
        raise ValueError("go test -list repeated a test name")
    groups = [test_names[i::partitions] for i in range(partitions)]
    result = ["^(" + "|".join(group) + ")$" for group in groups if group]
    if max(map(len, result)) > MAX_PATTERN:
        raise ValueError("a -run pattern for %s is too long for one argument: raise its partitions" % package)
    return result


# Under -race each test runs ~3-5x slower while Go still enforces -timeout=10m per process. Scale partitions by test
# count up to the host's CPU count (capped at RACE_MAX_PARTITIONS) so large packages like internal/assistant (~9,000
# tests) split into ~32 partitions on high-core hosts instead of hitting the 10-minute per-process timeout.
RACE_TESTS_PER_PARTITION = 280
RACE_MAX_PARTITIONS = 32


def has_race_flag(flags):
    return any(flag in ("-race", "--race") for flag in flags)


def usable_cpus():
    """The CPUs this process may run on (its affinity on Linux: a pinned or limited run counts what it has), or
    GO_PARTITION_CPUS when set: scripts/test/test-server.sh sets 4 on the hub machine, whose whole suite shares the
    live Postgres (max_connections 100) and keeps today's counts there (#26368). Not PERSONA_-prefixed, so
    server_test_env.py lets it through."""
    value = os.environ.get("GO_PARTITION_CPUS", "")
    if value.isdigit() and int(value) > 0:
        return int(value)
    try:
        return len(os.sched_getaffinity(0)) or 1
    except AttributeError:  # macOS
        return os.cpu_count() or 1


def partition_count(package, test_count, *, race=False, cpus=None):
    """Number of -run partitions for package. Non-race runs: PACKAGES[package], or for a package in UP_TO as many as
    the usable CPUs up to UP_TO[package] when that is more. -race runs scale with test_count and available CPUs so no
    single process runs more than ~RACE_TESTS_PER_PARTITION serial tests under -race."""
    base = PACKAGES[package]
    avail = cpus if cpus is not None else usable_cpus()
    if not race:
        return max(base, min(UP_TO.get(package, base), avail))
    cap = max(base, min(RACE_MAX_PARTITIONS, avail))
    needed = max(base, math.ceil(test_count / RACE_TESTS_PER_PARTITION))
    return min(needed, cap)


def list_names(cwd, package, env=None, prefix=(), flags=(), run_listing=None, extra_tags=()):
    """List a package's runnable test names, optionally adding tag-group tags to the caller's existing -tags and
    GOFLAGS. The command shape and runner injection are shared with list_patterns and the tag-group flow."""
    command = [*prefix, "go", "test", *merge_tag_flags(flags, extra_tags, env), "-list", ".*", package]
    if run_listing is None:
        listing = subprocess.check_output(command, cwd=cwd, env=env, text=True, timeout=600)
    else:
        listing = run_listing(command, cwd, env)
    return names(listing)


def list_patterns(cwd, package, env=None, prefix=(), flags=(), partitions=None, run_listing=None, extra_tags=()):
    """List one partitioned package's tests in the server module at cwd and split them.

    prefix prepends a wrapper command (such as scripts/test/server_test_env.py) and flags forwards build-affecting
    go test flags (such as -tags, -race, -trimpath) so listing warms GOCACHE with the exact same build action ID
    as the partition runs that follow. When -race is among flags (and partitions is not overridden), the partition
    count scales automatically by test count and host CPU count.

    run_listing, when given, executes the built command as ``run_listing(command, cwd, env)`` and returns the
    listing text; callers that need process-group reaping on timeout (scripts/ci/server-shards.py) inject their
    grouped capture. The default uses subprocess.check_output with the historical 600s timeout.
    """
    test_names = list_names(cwd, package, env=env, prefix=prefix, flags=flags, run_listing=run_listing,
                            extra_tags=extra_tags)
    count = partitions if partitions is not None else partition_count(package, len(test_names), race=has_race_flag(flags))
    return patterns(test_names, count, package)


def partitioned(package):
    """The PACKAGES entry an import path or ./ path is (not one of its subpackages), or None."""
    package = package.rstrip("/")
    for name in PACKAGES:
        if package == name or package.endswith(name[1:]):
            return name
    return None


def is_partitioned(package):
    return partitioned(package) is not None


def split(packages):
    """packages without the partitioned ones, and the partitioned ones among them as PACKAGES names (each once, in
    the order given)."""
    rest, parts = [], []
    for package in packages:
        name = partitioned(package)
        if name is None:
            rest.append(package)
        elif name not in parts:
            parts.append(name)
    return rest, parts

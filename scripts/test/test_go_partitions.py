"""go_partitions: internal/node's and internal/assistant's tests split into exact, disjoint -run patterns (CI shards,
release build, test-server.sh)."""
from pathlib import Path
import re
import unittest
from unittest import mock

import go_partitions as gp

SERVER = Path(__file__).resolve().parents[2] / "server"

LISTING = """TestAlpha
TestBeta
BenchmarkGamma
ExampleDelta
FuzzEpsilon
TestZeta
ok  \texample/server/internal/node\t0.123s
"""


class PartitionTests(unittest.TestCase):
    def test_names_keep_runnable_tests_and_drop_benchmarks_and_the_summary(self):
        self.assertEqual(gp.names(LISTING), ["TestAlpha", "TestBeta", "ExampleDelta", "FuzzEpsilon", "TestZeta"])

    def test_every_test_runs_in_exactly_one_partition(self):
        names = ["Test%03d" % i for i in range(101)]
        for partitions in (1, 2, 3):
            patterns = gp.patterns(names, partitions)
            self.assertEqual(len(patterns), partitions)
            matched = [[n for n in names + ["Test0010x", "XTest001"] if re.fullmatch(p, n)] for p in patterns]
            self.assertEqual(sorted(sum(matched, [])), names)  # disjoint, complete, nothing else
            self.assertLessEqual(max(map(len, matched)) - min(map(len, matched)), 1)  # round-robin

    def test_a_pattern_never_matches_a_longer_name_or_a_prefix(self):
        (pattern,) = gp.patterns(["TestA"], 1)
        self.assertEqual(pattern, "^(TestA)$")
        self.assertFalse(re.search(pattern, "TestAB"))
        self.assertFalse(re.search(pattern, "Test"))

    def test_an_empty_listing_never_becomes_an_empty_run(self):
        with self.assertRaisesRegex(ValueError, "no tests"):
            gp.patterns(gp.names("ok  \texample/server/internal/node\t0.1s\n"))

    def test_repeated_names_and_oversized_patterns_fail(self):
        with self.assertRaisesRegex(ValueError, "repeated"):
            gp.patterns(["TestA", "TestA"])
        with self.assertRaisesRegex(ValueError, "too long"):
            gp.patterns(["Test%06d%s" % (i, "x" * 40) for i in range(6000)], 2)

    def test_only_the_packages_themselves_are_partitioned(self):
        for name in ("node", "assistant", "devices", "db"):
            self.assertEqual(gp.partitioned("./internal/" + name), "./internal/" + name)
            self.assertEqual(gp.partitioned("./internal/%s/" % name), "./internal/" + name)
            self.assertEqual(gp.partitioned("github.com/example/persona/server/internal/" + name), "./internal/" + name)
        self.assertFalse(gp.is_partitioned("github.com/example/persona/server/internal/node/hostinfo"))
        self.assertFalse(gp.is_partitioned("github.com/example/persona/server/internal/nodeupdate"))
        self.assertFalse(gp.is_partitioned("github.com/example/persona/server/internal/assistantwire"))
        self.assertFalse(gp.is_partitioned("github.com/example/persona/server/internal/assistant/fleet"))
        self.assertFalse(gp.is_partitioned("github.com/example/persona/server/internal/db/dbtest"))

    def test_split_keeps_the_rest_in_order_and_names_each_partitioned_package_once(self):
        module = "github.com/example/persona/server"
        rest, parts = gp.split([module + "/internal/assistant", module + "/cmd/personad", "./internal/node/",
                                module + "/internal/node", module + "/internal/node/sub", "./internal/assistant"])
        self.assertEqual(rest, [module + "/cmd/personad", module + "/internal/node/sub"])
        self.assertEqual(parts, ["./internal/assistant", "./internal/node"])
        self.assertEqual(gp.split(["./internal/kb"]), (["./internal/kb"], []))

    def test_each_package_is_split_into_its_own_number_of_partitions(self):
        listing = "\n".join("Test%03d" % i for i in range(100)) + "\nok  \texample\t0.1s\n"
        for cpus in (4, 64):  # a CI runner keeps PACKAGES; a large machine gives UP_TO's packages more (#26368)
            for package, partitions in gp.PACKAGES.items():
                want = max(partitions, min(gp.UP_TO.get(package, partitions), cpus))
                with mock.patch.object(gp.subprocess, "check_output", return_value=listing) as listed, \
                        mock.patch.object(gp, "usable_cpus", return_value=cpus):
                    self.assertEqual(len(gp.list_patterns("/server", package)), want, (cpus, package))
                self.assertEqual(listed.call_args.args[0], ["go", "test", "-list", ".*", package])
                self.assertEqual(listed.call_args.kwargs["cwd"], "/server")

    def test_assistant_and_node_follow_the_cpus_between_todays_counts_and_up_to(self):
        """#26368: never below PACKAGES (CI's 4-CPU runners keep 8 and 6), up to UP_TO on a large machine."""
        for cpus, assistant, node in ((1, 8, 6), (4, 8, 6), (8, 8, 8), (12, 12, 12), (16, 16, 12), (32, 16, 12)):
            self.assertEqual(gp.partition_count("./internal/assistant", 12000, cpus=cpus), assistant, cpus)
            self.assertEqual(gp.partition_count("./internal/node", 7000, cpus=cpus), node, cpus)
        for package, base in gp.PACKAGES.items():
            if package not in gp.UP_TO:
                self.assertEqual(gp.partition_count(package, 1000, cpus=64), base, package)

    def test_go_partition_cpus_overrides_the_machines_cpus(self):
        """test-server.sh sets GO_PARTITION_CPUS=4 on the hub machine: today's counts there (#26368)."""
        with mock.patch.dict(gp.os.environ, {"GO_PARTITION_CPUS": "4"}):
            self.assertEqual(gp.usable_cpus(), 4)
            self.assertEqual(gp.partition_count("./internal/assistant", 12000), 8)
            self.assertEqual(gp.partition_count("./internal/node", 7000), 6)
        for bad in ("", "0", "x"):
            with mock.patch.dict(gp.os.environ, {"GO_PARTITION_CPUS": bad}):
                self.assertGreaterEqual(gp.usable_cpus(), 1)

    def test_list_patterns_forwards_wrapper_prefix_and_build_flags(self):
        listing = "TestA\nTestB\nok  \texample\t0.1s\n"
        prefix = ["python3", "server_test_env.py", "--database-file", "/tmp/db.json", "--"]
        flags = ["-tags", "persona_core_only", "-race", "-trimpath"]
        env = {"GOFLAGS": "-trimpath"}
        with mock.patch.object(gp.subprocess, "check_output", return_value=listing) as listed:
            patterns = gp.list_patterns("/server", "./internal/assistant", env=env, prefix=prefix, flags=flags)
        self.assertEqual(patterns, ["^(TestA)$", "^(TestB)$"])
        self.assertEqual(listed.call_args.args[0], [*prefix, "go", "test", *flags, "-list", ".*", "./internal/assistant"])
        self.assertEqual(listed.call_args.kwargs["cwd"], "/server")
        self.assertIs(listed.call_args.kwargs["env"], env)

    def test_partition_count_scales_with_tests_and_cpus_under_race_only(self):
        self.assertEqual(gp.partition_count("./internal/assistant", 9000, race=False, cpus=64), 16)
        self.assertEqual(gp.partition_count("./internal/assistant", 9000, race=False, cpus=4), 8)
        self.assertEqual(gp.partition_count("./internal/assistant", 9000, race=True, cpus=64), 32)
        self.assertEqual(gp.partition_count("./internal/assistant", 9000, race=True, cpus=16), 16)
        self.assertEqual(gp.partition_count("./internal/assistant", 9000, race=True, cpus=4), 8)
        self.assertEqual(gp.partition_count("./internal/hub", 2100, race=True, cpus=64), 8)
        self.assertEqual(gp.partition_count("./internal/devices", 600, race=True, cpus=64), 4)
        self.assertEqual(gp.partition_count("./internal/node", 4400, race=True, cpus=64), 16)

    def test_list_patterns_auto_scales_partitions_when_race_flag_is_passed(self):
        listing = "\n".join("Test%04d" % i for i in range(9000)) + "\nok  \texample\t0.1s\n"
        with mock.patch.object(gp.subprocess, "check_output", return_value=listing), \
                mock.patch.object(gp, "usable_cpus", return_value=64):
            plain = gp.list_patterns("/server", "./internal/assistant")
            raced = gp.list_patterns("/server", "./internal/assistant", flags=("-race",))
        self.assertEqual(len(plain), gp.UP_TO["./internal/assistant"])
        self.assertEqual(len(raced), gp.RACE_MAX_PARTITIONS)


def group_listings_from_counts(counts):
    """Baseline group 0 has counts[0] untagged names; group i adds counts[i] names unique to that cluster set."""
    baseline = ["TestU%04d" % i for i in range(counts[0])]
    listings = [("0", ("assistant_shard",), baseline)]
    for group, count in enumerate(counts[1:], 1):
        names = baseline + ["TestG%d_%04d" % (group, i) for i in range(count)]
        listings.append((str(group), ("assistant_shard", "assistant_g%d" % group), names))
    return listings


class AssistantTagGroupTests(unittest.TestCase):
    def test_default_five_groups_cover_the_fourteen_guard_clusters_exactly_once(self):
        clusters = gp.parse_shard_clusters(gp.ASSISTANT_SHARD_SOURCE.read_text(encoding="utf-8"))
        self.assertEqual(len(clusters), 14)
        self.assertEqual(gp.ASSISTANT_SHARD_GROUPS, (
            ("inbox", "approvals_asks", "launcher"),
            ("todo", "schedule", "tools_prompts"),
            ("fleet", "models"),
            ("task", "channels_ext", "cards_views"),
            ("supervise", "conversation", "repo_pr"),
        ))
        specs = gp.assistant_tag_group_specs()
        self.assertEqual([label for label, _ in specs], ["0", "1", "2", "3", "4", "5"])
        self.assertEqual(specs[0], ("0", ("assistant_shard",)))
        tagged = [tag for _, tags in specs[1:] for tag in tags if tag != "assistant_shard"]
        self.assertEqual(tagged, ["assistant_" + cluster for group in gp.ASSISTANT_SHARD_GROUPS for cluster in group])
        self.assertEqual(set(tagged), {"assistant_" + cluster for cluster in clusters})
        self.assertEqual(len(tagged), len(clusters))

    def test_validation_fails_closed_for_guard_and_group_drift(self):
        clusters = ("a", "b", "c")
        self.assertEqual(gp.validate_shard_groups(clusters, (("a",), ("b", "c"))), (("a",), ("b", "c")))
        cases = [
            ((("a", "b"),), "missing=c"),
            ((("a", "b", "c", "d"),), "unknown=d"),
            ((("a", "a", "b", "c"),), "repeated=a"),
            (((),), "group 1 is empty"),
        ]
        for groups, message in cases:
            with self.subTest(groups=groups), self.assertRaisesRegex(ValueError, message):
                gp.validate_shard_groups(clusters, groups)
        with self.assertRaisesRegex(ValueError, "repeats clusters"):
            gp.validate_shard_groups(("a", "a"), (("a",),))
        with self.assertRaisesRegex(ValueError, "could not parse"):
            gp.parse_shard_clusters("var unrelated = []string{}\n")
        # Upstream adds or removes a cluster while the Python grouping constant is unchanged.
        actual = gp.parse_shard_clusters(gp.ASSISTANT_SHARD_SOURCE.read_text(encoding="utf-8"))
        with self.assertRaisesRegex(ValueError, "missing=new_cluster"):
            gp.validate_shard_groups(actual + ("new_cluster",), gp.ASSISTANT_SHARD_GROUPS)
        with self.assertRaisesRegex(ValueError, "unknown="):
            gp.validate_shard_groups(actual[:-1], gp.ASSISTANT_SHARD_GROUPS)

    def test_existing_tags_from_flags_and_goflags_are_merged_not_replaced(self):
        flags = ["-tags", "persona_without_briefing", "-race"]
        env = {"GOFLAGS": "-trimpath -tags=persona_core_only"}
        merged = gp.merge_tag_flags(flags, ("assistant_shard", "assistant_todo"), env)
        self.assertEqual(merged[:len(flags)], flags)  # unrelated flags and their order are untouched
        self.assertEqual(merged[-2], "-tags")
        self.assertEqual(set(merged[-1].split(",")), {
            "persona_without_briefing", "persona_core_only", "assistant_shard", "assistant_todo"})
        equals_form = gp.merge_tag_flags(["-tags=persona_without_mail"], ("assistant_shard",), {})
        self.assertEqual(set(equals_form[-1].split(",")), {"persona_without_mail", "assistant_shard"})
        self.assertEqual(gp.merge_tag_flags(flags, (), env), flags)
        with self.assertRaisesRegex(ValueError, "could not parse GOFLAGS"):
            gp.merge_tag_flags((), ("assistant_shard",), {"GOFLAGS": "-tags 'unterminated"})

    def test_only_group_zero_runs_untagged_tests_and_every_name_runs_once(self):
        listings = group_listings_from_counts([3, 4, 2])
        groups = gp.partition_tag_listings(gp.ASSISTANT_PACKAGE, listings, partitions=5)
        self.assertEqual([group.test_names for group in groups], [
            ("TestU0000", "TestU0001", "TestU0002"),
            tuple("TestG1_%04d" % i for i in range(4)),
            tuple("TestG2_%04d" % i for i in range(2)),
        ])
        self.assertEqual([len(group.patterns) for group in groups], [2, 2, 1])
        matched = []
        for group in groups:
            for pattern in group.patterns:
                matched.extend(name for name in group.test_names if re.fullmatch(pattern, name))
        self.assertCountEqual(matched, [name for group in groups for name in group.test_names])
        # The baseline names occur only in group 0; the other groups contain only their own clusters' names.
        self.assertEqual([name for group in groups for name in group.test_names
                          if name.startswith("TestU")], ["TestU0000", "TestU0001", "TestU0002"])

    def test_partition_budget_is_proportional_and_never_exceeds_todays_count(self):
        counts = [1000, 900, 800, 700, 600, 500]
        for cpus in (8, 16):
            budget = gp.partition_count(gp.ASSISTANT_PACKAGE, sum(counts), cpus=cpus)
            self.assertEqual(budget, 8 if cpus == 8 else 16)
            groups = gp.partition_tag_listings(gp.ASSISTANT_PACKAGE, group_listings_from_counts(counts), cpus=cpus)
            self.assertEqual(sum(len(group.patterns) for group in groups), budget)
            self.assertLessEqual(sum(len(group.patterns) for group in groups),
                                 gp.PACKAGES[gp.ASSISTANT_PACKAGE] if cpus <= 8 else gp.UP_TO[gp.ASSISTANT_PACKAGE])
        eight = gp.partition_tag_listings(gp.ASSISTANT_PACKAGE, group_listings_from_counts(counts), partitions=8)
        self.assertEqual([len(group.patterns) for group in eight], [2, 2, 1, 1, 1, 1])

    def test_pattern_argument_limit_reserves_partitions_before_proportional_spare_capacity(self):
        baseline = ["TestU"]
        long_names = ["TestLong%04d%s" % (i, "x" * 60) for i in range(2000)]
        listings = [("0", ("assistant_shard",), baseline),
                    ("1", ("assistant_shard", "assistant_inbox"), baseline + long_names)]
        with self.assertRaisesRegex(ValueError, "need 3 partitions"):
            gp.partition_tag_listings(gp.ASSISTANT_PACKAGE, listings, partitions=2)
        groups = gp.partition_tag_listings(gp.ASSISTANT_PACKAGE, listings, partitions=4)
        self.assertEqual([len(group.patterns) for group in groups], [1, 3])
        self.assertTrue(all(len(pattern) <= gp.MAX_PATTERN for group in groups for pattern in group.patterns))

    def test_unsafe_listing_differences_fail_closed(self):
        listings = group_listings_from_counts([3, 4, 2])
        with self.assertRaisesRegex(ValueError, "smaller than its 3 non-empty tag groups"):
            gp.partition_tag_listings(gp.ASSISTANT_PACKAGE, listings, partitions=2)
        missing = [listings[0], (listings[1][0], listings[1][1], listings[1][2][1:]), listings[2]]
        with self.assertRaisesRegex(ValueError, "missing 1 untagged test"):
            gp.partition_tag_listings(gp.ASSISTANT_PACKAGE, missing, partitions=5)
        overlap_names = listings[2][2] + ["TestG1_0000"]
        overlap = [listings[0], listings[1], (listings[2][0], listings[2][1], overlap_names)]
        with self.assertRaisesRegex(ValueError, "more than one tagged group"):
            gp.partition_tag_listings(gp.ASSISTANT_PACKAGE, overlap, partitions=5)
        repeated = [listings[0], (listings[1][0], listings[1][1], listings[1][2] + ["TestG1_0000"]), listings[2]]
        with self.assertRaisesRegex(ValueError, "repeated a test name"):
            gp.partition_tag_listings(gp.ASSISTANT_PACKAGE, repeated, partitions=5)


    def test_implicit_race_budget_grows_to_cover_every_nonempty_group(self):
        listings = group_listings_from_counts([20] * 6)
        # Simulate a race budget below the six tag groups. Today's assistant floor is higher, but an implicit budget
        # must never make a tag group unrunnable: each tags build is a separate binary and --max-procs bounds runs.
        with mock.patch.object(gp, "partition_count", return_value=4):
            groups = gp.partition_tag_listings(gp.ASSISTANT_PACKAGE, listings, race=True)
        self.assertEqual(len(groups), 6)
        self.assertTrue(all(group.patterns for group in groups))
        self.assertEqual(sum(len(group.patterns) for group in groups), 6)
        self.assertTrue(all(len(pattern) <= gp.MAX_PATTERN for group in groups for pattern in group.patterns))
        # Without the injected low budget the real race formula also covers every group.
        real = gp.partition_tag_listings(gp.ASSISTANT_PACKAGE, listings, race=True, cpus=4)
        self.assertEqual(len(real), 6)
        self.assertTrue(all(group.patterns for group in real))

    def test_explicit_race_and_non_race_budgets_still_fail_closed_below_group_count(self):
        listings = group_listings_from_counts([20] * 6)
        with self.assertRaisesRegex(ValueError, "smaller than its 6 non-empty tag groups"):
            gp.partition_tag_listings(gp.ASSISTANT_PACKAGE, listings, partitions=4, race=True)
        with mock.patch.object(gp, "partition_count", return_value=4):
            with self.assertRaisesRegex(ValueError, "smaller than its 6 non-empty tag groups"):
                gp.partition_tag_listings(gp.ASSISTANT_PACKAGE, listings, race=False)


class PartitionedPackageTests(unittest.TestCase):
    def test_a_package_that_splits_itself_is_partitioned_and_still_has_its_own_split(self):
        # go_test_partitioned.py leaves these to their own TestMain under a <dir>/... argument: a package that lost its
        # split would then run serially there, so the claim is checked against the package's tests.
        self.assertTrue(gp.SPLITS_ITSELF)
        for package in gp.SPLITS_ITSELF:
            with self.subTest(package=package):
                self.assertIn(package, gp.PACKAGES)
                sources = [path.read_text() for path in sorted((SERVER / package).glob("*_test.go"))]
                self.assertTrue(any("func runPartitioned(" in source for source in sources))
                self.assertTrue(calls_from_test_main(sources, "runPartitioned"), package)

    def test_only_a_call_inside_test_main_counts_as_its_split(self):
        # The helper's own definition, a later function's call and a comment are not TestMain's call (#12765): a match
        # that ran on past TestMain's end once let a TestMain without the split pass.
        test_main = "func TestMain(m *testing.M) {\n%s\tos.Exit(m.Run())\n}\n"
        helper = "func runPartitioned() (code int, ran bool) {\n\treturn 0, false\n}\n"
        split = test_main % "\tif code, ran := runPartitioned(); ran {\n\t\tos.Exit(code)\n\t}\n"
        for sources, calls in (([split, helper], True), ([helper, split], True), ([test_main % "", helper], False),
                               ([test_main % "\t// runPartitioned() splits the run\n", helper], False),
                               ([test_main % "", "func later() {\n\trunPartitioned()\n}\n"], False),
                               ([helper], False)):
            with self.subTest(sources=sources):
                self.assertEqual(calls_from_test_main(sources, "runPartitioned"), calls)


def calls_from_test_main(sources, function):
    """Whether the gofmt-formatted TestMain among sources (one string per file) calls function(): its body ends at the
    first closing brace in column one, and line comments do not count."""
    for source in sources:
        match = re.search(r"(?ms)^func TestMain\(.*?^}$", source)
        if match:
            body = re.sub(r"//.*", "", match.group(0))
            return re.search(r"\b%s\(\)" % re.escape(function), body) is not None
    return False

if __name__ == "__main__":
    unittest.main()

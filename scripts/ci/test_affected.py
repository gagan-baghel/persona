"""scripts/ci/affected.py and server-shards.py's affected run: which checks a change needs (docs/operations/testing.md,
"Affected checks")."""
import importlib.util
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))  # scripts/, for host_bash
import host_bash  # noqa: E402

ROOT = Path(__file__).resolve().parents[2]


def load(name):
    spec = importlib.util.spec_from_file_location(name.replace("-", "_"), ROOT / "scripts/ci" / (name + ".py"))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


affected = load("affected")
shards = load("server-shards")
M = affected.SERVER_MODULE + "/"

# A small module: wire <- store <- assistant <- hub <- cmd/personad; lone imports nothing and nothing imports it;
# hubtest's tests import hub (a package whose tests reach a changed package is tested too).
GRAPH = {
    M + "internal/wire": ("server/internal/wire", set(), set()),
    M + "internal/store": ("server/internal/store", {M + "internal/wire"}, set()),
    M + "internal/assistant": ("server/internal/assistant", {M + "internal/store"}, set()),
    M + "internal/hub": ("server/internal/hub", {M + "internal/assistant"}, set()),
    M + "cmd/personad": ("server/cmd/personad", {M + "internal/hub"}, set()),
    M + "internal/lone": ("server/internal/lone", set(), set()),
    M + "internal/hubtest": ("server/internal/hubtest", set(), {M + "internal/hub"}),
    M + "internal/hub/route": ("server/internal/hub/route", set(), set()),
}


def fast(groups=(), guards=False, build=False, error="", lines=("queued: privacy scan",)):
    return list(lines), list(groups), guards, build, error


class FullTests(unittest.TestCase):
    def test_what_selects_or_runs_the_checks_runs_everything(self):
        for path in ("scripts/ci/affected.py", "scripts/ci/server.sh", ".github/workflows/ci.yml", "server/go.mod",
                     "sdk/go/go.sum", "server/build-tags.txt", "scripts/test/check-fast.sh",
                     "scripts/test/go_partitions.py", "scripts/test/server_test_env.py"):
            plan = affected.make_plan([path], graph=GRAPH, fast=fast())
            self.assertTrue(plan["full"], path)
            self.assertIn(path, plan["reason"])
            self.assertEqual(affected.gate_groups(plan), ["all"])

    def test_a_change_check_fast_cannot_plan_or_only_builds_runs_everything(self):
        plan = affected.make_plan(["server/internal/wire/a.go"], graph=GRAPH, fast=fast(error="exit 2"))
        self.assertTrue(plan["full"])
        plan = affected.make_plan(["server/internal/wire/a.go"], graph=GRAPH, fast=fast(build=True))
        self.assertTrue(plan["full"])
        self.assertIn("go build", plan["reason"])

    def test_check_fast_plan_start_failure_and_timeout_run_everything(self):
        for error in (subprocess.TimeoutExpired("check-fast", 300), FileNotFoundError("bash unavailable")):
            with self.subTest(error=type(error).__name__), \
                    mock.patch.object(affected.subprocess, "run", side_effect=error):
                plan = affected.make_plan(["server/internal/wire/a.go"], graph=GRAPH)
            self.assertTrue(plan["full"])
            self.assertIn("could not plan", plan["reason"])
            self.assertEqual(affected.gate_groups(plan), ["all"])

    def test_unmapped_code_and_build_files_without_a_ci_owner_run_everything(self):
        for path in ("new-area/tool.go", "new-area/tool.py", "browser-extension/background.js",
                     "new-area/package.json", "new-area/Makefile", "new-area/run.sh"):
            with self.subTest(path=path):
                plan = affected.make_plan([path], graph=GRAPH, fast=fast())
                self.assertTrue(plan["full"], path)
                self.assertIn("unmapped code or build path", plan["reason"])
                self.assertEqual(affected.gate_groups(plan), ["all"])

    def test_inert_unmapped_resources_and_owned_platform_code_stay_narrow(self):
        for path in ("new-area/icon.png", "new-area/data.bin", "browser-extension/icons/icon.png",
                     "desktop/src/main.ts"):
            with self.subTest(path=path):
                plan = affected.make_plan([path], graph=GRAPH, fast=fast())
                self.assertFalse(plan["full"], plan["reason"])

    def test_a_server_path_outside_the_go_graph_runs_everything(self):
        for path in ("server/internal/gone/a.go", "server/internal/gone/testdata/fixture.json"):
            with self.subTest(path=path):
                plan = affected.make_plan([path], graph=GRAPH, fast=fast(groups=["internal/gone"]))
                self.assertTrue(plan["full"], path)
                self.assertIn("no current Go package owns", plan["reason"])
                self.assertEqual(affected.gate_groups(plan), ["all"])

    def test_a_go_graph_failure_runs_everything(self):
        for error in (subprocess.CalledProcessError(1, ["go", "list"]), subprocess.TimeoutExpired("go", 300),
                      OSError("go unavailable")):
            with self.subTest(error=type(error).__name__), \
                    mock.patch.object(affected, "go_graph", side_effect=error):
                plan = affected.make_plan(["server/internal/wire/a.go"], graph=None, fast=fast())
            self.assertTrue(plan["full"])
            self.assertIn("Go package graph unavailable", plan["reason"])
            self.assertEqual(affected.gate_groups(plan), ["all"])

    def test_no_change_needs_nothing(self):
        plan = affected.make_plan([], graph=GRAPH, fast=fast())
        self.assertFalse(plan["full"])
        self.assertEqual(affected.gate_groups(plan), [])


class GoPackageTests(unittest.TestCase):
    def test_a_changed_file_belongs_to_its_nearest_package(self):
        self.assertEqual(affected.owning_packages(["server/internal/hub/route/r.go"], GRAPH), {M + "internal/hub/route"})
        self.assertEqual(affected.owning_packages(["server/internal/hub/testdata/x.json"], GRAPH), {M + "internal/hub"})
        self.assertEqual(affected.owning_packages(["server/README.md", "web/src/a.ts"], GRAPH), set())
        self.assertEqual(affected.owning_packages(["sdk/go/ext/a.go", "sdk/go/doc.go"], GRAPH),
                         {affected.SDK_MODULE + "/ext", affected.SDK_MODULE})

    def test_every_importer_and_every_package_whose_tests_import_one_is_affected(self):
        got = affected.affected_packages({M + "internal/store"}, GRAPH)
        self.assertEqual(got, {M + "internal/store", M + "internal/assistant", M + "internal/hub", M + "cmd/personad",
                               M + "internal/hubtest"})
        self.assertNotIn(M + "internal/wire", got)  # what the change imports is not affected by it
        self.assertEqual(affected.affected_packages({M + "internal/lone"}, GRAPH), {M + "internal/lone"})

    def test_an_sdk_package_reaches_the_server_packages_that_import_it(self):
        graph = dict(GRAPH)
        graph[M + "internal/extmgr"] = ("server/internal/extmgr", {affected.SDK_MODULE + "/ext"}, set())
        got = affected.affected_packages(affected.owning_packages(["sdk/go/ext/a.go"], graph), graph)
        self.assertIn(M + "internal/extmgr", got)

    def test_sdk_embedded_and_testdata_subdirectories_resolve_to_nearest_imported_sdk_package(self):
        graph = dict(GRAPH)
        graph[M + "internal/extmgr"] = ("server/internal/extmgr", {affected.SDK_MODULE + "/ext"}, set())
        graph[M + "internal/schema"] = ("server/internal/schema", {affected.SDK_MODULE + "/wire"}, set())
        graph[M + "internal/scaffold"] = ("server/internal/scaffold", {affected.SDK_MODULE}, set())
        self.assertEqual(
            affected.owning_packages(["sdk/go/wire/schema/protocol.schema.json"], graph),
            {affected.SDK_MODULE + "/wire"},
        )
        self.assertIn(
            M + "internal/schema",
            affected.affected_packages(affected.owning_packages(["sdk/go/wire/schema/protocol.schema.json"], graph), graph),
        )
        self.assertEqual(
            affected.owning_packages(["sdk/go/bundle/sdk.tar.gz"], graph),
            {affected.SDK_MODULE},
        )
        self.assertIn(
            M + "internal/scaffold",
            affected.affected_packages(affected.owning_packages(["sdk/go/bundle/sdk.tar.gz"], graph), graph),
        )
        self.assertEqual(
            affected.owning_packages(["sdk/go/ext/testdata/sample.json"], graph),
            {affected.SDK_MODULE + "/ext"},
        )
        self.assertIn(
            M + "internal/extmgr",
            affected.affected_packages(affected.owning_packages(["sdk/go/ext/testdata/sample.json"], graph), graph),
        )

    def test_check_fast_groups_add_the_packages_under_them(self):
        self.assertEqual(affected.expand_groups(["internal/hub"], GRAPH), {M + "internal/hub", M + "internal/hub/route"})
        self.assertEqual(affected.expand_groups(["internal/hu"], GRAPH), set())

    def test_a_plan_tests_the_closure_and_check_fast_groups_with_the_guards(self):
        plan = affected.make_plan(["server/internal/assistant/a.go", "docs/x.md"], graph=GRAPH,
                                  fast=fast(groups=["internal/lone"], guards=True,
                                            lines=("queued: server go test ./internal/lone/...",
                                                   "queued: server repo-wide guards", "queued: privacy scan")))
        self.assertFalse(plan["full"])
        self.assertEqual(plan["go_packages"], sorted({M + "internal/assistant", M + "internal/hub", M + "cmd/personad",
                                                      M + "internal/hubtest", M + "internal/lone"}))
        self.assertTrue(plan["go_guards"])
        groups = affected.gate_groups(plan)
        self.assertEqual(groups[:3], ["server-build", "server-managers", "server-other"])
        self.assertIn("scripts", groups)  # the privacy scan is a check-fast check beyond the server's Go ones

    def test_a_change_outside_go_runs_only_check_fast(self):
        plan = affected.make_plan(["web/src/lib/api.ts"], graph=GRAPH,
                                  fast=fast(lines=("queued: web vitest related", "queued: privacy scan")))
        self.assertEqual(plan["go_packages"], [])
        self.assertFalse(plan["go_guards"])
        self.assertNotIn("server-build", affected.gate_groups(plan))


class BudgetTests(unittest.TestCase):
    def test_a_small_affected_set_gets_the_lower_outer_bounds(self):
        self.assertEqual(shards.affected_budgets([], False), {
            "heavy": False, "test_seconds": 900, "vet_seconds": 300, "vet_workers": 0})
        self.assertEqual(shards.affected_budgets([M + "internal/lone"], False)["test_seconds"], 900)

    def test_a_partitioned_package_or_guards_get_the_managers_scale_bound(self):
        for packages, guards in (([M + "internal/assistant"], False), ([M + "internal/hub"], False),
                                 ([M + "internal/modules/voice"], False), ([M + "internal/lone"], True)):
            with self.subTest(packages=packages, guards=guards):
                budgets = shards.affected_budgets(packages, guards)
                self.assertEqual(budgets, {"heavy": True, "test_seconds": 1800,
                                           "vet_seconds": 600, "vet_workers": 2})

    def test_the_warm_threshold_raises_the_budget_for_a_large_rest_set(self):
        packages = [M + f"internal/p{i}" for i in range(shards.REST_BATCH_MIN - 1)]
        self.assertFalse(shards.affected_budgets(packages, False)["heavy"])
        packages.append(M + "internal/p-last")
        self.assertTrue(shards.affected_budgets(packages, False)["heavy"])
        self.assertEqual(shards.affected_budgets(packages, False)["test_seconds"], 1800)

    def test_the_plan_carries_the_budgets_the_shell_reads(self):
        plan = affected.make_plan(["server/internal/assistant/a.go"], graph=GRAPH,
                                  fast=fast(guards=True))
        self.assertTrue(plan["budgets"]["heavy"])
        self.assertEqual(plan["budgets"]["test_seconds"], 1800)
        plan = affected.make_plan(["web/src/lib/api.ts"], graph=GRAPH, fast=fast())
        self.assertEqual(plan["budgets"]["test_seconds"], 900)

    def test_the_shell_uses_the_plan_budget_and_matches_the_server_postgres_settings(self):
        script = (ROOT / "scripts/ci/affected.sh").read_text()
        self.assertIn("-c max_connections=500", script)
        self.assertIn('"$test_budget" python3 scripts/ci/server-shards.py affected', script)
        self.assertIn('"$vet_budget" bash -c', script)
        self.assertNotIn("'Affected Go tests with Postgres' 600", script)
        self.assertIn('AFFECTED_VET_WORKERS', script)
        # Only the Go tests build their test binaries without DWARF (#26136); vet, check-fast and full.sh keep GOFLAGS.
        self.assertIn('GOFLAGS="$TEST_GOFLAGS" ci_run \'Affected Go tests with Postgres\' "$test_budget" python3 '
                      'scripts/ci/server-shards.py affected', script)
        self.assertEqual(1, script.count('"$TEST_GOFLAGS"'))
        self.assertNotIn('export TEST_GOFLAGS', script)

    def test_the_go_tests_skip_their_vet_only_for_the_packages_the_linux_vet_reads(self):
        # 'Go vet (affected packages, Linux)' vets packages.txt with no tag and its failure fails the script; the tests
        # of the same file pass --vetted, so go test skips its own vet there (server-shards.py; the guards keep it).
        script = (ROOT / "scripts/ci/affected.sh").read_text()
        vet = script.split("ci_run 'Go vet (affected packages, Linux)'", 1)[1]
        vet = vet.split("# The packages that build for Windows", 1)[0]
        self.assertIn('xargs go vet -ldflags=', vet)
        self.assertIn('_ "$work/packages.txt"', vet)
        self.assertNotIn("-tags", vet)
        self.assertNotIn("GOOS", vet)
        self.assertIn('if [ "$vet_rc" -ne 0 ]; then exit "$vet_rc"; fi', script)
        code = [line for line in script.splitlines() if not line.lstrip().startswith("#")]
        self.assertEqual([line.strip() for line in code if "--vetted" in line],
                         ['--packages-file "$work/packages.txt" --vetted ${guards[@]+"${guards[@]}"} '
                          '--database-file "$work/database.json"'])


class AffectedCommandTests(unittest.TestCase):
    def test_guard_lists_come_from_check_fast(self):
        whole, tested, pattern = shards.guard_lists()
        self.assertIn("./internal/archguard", whole)
        self.assertIn("./internal/hub", tested)
        self.assertTrue(pattern)

    def test_the_affected_packages_run_like_a_shard_with_the_guards_they_do_not_cover(self):
        whole, tested, pattern = shards.guard_lists()
        plain = next(p for p in tested if not shards.go_partitions.is_partitioned(p))  # one run in one process
        packages = [M + "internal/lone", M + whole[0][2:], M + plain[2:]]
        runs = shards.affected_commands(packages, "/tmp/db.json", {}, True)
        self.assertEqual(runs[0][-3:], packages)
        self.assertEqual(runs[0][runs[0].index("go"):runs[0].index("go") + 5], ["go", "test", "-json", "-p", "3"])
        self.assertNotIn(whole[0], runs[1])  # already among the packages: not run again whole
        self.assertEqual(runs[1][-len(whole) + 1:], whole[1:])
        self.assertEqual(runs[2][runs[2].index("-run") + 1], pattern)
        self.assertNotIn(plain, runs[2])
        self.assertIn("./internal/hub", runs[2])  # a guard test package the change does not reach still runs its guards

    def test_vet_off_reaches_the_affected_packages_and_never_the_guards_outside_them(self):
        whole, tested, _ = shards.guard_lists()
        plain = next(p for p in tested if not shards.go_partitions.is_partitioned(p))
        packages = [M + "internal/lone", M + whole[0][2:], M + plain[2:]]
        runs = shards.affected_commands(packages, "/tmp/db.json", {}, True, vet_off=True)
        plain = shards.affected_commands(packages, "/tmp/db.json", {}, True)
        self.assertEqual(len(runs), 3)
        # The affected packages, the guard packages among them included, run without go test's vet ...
        self.assertEqual(runs[0][-3:], packages)
        self.assertEqual(runs[0].count("-vet=off"), 1)
        self.assertEqual([word for word in runs[0] if word != "-vet=off"], plain[0])
        # ... and the guard packages and guard tests the change does not reach run as they do without it.
        self.assertEqual(runs[1:], plain[1:])
        for run in runs[1:]:
            self.assertNotIn("-vet=off", run)
        hub = shards.affected_commands([M + "internal/hub"], "/tmp/db.json",
                                       {"./internal/hub": ["^(TestA)$", "^(TestB)$"]}, False, vet_off=True)
        self.assertEqual([run.count("-vet=off") for run in hub], [1, 1])  # every partition

    def test_without_guards_or_packages_nothing_runs(self):
        self.assertEqual(shards.affected_commands([], "/tmp/db.json", {}, False), [])
        self.assertEqual(len(shards.affected_commands([M + "internal/lone"], "/tmp/db.json", {}, False)), 1)

    def test_a_partitioned_affected_package_runs_in_its_partitions(self):
        runs = shards.affected_commands([M + "internal/hub", M + "internal/lone"], "/tmp/db.json",
                                        {"./internal/hub": ["^(TestA)$", "^(TestB)$"]}, False)
        self.assertEqual([run[-3:] for run in runs[1:]], [["-run", "^(TestA)$", "./internal/hub"],
                                                          ["-run", "^(TestB)$", "./internal/hub"]])


class AffectedShellFallbackTests(unittest.TestCase):
    """The real affected.sh entrypoint in a scratch tree: uncertain plans explicitly execute full.sh."""

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="affected-shell-")
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        for directory in ("scripts/ci", "scripts/test", "bin"):
            (self.root / directory).mkdir(parents=True)
        shutil.copy2(ROOT / "scripts/ci/affected.sh", self.root / "scripts/ci/affected.sh")
        (self.root / "scripts/test/go_trimpath.sh").write_text('#!/bin/sh\nprintf "%s\\n" "${GOFLAGS:-}"\n')
        (self.root / "scripts/test/check-fast.sh").write_text('#!/bin/bash\nexit "${FAST_RC:-0}"\n')
        (self.root / "scripts/ci/common.sh").write_text("""
CI_IMPLEMENTATION_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
CI_ROOT="$CI_IMPLEMENTATION_ROOT"
cd "$CI_ROOT"
ci_run() {
  local label="$1" seconds="$2"
  shift 2
  printf '%s\\n' "$label" >> "$CALLS"
  if [ "$label" = "Affected plan" ] && [ "${PLAN_FAIL:-0}" = 1 ]; then return 2; fi
  "$@"
}
""")
        (self.root / "scripts/ci/affected.py").write_text("""#!/usr/bin/env python3
import json
import os
import sys
if "--json" not in sys.argv:
    print("Affected plan")
    raise SystemExit(0)
mode = os.environ.get("PLAN_MODE", "small")
if mode == "invalid-json":
    print("{not json")
elif mode == "full":
    print(json.dumps({"full": True, "changed": ["new-area/tool.go"], "go_packages": [],
                      "go_guards": False, "budgets": {}}))
elif mode == "go":
    print(json.dumps({"full": False, "changed": ["server/internal/wire/a.go"],
                      "go_packages": ["example.com/server/internal/wire"], "go_guards": False,
                      "budgets": {"test_seconds": 900, "vet_seconds": 300, "vet_workers": 0}}))
else:
    print(json.dumps({"full": False, "changed": ["server/internal/wire/a.go"], "go_packages": [],
                      "go_guards": False, "budgets": {"test_seconds": 900, "vet_seconds": 300,
                                                      "vet_workers": 0}}))
""")
        (self.root / "scripts/ci/full.sh").write_text('#!/bin/bash\necho ran > "$FULL_RAN"\n')
        docker = self.root / "bin/docker"
        docker.write_text("#!/bin/sh\nexit 0\n")
        docker.chmod(0o755)
        self.full_ran = self.root / "full-ran"
        self.calls = self.root / "calls"

    def run_affected(self, **extra):
        env = dict(os.environ, PATH=str(self.root / "bin") + os.pathsep + os.environ["PATH"],
                   TMPDIR=str(self.root), CALLS=str(self.calls), FULL_RAN=str(self.full_ran), **extra)
        return subprocess.run([host_bash.bash(), str(self.root / "scripts/ci/affected.sh")], cwd=self.root, env=env,
                              capture_output=True, text=True, timeout=30)

    def assert_full(self, result, message):
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertTrue(self.full_ran.exists(), result.stdout + result.stderr)
        self.assertIn(message, result.stderr)

    def test_a_failed_first_plan_runs_full(self):
        self.assert_full(self.run_affected(PLAN_FAIL="1"), "the first path plan failed")

    def test_a_full_plan_runs_full(self):
        self.assert_full(self.run_affected(PLAN_MODE="full"), "cannot be safely narrowed")

    def test_an_unreadable_plan_state_runs_full_instead_of_looking_empty(self):
        self.assert_full(self.run_affected(PLAN_MODE="invalid-json"), "plan state cannot be read")

    def test_check_fast_planning_exit_2_runs_full(self):
        self.assert_full(self.run_affected(PLAN_MODE="small", FAST_RC="2"),
                         "check-fast could not plan the change")

    def test_only_the_go_tests_build_without_dwarf(self):
        # The affected Go tests take go_trimpath.sh --test's value (#26136); go vet and check-fast beside them keep
        # GOFLAGS, and no program they start sees TEST_GOFLAGS. Each fake records "<name>|<GOFLAGS>|<exported or not>".
        record = '"$GOFLAGS" "${TEST_GOFLAGS+exported}" >> "$CALLS"\n'
        (self.root / "scripts/test/go_trimpath.sh").write_text(
            '#!/bin/sh\nif [ "$*" = --test ]; then printf "%s\\n" "$GOFLAGS -test-flags"; '
            'else printf "%s\\n" "$GOFLAGS"; fi\n')
        (self.root / "scripts/test/check-fast.sh").write_text("#!/bin/bash\nprintf 'check-fast|%s|%s\\n' " + record)
        go = self.root / "bin/go"  # go vet and go list (no package builds for Windows here)
        go.write_text("#!/bin/sh\nprintf 'go %s|%s|%s\\n' \"$1\" " + record)
        go.chmod(0o755)
        (self.root / "scripts/ci/postgres.py").write_text("")
        (self.root / "scripts/ci/server-shards.py").write_text(
            "import os\nwith open(os.environ['CALLS'], 'a') as calls:\n"
            "    calls.write('server-shards|%s|%s\\n' % (os.environ.get('GOFLAGS', ''),\n"
            "                'exported' if 'TEST_GOFLAGS' in os.environ else ''))\n")
        (self.root / "server").mkdir()
        result = self.run_affected(PLAN_MODE="go", GOFLAGS="-mod=readonly")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertFalse(self.full_ran.exists())
        rows = sorted(line for line in self.calls.read_text().splitlines() if "|" in line)
        self.assertEqual(rows, ["check-fast|-mod=readonly|", "go list|-mod=readonly|", "go vet|-mod=readonly|",
                                "server-shards|-mod=readonly -test-flags|"])

    def test_the_affected_go_tests_are_told_their_packages_are_vetted(self):
        (self.root / "scripts/ci/postgres.py").write_text("")
        (self.root / "scripts/ci/server-shards.py").write_text(
            "import os, sys\nwith open(os.environ['CALLS'], 'a') as calls:\n"
            "    calls.write('server-shards %s\\n' % ' '.join(sys.argv[1:]))\n")
        go = self.root / "bin/go"
        go.write_text("#!/bin/sh\nexit 0\n")
        go.chmod(0o755)
        (self.root / "server").mkdir()
        result = self.run_affected(PLAN_MODE="go")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        calls = self.calls.read_text().splitlines()
        self.assertIn("Go vet (affected packages, Linux)", calls)
        shard = [line.split()[1:] for line in calls if line.startswith("server-shards ")]
        self.assertEqual(len(shard), 1, calls)
        self.assertEqual(shard[0][0], "affected")
        self.assertIn("--vetted", shard[0])
        self.assertEqual(Path(shard[0][shard[0].index("--packages-file") + 1]).name, "packages.txt")

    def test_a_small_plan_without_go_packages_runs_only_check_fast(self):
        result = self.run_affected(PLAN_MODE="small", FAST_RC="0")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertFalse(self.full_ran.exists())
        self.assertNotIn("Affected Go tests with Postgres", self.calls.read_text())


if __name__ == "__main__":
    unittest.main()

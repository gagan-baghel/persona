"""go_trimpath.sh: GOFLAGS with -trimpath added, keeping the caller's flags (#10614); with --test, the flags that leave
DWARF out of test binaries (#26136)."""
import importlib.util
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "scripts/test/go_trimpath.sh"
PARTITIONED = ROOT / "scripts/test/go_test_partitioned.py"
SH = shutil.which("sh") or "/bin/sh"
# A fake go answers `go env GOFLAGS` as the real one does: the environment's value, else (unset or empty) the go env
# file's.
FAKE_GO = '#!/bin/sh\n[ "$*" = "env GOFLAGS" ] || exit 2\nprintf "%s\\n" "${GOFLAGS:-$FAKE_GO_ENV_FILE}"\n'
# The Python copies (the PR watcher, the server test launcher) follow the same rule.
COPIES = {"pr_watch_common": ROOT / "scripts/operations/pr_watch_common.py",
          "server_test_env": ROOT / "scripts/test/server_test_env.py"}
CASES = (
    ("", "-trimpath"),
    ("-mod=readonly", "-mod=readonly -trimpath"),
    ("-gcflags=all=-dwarf=false -ldflags=-w", "-gcflags=all=-dwarf=false -ldflags=-w -trimpath"),
    ("-trimpath", "-trimpath"),
    ("-mod=mod --trimpath", "-mod=mod --trimpath"),
    ("-trimpath=true -mod=mod", "-trimpath=true -mod=mod"),
    ("-trimpath=false", "-trimpath=false"),  # an explicit opt-out stays
    ("-tags=trimpathx", "-tags=trimpathx -trimpath"),
)
# What --test adds for steps that only build and run test binaries: no DWARF for the assistant root package and its test
# variant, and none in the linked test binaries.
DWARF_OFF = "-gcflags=github.com/nwverse/persona/server/internal/assistant=-dwarf=false -ldflags=-w"
# --test's output for each base value: the -trimpath rule as above, then the two flags unless the base already sets
# -gcflags or -ldflags (the caller's flags win).
TEST_CASES = (
    ("", "-trimpath " + DWARF_OFF),
    ("-mod=readonly", "-mod=readonly -trimpath " + DWARF_OFF),
    ("-trimpath", "-trimpath " + DWARF_OFF),  # -trimpath alone no longer ends the script early
    ("-mod=readonly -trimpath", "-mod=readonly -trimpath " + DWARF_OFF),
    ("-trimpath=false", "-trimpath=false " + DWARF_OFF),
    ("-tags=gcflagsx", "-tags=gcflagsx -trimpath " + DWARF_OFF),
    # The PR watcher's own value passes through.
    ("-gcflags=all=-dwarf=false -ldflags=-w", "-gcflags=all=-dwarf=false -ldflags=-w -trimpath"),
    ("--gcflags=all=-N", "--gcflags=all=-N -trimpath"),
    ("-ldflags=-X=main.v=1 -trimpath", "-ldflags=-X=main.v=1 -trimpath"),
    ("--ldflags=-X=main.v=1", "--ldflags=-X=main.v=1 -trimpath"),
    # Go splits GOFLAGS with quoted.Split: a quoted entry is the caller's flag too.
    ("'-ldflags=-X main.v=1'", "'-ldflags=-X main.v=1' -trimpath"),
    ('"-gcflags=all=-N -l"', '"-gcflags=all=-N -l" -trimpath'),
    ("-mod=readonly -trimpath " + DWARF_OFF, "-mod=readonly -trimpath " + DWARF_OFF),  # a second run changes nothing
)


def load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class GoTrimpathTests(unittest.TestCase):
    def setUp(self):
        self.bin = Path(tempfile.mkdtemp(prefix="go-trimpath-test-"))
        self.addCleanup(shutil.rmtree, self.bin)
        (self.bin / "go").write_text(FAKE_GO)
        (self.bin / "go").chmod(0o755)

    def run_script(self, path, *args, **env):
        environment = {key: value for key, value in os.environ.items()
                       if key not in ("GOFLAGS", "FAKE_GO_ENV_FILE", "PERSONA_GO_TEST_DWARF")}
        environment.update(PATH=path, **env)
        result = subprocess.run([SH, str(SCRIPT), *args], env=environment, capture_output=True, text=True, timeout=30)
        self.assertEqual(result.returncode, 0, result.stderr)
        return result.stdout.rstrip("\n")

    def test_adds_trimpath_to_the_environment_value(self):
        for value, expected in CASES:
            with self.subTest(value=value):
                self.assertEqual(self.run_script(str(self.bin), GOFLAGS=value), expected)

    def test_a_go_env_file_value_is_kept(self):
        # `go env -w GOFLAGS=...` counts as user-set: an exported GOFLAGS would otherwise replace it.
        self.assertEqual(self.run_script(str(self.bin)), "-trimpath")
        self.assertEqual(self.run_script(str(self.bin), FAKE_GO_ENV_FILE="-mod=mod"), "-mod=mod -trimpath")
        self.assertEqual(self.run_script(str(self.bin), FAKE_GO_ENV_FILE="-trimpath"), "-trimpath")
        # An empty GOFLAGS counts as unset: go reports the env file's value.
        self.assertEqual(self.run_script(str(self.bin), GOFLAGS="", FAKE_GO_ENV_FILE="-mod=mod"), "-mod=mod -trimpath")

    def test_without_go_the_environment_value_is_the_base(self):
        empty = self.bin / "empty"
        empty.mkdir()
        self.assertEqual(self.run_script(str(empty), GOFLAGS="-mod=readonly"), "-mod=readonly -trimpath")
        self.assertEqual(self.run_script(str(empty)), "-trimpath")

    def test_flags_are_not_glob_expanded(self):
        (self.bin / "-trimpath").write_text("")  # a file a glob would match must not count as the flag
        environment = {key: value for key, value in os.environ.items() if key != "GOFLAGS"}
        environment.update(PATH=str(self.bin), GOFLAGS="-*")
        result = subprocess.run([SH, str(SCRIPT)], cwd=self.bin, env=environment, capture_output=True, text=True,
                                timeout=30)
        self.assertEqual(result.stdout, "-* -trimpath\n", result.stderr)

    @unittest.skipUnless(shutil.which("go"), "needs go")
    def test_real_go_reports_the_environment_value(self):
        self.assertEqual(self.run_script(os.environ["PATH"], GOFLAGS="-mod=readonly"), "-mod=readonly -trimpath")

    def test_test_mode_adds_the_dwarf_flags_unless_the_base_sets_its_own(self):
        for value, expected in TEST_CASES:
            with self.subTest(value=value):
                self.assertEqual(self.run_script(str(self.bin), "--test", GOFLAGS=value), expected)

    def test_the_switch_keeps_dwarf(self):
        # Any value but empty or 0 turns the flags off: --test then prints what the helper prints without it.
        for switch in ("1", "yes"):
            for value, _ in CASES:
                with self.subTest(switch=switch, value=value):
                    kept = self.run_script(str(self.bin), "--test", GOFLAGS=value, PERSONA_GO_TEST_DWARF=switch)
                    self.assertEqual(kept, self.run_script(str(self.bin), GOFLAGS=value))
        for switch in ("0", ""):
            with self.subTest(switch=switch):
                self.assertEqual(self.run_script(str(self.bin), "--test", GOFLAGS="", PERSONA_GO_TEST_DWARF=switch),
                                 "-trimpath " + DWARF_OFF)
        # Without --test the switch changes nothing.
        for value, expected in CASES:
            with self.subTest(mode="no argument", value=value):
                self.assertEqual(self.run_script(str(self.bin), GOFLAGS=value, PERSONA_GO_TEST_DWARF="0"), expected)

    def test_test_mode_reads_the_go_env_file(self):
        self.assertEqual(self.run_script(str(self.bin), "--test", FAKE_GO_ENV_FILE="-trimpath"),
                         "-trimpath " + DWARF_OFF)
        self.assertEqual(self.run_script(str(self.bin), "--test", FAKE_GO_ENV_FILE="-mod=mod"),
                         "-mod=mod -trimpath " + DWARF_OFF)

    def test_test_mode_without_go(self):
        empty = self.bin / "empty"
        empty.mkdir()
        self.assertEqual(self.run_script(str(empty), "--test", GOFLAGS="-mod=readonly"),
                         "-mod=readonly -trimpath " + DWARF_OFF)

    def test_test_mode_flags_are_not_glob_expanded(self):
        (self.bin / "-trimpath").write_text("")
        (self.bin / "-gcflags=x").write_text("")  # nor may a file a glob matches count as the caller's -gcflags
        environment = {key: value for key, value in os.environ.items()
                       if key not in ("GOFLAGS", "PERSONA_GO_TEST_DWARF")}
        environment.update(PATH=str(self.bin), GOFLAGS="-*")
        result = subprocess.run([SH, str(SCRIPT), "--test"], cwd=self.bin, env=environment, capture_output=True,
                                text=True, timeout=30)
        self.assertEqual(result.stdout, "-* -trimpath " + DWARF_OFF + "\n", result.stderr)

    def test_bad_arguments_print_the_usage(self):
        environment = {key: value for key, value in os.environ.items() if key != "GOFLAGS"}
        environment.update(PATH=str(self.bin))
        for args in (["--bogus"], ["--test", "--test"], ["-t"]):
            with self.subTest(args=args):
                result = subprocess.run([SH, str(SCRIPT), *args], env=environment, capture_output=True, text=True,
                                        timeout=30)
                self.assertEqual(result.returncode, 2)
                self.assertEqual(result.stdout, "")
                self.assertIn("usage", result.stderr)

    def test_the_partitioned_runner_still_splits_with_the_test_value(self):
        # go_test_partitioned.py runs a command it cannot parse unsplit; the --test value must not turn partitions off.
        partitioned = load("go_test_partitioned", PARTITIONED)
        goflags = self.run_script(str(self.bin), "--test", GOFLAGS="-mod=readonly")
        args = ["-count=1", "./internal/assistant"]
        self.assertTrue(partitioned.parse_test_args(args, goflags=goflags).valid)
        self.assertTrue(partitioned.parse_test_args(args, goflags=goflags + " -tags=persona_core_only").valid)

    def test_the_pattern_names_the_assistant_root_package(self):
        pattern = DWARF_OFF.split(" ")[0].removeprefix("-gcflags=").split("=-dwarf")[0]
        module = next(line.split()[1] for line in (ROOT / "server/go.mod").read_text().splitlines()
                      if line.startswith("module "))
        self.assertEqual(pattern, module + "/internal/assistant")
        self.assertTrue((ROOT / "server/internal/assistant").is_dir())
        self.assertIn(DWARF_OFF, SCRIPT.read_text())

    @unittest.skipUnless(shutil.which("go"), "needs go")
    def test_real_go_in_test_mode(self):
        self.assertEqual(self.run_script(os.environ["PATH"], "--test", GOFLAGS="-mod=readonly"),
                         "-mod=readonly -trimpath " + DWARF_OFF)

    def test_python_copies_follow_the_same_rule(self):
        for name, path in COPIES.items():
            module = load(name, path)
            for value, expected in CASES:
                with self.subTest(copy=name, value=value):
                    self.assertEqual(module.with_trimpath(value), expected)


if __name__ == "__main__":
    unittest.main()

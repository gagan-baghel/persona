"""Exercise the hosted server step's required recovery-drill verdicts."""
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

import yaml

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))  # scripts/, for host_bash
import host_bash  # noqa: E402

ROOT = Path(__file__).resolve().parents[2]


class RecoveryDrillCI(unittest.TestCase):
    def test_server_step_requires_the_drill_to_pass(self):
        workflow = yaml.safe_load((ROOT / ".github/workflows/server-test.yml").read_text())
        job = workflow["jobs"]["server"]
        step = next(step["run"] for step in job["steps"] if step.get("name") == "Server checks")
        drills = {row["shard"]: row["recovery-drill"] for row in job["strategy"]["matrix"].get("include", [])}
        with tempfile.TemporaryDirectory() as directory:
            server = Path(directory) / "scripts/ci/server.sh"
            server.parent.mkdir(parents=True)
            server.write_text('#!/bin/bash\nprintf "%s\\n" "$SERVER_OUTPUT"\nexit "$SERVER_EXIT"\n')
            server.chmod(0o700)
            for shards, drill, subtest in (
                (("managers", "core-managers"), "TestReferenceHubBuiltinSplitTableCutover",
                 "committed_restore_starts_previous_program"),
                (("other", "core-other"), "TestReferenceStandaloneManagerSplitTableRecovery",
                 "post_commit_startup_failure"),
            ):
                parent_passed = f"--- PASS: {drill} (1.00s)"
                # The shard prints Go's JSON Output fields, where subtest verdicts have no indentation.
                passed = f"--- PASS: {drill}/{subtest} (1.00s)\n{parent_passed}"
                for shard in shards:
                    for label, output, server_exit, expected in (
                        ("pass", passed, 0, 0),
                        ("skip", f"--- SKIP: {drill} (0.00s)", 0, 1),
                        ("subtest skip", f"--- SKIP: {drill}/case (0.00s)\n{passed}", 0, 1),
                        ("no match", "testing: warning: no tests to run", 0, 1),
                        ("parent only", parent_passed, 0, 1),
                        ("server failure", passed, 7, 7),
                    ):
                        with self.subTest(shard=shard, verdict=label):
                            env = dict(os.environ, RUNNER_TEMP=directory, CI_SERVER_SHARD=shard,
                                       CI_RECOVERY_DRILL=drills.get(shard, ""), SERVER_OUTPUT=output,
                                       SERVER_EXIT=str(server_exit))
                            result = subprocess.run([host_bash.bash(), "-e", "-o", "pipefail", "-c", step], cwd=directory,
                                                    env=env, capture_output=True, text=True, timeout=10)
                            self.assertEqual(result.returncode, expected, result.stdout + result.stderr)
                            if expected == 1:
                                self.assertIn("::error::Recovery drill", result.stdout)


if __name__ == "__main__":
    unittest.main()

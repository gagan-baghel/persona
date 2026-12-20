"""Focused tests for merge verification's Go parallelism and controlled-host guard."""
import json
from pathlib import Path
import sys
import tempfile
import unittest
from types import SimpleNamespace
from unittest import mock

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts/ci"))
import merge_verify as mv  # noqa: E402


class ControlledGoFlagsTests(unittest.TestCase):
    def host_env(self, tmp, **values):
        env = {
            mv.CI_HOST_ENV: "",
            mv.CI_HOST_MARKER_ENV: str(Path(tmp) / "absent-host-marker"),
            mv.CI_SLOT_ENV: "",
            "PERSONA_CI_TICKET": "",
        }
        env.update(values)
        return env

    def test_bounds_and_preserves_parallelism(self):
        def values(flags):
            return mv._go_parallel_values(flags)

        self.assertEqual(values(mv._controlled_goflags({})), [2])
        self.assertEqual(values(mv._controlled_goflags({"GOFLAGS": "-p=1"})), [1])
        self.assertEqual(values(mv._controlled_goflags({}, "-p 3")), [2])
        self.assertEqual(values(mv._controlled_goflags({"GOFLAGS": "-p=16"})), [2])
        self.assertEqual(values(mv._controlled_goflags({mv.GOFLAGS_ENV: "-p=4"}, "-p=1")), [1])
        for quoted in ('-p="1"', "'-p=1'", '"-p=1"', "--p=1", "--p 1"):
            self.assertEqual(values(mv._controlled_goflags({"GOFLAGS": quoted})), [1], quoted)
        malformed = mv._controlled_goflags({"GOFLAGS": "-p=1 'unterminated"})
        self.assertEqual(values(malformed), [1])
        combined = mv._controlled_goflags({mv.GOFLAGS_ENV: "-p=8 -trimpath"}, "-p=16")
        self.assertEqual(values(combined), [2])
        self.assertIn("-trimpath", combined)
        repeated = mv._controlled_goflags({mv.GOFLAGS_ENV: "-mod=readonly -p=8 -p=16 -tags=foo"})
        self.assertEqual(repeated.count("-p="), 1)
        self.assertIn("-mod=readonly", repeated)
        self.assertIn("-tags=foo", repeated)
        for invalid in ("-p=0", "-p=-1"):
            cleaned = mv._controlled_goflags({"GOFLAGS": invalid})
            self.assertEqual(mv._go_parallel_values(cleaned), [2], invalid)
            self.assertNotIn(invalid, cleaned)

    def test_quoted_ldflags_and_vet_keep_their_meaning(self):
        raw = '-ldflags="-X main.ver=1 -p 8 -s" -p=1'
        self.assertEqual(mv._go_parallel_values(raw), [1])
        replaced = mv._with_go_parallel(raw, 2)
        self.assertIn("-X main.ver=1 -p 8 -s", replaced)
        vet = mv._goflags_for_vet(replaced)
        self.assertNotIn("ldflags", vet)
        self.assertNotIn("main.ver", vet)
        self.assertEqual(mv._go_parallel_values(vet), [2])
        separate = mv._goflags_for_vet('-ldflags "-X a=b" -p=1 -trimpath')
        self.assertEqual(mv._go_parallel_values(separate), [1])
        self.assertNotIn("ldflags", separate)

    def test_sandbox_and_vet_preserve_smaller_host_parallelism(self):
        with tempfile.TemporaryDirectory(prefix="test-goflags-env-") as tmp:
            base = {"PATH": "/usr/bin:/bin", "HOME": tmp, "GOFLAGS": "-p=1"}
            env = mv.build_sandbox_env(base, Path(tmp), Path(tmp) / "cache", {})
            self.assertEqual(mv._go_parallel_values(env["GOFLAGS"]), [1])
            self.assertEqual(mv._go_parallel_values(mv._goflags_for_vet(env["GOFLAGS"])), [1])

    def test_resolve_host_go_paths_reads_global_goflags(self):
        payload = json.dumps({"GOMODCACHE": "/mod", "GOPATH": "/go", "GOROOT": "/goroot", "GOFLAGS": "-p=1"})
        with mock.patch.object(mv.shutil, "which", return_value="/usr/bin/go"), \
                mock.patch.object(mv, "run_bounded", return_value=(0, payload, "")) as run:
            values = mv.resolve_host_go_paths({"PATH": "/usr/bin"})
        self.assertEqual(values["GOFLAGS"], "-p=1")
        self.assertIn("GOFLAGS", run.call_args.args[0])

    def test_controlled_host_branches(self):
        with tempfile.TemporaryDirectory(prefix="test-ci-host-") as tmp:
            absent = self.host_env(tmp)
            self.assertIsNone(mv.controlled_ci_host_reason(absent))
            for false in ("0", "false", "no", "off"):
                self.assertIsNone(mv.controlled_ci_host_reason(self.host_env(tmp, **{mv.CI_HOST_ENV: false})))
            self.assertEqual(mv.controlled_ci_host_reason(self.host_env(tmp, **{mv.CI_HOST_ENV: "1"})), mv.CI_HOST_ENV)
            self.assertIsNone(mv.controlled_ci_host_reason(self.host_env(
                tmp, **{mv.CI_HOST_ENV: "1", mv.CI_SLOT_ENV: "1"})))
            self.assertIsNone(mv.controlled_ci_host_reason(self.host_env(
                tmp, **{mv.CI_HOST_ENV: "1", "PERSONA_CI_TICKET": "ticket"})))
            marker = Path(tmp) / "host-marker"
            marker.write_text("controlled\n", encoding="utf-8")
            marked = self.host_env(tmp, **{mv.CI_HOST_MARKER_ENV: str(marker)})
            self.assertEqual(mv.controlled_ci_host_reason(marked), mv.CI_HOST_MARKER_ENV)
            with self.assertRaises(mv.VerifyError):
                mv.enforce_controlled_ci_host(marked)
            for false in ("0", "false", "no", "off"):
                blocked = dict(marked, **{mv.ALLOW_CI_HOST_ENV: false})
                with self.assertRaises(mv.VerifyError, msg=false):
                    mv.enforce_controlled_ci_host(blocked)
            mv.enforce_controlled_ci_host(dict(marked, **{mv.ALLOW_CI_HOST_ENV: "1"}))

    def test_check_guards_only_go_or_web_verification(self):
        with tempfile.TemporaryDirectory(prefix="test-check-guard-") as tmp:
            git_result = SimpleNamespace(stdout="0" * 40 + "\n")
            with mock.patch.object(mv, "_temp_parent_dir", return_value=tmp), \
                    mock.patch.object(mv, "sweep_stale_worktrees"), \
                    mock.patch.object(mv, "git", return_value=git_result), \
                    mock.patch.object(mv, "discover_repo_manifests", return_value=([], [], False)), \
                    mock.patch.object(mv, "changed_paths", return_value=["docs/readme.md"]), \
                    mock.patch.object(mv, "enforce_controlled_ci_host") as guard:
                mv.check(tmp, "base", "head", out=lambda _: None)
                guard.assert_not_called()

            with mock.patch.object(mv, "_temp_parent_dir", return_value=tmp), \
                    mock.patch.object(mv, "sweep_stale_worktrees"), \
                    mock.patch.object(mv, "git", return_value=git_result), \
                    mock.patch.object(mv, "discover_repo_manifests", return_value=([], [], True)), \
                    mock.patch.object(mv, "changed_paths", return_value=["web/src/app.ts"]), \
                    mock.patch.object(mv, "enforce_controlled_ci_host", side_effect=mv.VerifyError("stop")) as guard:
                with self.assertRaises(mv.VerifyError):
                    mv.check(tmp, "base", "head", out=lambda _: None)
                guard.assert_called_once()


if __name__ == "__main__":
    unittest.main()

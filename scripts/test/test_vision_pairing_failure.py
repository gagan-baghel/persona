from pathlib import Path
import json
import os
import subprocess
import sys
import tempfile
import time
import unittest
from unittest import mock


ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts/ci"))
import vision_pairing_failure as failure

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))  # scripts/, for host_bash
import host_bash  # noqa: E402

UDID = "11111111-1111-4111-8111-111111111111"


class PairingFailureTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.source = self.root / "pairing-Light"
        self.source.mkdir()
        self.dest = self.root / "diagnostics/pairing-failure/Light"
        self.reports = self.root / "reports"
        self.reports.mkdir()
        (self.source / "device.log").write_text("create\n" + UDID + "\n")

    def test_failed_test_retains_result_logs_partial_checkpoints_and_scoped_crash(self):
        for name in ("hub.log", "capture.log", "pairing.png"):
            (self.source / name).write_bytes(b"evidence")
        private = self.root / "private.txt"
        private.write_text("private fixture")
        (self.source / "cold-reconnected.png").symlink_to(private)
        bundle = self.source / "tests.xcresult"
        (bundle / "Data").mkdir(parents=True)
        (bundle / "Data/blob").write_text("result")
        (bundle / "external").symlink_to(private)
        now = int(time.time())
        crash = self.reports / "PersonaVisionUITests-Runner-current.ips"
        crash.write_text("/CoreSimulator/Devices/" + UDID + "/data/")
        other = self.reports / "Persona-other.ips"
        other.write_text("unrelated simulator")
        stale = self.reports / "Persona-old.crash"
        stale.write_text(UDID)
        os.utime(stale, (now - 3600, now - 3600))
        (self.reports / "Persona-link.ips").symlink_to(private)
        reader = mock.Mock(return_value={"exit_code": 0})
        with mock.patch.dict(os.environ, GITHUB_ACTIONS="false"):
            report = failure.collect(self.source, self.dest, UDID, now - 10, 65,
                                     reports=self.reports, log_reader=reader)
        self.assertEqual(report["test_exit"], 65)
        reader.assert_called_once_with(UDID, self.dest)
        self.assertEqual(report["files"]["tests.xcresult"], "partial")
        self.assertEqual((self.dest / "tests.xcresult/Data/blob").read_text(), "result")
        for name in ("hub.log", "capture.log", "pairing.png"):
            self.assertEqual((self.dest / name).read_bytes(), b"evidence")
        self.assertFalse((self.dest / "tests.xcresult/external").exists())
        self.assertFalse((self.dest / "cold-reconnected.png").exists())
        self.assertEqual(sorted(path.name for path in (self.dest / "crashes").iterdir()), [crash.name])
        self.assertEqual(report["files"]["crashes"]["unattributed_in_window"], 1)

    def test_log_show_is_scoped_and_preserves_nonzero_exit(self):
        def runner(command, stdout, stderr, timeout):
            self.assertEqual(command, ["xcrun", "simctl", "spawn", UDID, "log", "show", "--last", "5m",
                                       "--style", "compact", "--predicate", 'process == "Persona"'])
            stdout.write(b"fixture error")
            return subprocess.CompletedProcess(command, 149)
        self.dest.mkdir(parents=True)
        with mock.patch.object(failure.subprocess, "run", side_effect=runner):
            result = failure.simulator_log(UDID, self.dest)
        self.assertEqual(result["exit_code"], 149)
        self.assertEqual((self.dest / "persona-last-5m.log").read_bytes(), b"fixture error")

    def test_hosted_bundle_fallback_does_not_claim_a_foreign_device(self):
        header = '{"bundleID":"org.example.persona.ci.visionuitests.xctrunner"}\n'
        scoped = self.reports / 'PersonaVisionUITests-Runner-hosted.ips'
        scoped.write_text(header)
        foreign = self.reports / 'PersonaVisionUITests-Runner-other.ips'
        foreign.write_text(header + '/CoreSimulator/Devices/22222222-2222-4222-8222-222222222222/data/')
        with mock.patch.dict(os.environ, GITHUB_ACTIONS="true"):
            report = failure.save_reports(self.reports, self.root / 'crashes', UDID, 0, time.time())
        self.assertEqual(report["saved"], [scoped.name])
        self.assertEqual(report["by_hosted_bundle_and_time_only"], [scoped.name])

    def test_exit_trap_collects_before_device_cleanup_and_keeps_original_failure(self):
        shell = """
set -euo pipefail
source "$1/scripts/ci/vision_pairing.sh"
CI_ROOT="$1"; OUTPUT="$2"; DIAGNOSTICS="$3"
SIM_NAME="fixture" vision_device=fixture vision_runtime=fixture
ci_run() { return 65; }
cleanup_device() { test -s "$DIAGNOSTICS/pairing-failure/Light/collection.json" && touch "$OUTPUT/cleaned"; }
vision_journey_case Light pairing PairingReconnectTests PairAndReconnect MOCK_RESTART pairing paired restart-reconnected cold-reconnected
"""
        out = self.root / "owned"
        out.mkdir()
        proc = subprocess.run([host_bash.bash(),"-c",shell,"--",str(ROOT),str(out),str(self.root / "diagnostics")],
                              capture_output=True, text=True)
        self.assertEqual(proc.returncode, 65, proc.stderr)
        self.assertTrue((out / "cleaned").exists(), proc.stderr)
        report = json.loads((self.dest / "collection.json").read_text())
        self.assertEqual(report["test_exit"], 65)
        self.assertIn("no owned device", report["files"]["simulator_log"])

    def test_xcode_failure_publishes_the_nested_bundle_and_fixture_logs(self):
        fixture = self.root / "scripts/mock"
        fixture.mkdir(parents=True)
        (fixture / "mock_hub.py").write_text("import signal\nprint('mock hub on 127.0.0.1:18761', flush=True)\nsignal.pause()\n")
        out = self.root / "owned"
        out.mkdir()
        shell = """
set -euo pipefail
source "$1/scripts/ci/vision_pairing.sh"
CI_ROOT="$1"; SOURCE="$2"; OUTPUT="$3"; DIAGNOSTICS="$4"
SIM_NAME=fixture vision_device=fixture vision_runtime=fixture
journey_xcode=(xcodebuild)
ci_run() {
  case "$1" in
    Create*) echo synthetic-device ;;
    Test*) mkdir -p "$OUTPUT/pairing-Light/tests.xcresult/Data"
           echo sample > "$OUTPUT/pairing-Light/tests.xcresult/Data/blob"; return 65 ;;
  esac
}
simulator_udid() { cat "$1"; }
cleanup_device() { touch "$OUTPUT/cleaned"; }
vision_journey_case Light pairing PairingReconnectTests PairAndReconnect MOCK_RESTART pairing paired restart-reconnected cold-reconnected
"""
        proc = subprocess.run([host_bash.bash(), "-c", shell, "--", str(ROOT), str(self.root), str(out), str(self.root / "diagnostics")],
                              capture_output=True, text=True, timeout=30)
        self.assertEqual(proc.returncode, 65, proc.stderr)
        self.assertTrue((out / "cleaned").exists())
        self.assertIn("mock hub on", (self.dest / "hub.log").read_text())
        self.assertTrue((self.dest / "capture.log").is_file())
        self.assertEqual((self.dest / "tests.xcresult/Data/blob").read_text().strip(), "sample")

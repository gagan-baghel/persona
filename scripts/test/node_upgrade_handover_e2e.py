#!/usr/bin/env python3
"""Drive the isolated real dual-binary resident-upgrade handover E2E suite.

This is the Wave 6-4 offline characterization entry point for Tracking Issue
#33387. It compiles the real ``server/cmd/personad`` product twice (v1/v2) and
runs ``server/internal/nodecmd/resident_upgrade_e2e_test.go`` on Linux. Every
scenario gets its own short HOME / PERSONA_HOME / XDG_RUNTIME_DIR / attach
socket, so the host's ``~/.persona``, default ports and systemd/launchd are
never touched, and no Docker or root access is required.

The driver:

* runs the Go suite with the bounded CPU/memory budget used on the idle worker;
* captures per-scenario results and timings;
* verifies the suite left no orphaned scenario processes and did not create
  state under the operator's real PERSONA_HOME/HOME;
* writes a structured ``summary.json`` into its result directory;
* prints exactly one final line, ``PASS`` or ``FAIL``.

Usage:
    python3 scripts/test/node_upgrade_handover_e2e.py [--output-dir DIR]
        [--keep] [--scenarios a,b] [--go GO_BIN] [--skip-build]

Exit code is 0 only when every selected scenario passes and cleanup checks pass.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import shutil
import signal
import subprocess
import sys
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SERVER_DIR = ROOT / "server"
TEST_PKG = "./internal/nodecmd/"
# The dedicated -run pattern selects only the resident upgrade suite; the gate
# inside the test also recognizes this pattern, so a plain `go test` (including
# CI shards and -short) skips the heavy binary build.
RUN_PATTERN = r"TestResidentUpgrade"
SCENARIO_RE = re.compile(r"^--- (PASS|FAIL|SKIP): (TestResidentUpgrade\w+)(?:/(\S+))?\s+\(([\d.]+)s\)")
RUN_RE = re.compile(r"^=== RUN\s+(TestResidentUpgrade\w+)")
ROOT_RE = re.compile(r"W64 E2E evidence root retained: (\S+)")

DEFAULT_SCENARIOS = [
    "TestResidentUpgradeEmptyInventory",   # E8 + E10
    "TestResidentUpgradeActiveStream",      # E1
    "TestResidentUpgradeLegacyKill",        # E4
    "TestResidentUpgradeWatchdogRollback",  # E7
    "TestResidentUpgradeCodexApproval",    # E5
    "TestResidentUpgradeClaudePluginApproval",  # E6 (W6-3b)
    "TestResidentUpgradeRecoveryState",     # E2
]


def log(msg: str) -> None:
    print(f"[w6-4] {msg}", flush=True)


def find_go(explicit: str | None) -> str:
    if explicit:
        return explicit
    found = shutil.which("go")
    if found:
        return found
    for candidate in ("/usr/local/go/bin/go", "/usr/lib/go/bin/go"):
        if Path(candidate).exists():
            return candidate
    raise SystemExit("FAIL: go toolchain not found on PATH; pass --go")


def prune_stale_caches(max_age_hours: float = 24.0) -> None:
    """Remove leftover scenario roots and shared binary caches from killed runs."""
    tmp = Path(os.environ.get("TMPDIR", "/tmp"))
    cutoff = time.time() - max_age_hours * 3600
    for pattern in ("w64e2e-*", "w64-personad-bins-*"):
        for path in tmp.glob(pattern):
            try:
                if path.is_dir() and path.stat().st_mtime < cutoff:
                    shutil.rmtree(path, ignore_errors=True)
            except OSError:
                pass


def host_state_snapshot() -> dict[str, list[str]]:
    """List w64-related artifacts already present in the real state locations.

    A raw mtime snapshot of ``~/.persona`` is not usable on a shared idle worker:
    the operator's own live services rewrite it continuously. Instead we record
    the set of w64-scenario artifacts (and the default attach socket identity) so
    the post-run check can prove the suite never wrote into the host store.
    """
    home = Path(os.environ.get("HOME", str(Path.home())))
    roots = [home / ".persona"]
    persona_home = os.environ.get("PERSONA_HOME")
    if persona_home:
        roots.append(Path(persona_home))
    snap: dict[str, list[str]] = {}
    for root in roots:
        if not root.exists():
            continue
        hits: list[str] = []
        try:
            for path in root.rglob("*"):
                name = path.name
                if "w64e2e" in name or name.startswith("w64-personad-bins"):
                    hits.append(str(path))
        except OSError:
            continue
        snap[str(root)] = hits
    return snap


def host_state_changed(before: dict[str, list[str]]) -> list[str]:
    """Return host state roots that gained w64 artifacts during the run."""
    changed: list[str] = []
    home = Path(os.environ.get("HOME", str(Path.home())))
    roots = [home / ".persona"]
    persona_home = os.environ.get("PERSONA_HOME")
    if persona_home:
        roots.append(Path(persona_home))
    for root in roots:
        key = str(root)
        if not root.exists():
            continue
        before_hits = set(before.get(key, []))
        try:
            for path in root.rglob("*"):
                name = path.name
                if ("w64e2e" in name or name.startswith("w64-personad-bins")) and str(path) not in before_hits:
                    changed.append(str(path))
        except OSError:
            continue
    return changed


def orphan_scenario_processes() -> list[int]:
    """Return PIDs whose cmdline still references a w64e2e scenario root."""
    pids: list[int] = []
    proc = Path("/proc")
    if not proc.exists():
        return pids
    for entry in proc.iterdir():
        if not entry.name.isdigit():
            continue
        try:
            raw = (entry / "cmdline").read_bytes()
        except OSError:
            continue
        cmdline = raw.replace(b"\x00", b" ").decode("utf-8", "replace")
        if "w64e2e-" in cmdline or "w64-personad-bins-" in cmdline:
            pids.append(int(entry.name))
    return pids


def wait_orphans_gone(timeout: float = 15.0) -> list[int]:
    deadline = time.monotonic() + timeout
    remaining = orphan_scenario_processes()
    while remaining and time.monotonic() < deadline:
        time.sleep(0.5)
        remaining = orphan_scenario_processes()
    return remaining


def build_test_binary(go: str, env: dict[str, str], result_dir: Path) -> Path:
    binary = result_dir / "nodecmd-w64-e2e.test"
    log("compiling the nodecmd test binary once (shared by all scenarios) ...")
    started = time.monotonic()
    cmd = ["nice", "-n", "10", go, "test", "-p", "8", "-c", "-o", str(binary), TEST_PKG]
    proc = subprocess.run(
        cmd, cwd=SERVER_DIR, env=env, capture_output=True, text=True, timeout=900
    )
    (result_dir / "build.log").write_text(proc.stdout + proc.stderr, encoding="utf-8")
    if proc.returncode != 0:
        tail = (proc.stdout + proc.stderr)[-4000:]
        raise RuntimeError(f"go test -c failed (rc={proc.returncode}):\n{tail}")
    log(f"test binary ready in {time.monotonic() - started:.1f}s")
    return binary


def run_suite(
    go: str,
    env: dict[str, str],
    binary: Path,
    result_dir: Path,
    scenarios: list[str],
) -> tuple[int, dict[str, dict]]:
    pattern = "|".join(scenarios) if scenarios != DEFAULT_SCENARIOS else RUN_PATTERN
    # The compiled binary is a test binary: -test.run selects the suite.
    # nice -n 10 keeps the heavy compile/test burst from starving the shared idle
    # worker; GOMAXPROCS/GOMEMLIMIT in env bound CPU and memory.
    cmd = ["nice", "-n", "10", str(binary),
        "-test.v",
        "-test.count=1",
        "-test.timeout=20m",
        f"-test.run={pattern}",
    ]
    log("running real dual-binary E2E scenarios (resource budget 12 CPUs / 16 GiB) ...")
    started = time.monotonic()
    proc = subprocess.Popen(
        cmd, cwd=SERVER_DIR, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
        text=True, bufsize=1, start_new_session=True,
    )
    assert proc.stdout is not None
    output_lines: list[str] = []
    scenario_stats: dict[str, dict] = {}
    current: str | None = None
    evidence_roots: list[str] = []
    try:
        for line in proc.stdout:
            output_lines.append(line)
            stripped = line.rstrip("\n")
            m = RUN_RE.match(stripped)
            if m:
                current = m.group(1)
                scenario_stats.setdefault(current, {"status": "running", "duration_s": None})
                log(f"START {current}")
            m = SCENARIO_RE.match(stripped)
            if m:
                status, name, _sub, duration = m.groups()
                scenario_stats[name] = {
                    "status": status.lower(),
                    "duration_s": float(duration),
                }
                log(f"{status} {name} ({duration}s)")
                current = None
            m = ROOT_RE.search(stripped)
            if m:
                evidence_roots.append(m.group(1))
        rc = proc.wait(timeout=60)
    except KeyboardInterrupt:
        os.killpg(proc.pid, signal.SIGKILL)
        raise
    elapsed = time.monotonic() - started
    (result_dir / "suite.log").write_text("".join(output_lines), encoding="utf-8")
    log(f"suite process exited rc={rc} in {elapsed:.1f}s")
    return rc, {
        "scenarios": scenario_stats,
        "elapsed_s": round(elapsed, 2),
        "evidence_roots": sorted(set(evidence_roots)),
    }


def make_env(go: str) -> dict[str, str]:
    env = os.environ.copy()
    env.update({
        "GOMAXPROCS": "12",
        "GOMEMLIMIT": "16GiB",
        "GOTOOLCHAIN": "auto",
        "GOFLAGS": env.get("GOFLAGS", ""),
    })
    # nice is applied by the caller via preexec; ensure go is reachable.
    env["PATH"] = str(Path(go).parent) + os.pathsep + env.get("PATH", "")
    return env


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output-dir", default=None, help="result directory (default: temp dir)")
    parser.add_argument("--keep", action="store_true", help="retain scenario roots on success")
    parser.add_argument("--scenarios", default="", help="comma-separated subset of test names")
    parser.add_argument("--go", default=None, help="go binary path")
    parser.add_argument("--skip-build", action="store_true", help="reuse an existing compiled binary")
    args = parser.parse_args()

    if sys.platform != "linux":
        print("FAIL: node upgrade handover E2E requires Linux (/proc process-tree checks)")
        return 1

    go = find_go(args.go)
    scenarios = [s.strip() for s in args.scenarios.split(",") if s.strip()] or DEFAULT_SCENARIOS

    prune_stale_caches()

    if args.output_dir:
        # Resolve before any child runs with cwd=SERVER_DIR (the build invokes
        # `go test -c -o <result_dir>/...` with that cwd): a relative path would be
        # interpreted relative to server/, creating the binary under the wrong tree.
        result_dir = Path(args.output_dir).expanduser().resolve()
        result_dir.mkdir(parents=True, exist_ok=True)
    else:
        result_dir = Path(tempfile_mkdtemp())
    result_dir.mkdir(parents=True, exist_ok=True)
    log(f"result directory: {result_dir}")

    env = make_env(go)
    if args.keep:
        # The Go suite keeps every W64 E2E root when this exact variable is "1"
        # (see w64NewRoot in resident_upgrade_e2e_test.go). Propagate it to the
        # compiled test binary and the build environment alike.
        env["W64_KEEP_ROOTS"] = "1"
    host_before = host_state_snapshot()
    started_at = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())

    report: dict = {
        "suite": "node_upgrade_handover_e2e",
        "issue": "#33387",
        "wave": "Wave6-4",
        "started_at_utc": started_at,
        "go": subprocess.run([go, "version"], capture_output=True, text=True).stdout.strip(),
        "scenarios_requested": scenarios,
        "isolated": True,
        "docker_required": False,
        "root_required": False,
    }

    failures: list[str] = []
    try:
        if args.skip_build and (result_dir / "nodecmd-w64-e2e.test").exists():
            binary = result_dir / "nodecmd-w64-e2e.test"
        else:
            binary = build_test_binary(go, env, result_dir)

        # Run the suite under nice and the bounded Go resource env. The compiled
        # binary inherits GOMAXPROCS/GOMEMLIMIT; nice lowers scheduling priority.
        rc, run_info = run_suite(go, env, binary, result_dir, scenarios)
        report.update(run_info)

        if rc != 0:
            failures.append(f"go test rc={rc}")

        stats = run_info["scenarios"]
        for name in scenarios:
            st = stats.get(name)
            if st is None:
                failures.append(f"{name}: did not run (pattern/build failure)")
            elif st["status"] != "pass":
                failures.append(f"{name}: {st['status']}")

        # Cleanup / isolation verification.
        leftovers = wait_orphans_gone()
        if leftovers:
            failures.append(f"orphan scenario processes remain: {leftovers[:10]}")

        changed_host = host_state_changed(host_before)
        if changed_host:
            failures.append("host state changed outside isolated roots: " + ", ".join(changed_host))

        report["orphan_processes_after"] = leftovers
        report["host_state_changed"] = changed_host
        report["verdict"] = "PASS" if not failures else "FAIL"
        report["failures"] = failures
    except Exception as exc:  # noqa: BLE001 - driver must always emit a verdict
        report["verdict"] = "FAIL"
        report["failures"] = [f"driver error: {type(exc).__name__}: {exc}"]
        failures.append(report["failures"][0])
    finally:
        report["finished_at_utc"] = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        report_path = result_dir / "summary.json"
        report_path.write_text(json.dumps(report, indent=2, sort_keys=True) + "\n", encoding="utf-8")
        log(f"summary: {report_path}")
        if not args.keep:
            # Scenario roots self-delete on success (W64_KEEP_ROOTS unset). The
            # evidence roots retained after failure are listed in summary.json.
            pass

    verdict = report["verdict"]
    if verdict == "PASS":
        log("all scenarios passed; isolation and cleanup verified")
    else:
        for f in failures:
            log(f"FAILURE: {f}")
        log("see suite.log / build.log and retained W64 evidence roots in summary.json")
    # The final line of the whole program is the machine-readable verdict.
    print(verdict)
    return 0 if verdict == "PASS" else 1


def tempfile_mkdtemp() -> str:
    import tempfile

    return tempfile.mkdtemp(prefix="w6-4-e2e-")


if __name__ == "__main__":
    raise SystemExit(main())

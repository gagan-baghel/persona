#!/usr/bin/env python3
"""Build and test a PR merged onto the latest base before scripts/hooks/merge-pr.sh merges it.

scripts/hooks/merge-pr.sh runs this while holding persona-pr-merge.lock:

  python3 scripts/ci/merge_verify.py --root <repository> --base <base sha> --head <head sha>

It sweeps stale merge-verify-* worktrees whose owner PID is dead (skipping live owners and killing orphan child
process groups recorded by dead owners), creates a detached temporary worktree at <base>, merges <head> into it
(with commit signing and signature verification disabled), and verifies what the PR touches with credential
environment variables stripped (reusing scripts/test/server_test_env.py's isolation rules, POSIX umask 0022,
isolated HOME/TMPDIR under resolved /tmp or resolved PERSONA_MERGE_VERIFY_TMPDIR, GOWORK=off, GOTOOLCHAIN=local,
and controlled GOFLAGS):

- Touched and dependent Go modules: discovers every non-testdata go.mod (including moved/deleted modules via the
  base tree and non-Markdown //go:embed inputs) and builds the full local `replace` dependency graph. For each
  affected module:
  1. `go build ./...` followed by `go vet ./...` (with `-ldflags` stripped from GOFLAGS; no base exemption; notes
     when a vet failure also reproduces on base and labels test-compilation errors found by vet accurately), plus
     `GOOS=js GOARCH=wasm go build ./cmd/password-wasm` when password-wasm/passwordpake changes, Windows vet
     (`GOOS=windows GOARCH=amd64 go vet`) over changed package groups and direct importers (matching CI's `_vet_group`;
     importers come from both the host's and a `GOOS=windows` `go list`, so `_windows.go`-only importers count),
     and cross-GOOS `go vet` for changed platform-specific files (`_windows.go`/`_darwin.go`/`_linux.go` or
     `//go:build` expressions such as `!linux` excluding the host OS). The base note on a vet failure requires base to
     report every merged diagnostic (file and message), not just a non-zero exit.
  2. Fail-closed `go list -test ./...` (resolving TestImports/XTestImports).
  3. Full-module test compilation (`go test -vet=off -run=^$ -exec=... ./...`), catching compile breaks in
     transitive importers, go.mod-only changes, and heavy packages.
  4. `go test -count=1` for directly changed light packages plus bounded direct reverse importers. Heavy partitioned
     packages (scripts/test/go_partitions.py) are compiled and test-compiled only under the merge lock; their full
     partitioned suites run in pr_watch's base-attributed verification stage.
  5. Base-failure attribution for light packages: the light packages' `go test` run and the base runs it is compared
     with are `go test -json`, so failures are attributed by package and test from go's own events, never from text a
     test prints. Build/setup/vet failures, unattributed failed packages (no failed test) and crashes (a test that
     never finished, a panic outside any test) always refuse immediately with a clear diagnostic; named Go test
     failures (including full subtest names, and a panic inside a test as that test's output) are checked against a
     lazy detached base worktree (2/2 consecutive failures required to confirm and cache with normalized failure
     signatures, the union of base-failing subtests, and per-line failure output counts; cache hits still confirm once
     on base). Merged-only failures, new failing subtests inside a base-red top-level test, and failure lines a
     base-red test prints more often than on base are rechecked once in the same context as the first run: the full
     package with no `-skip`, as `go test -json`. A test counts as a one-off flake only on positive evidence (its own
     `pass` event); failing again, being skipped or not running, any other test failing, a test that never finishes,
     or a nameless package failure refuses, with the recheck log cited. Every failed package then requires a recheck
     exiting 0 or (always when base-owned tests exist) a clean full-package `-skip '^(base_owned)$'` run exiting 0.
     Every `go test` run gets a fresh, empty TMPDIR, GOTMPDIR and HOME.
- Touched web files (`web/`, non-Markdown): verifies local `file:` tarball integrity against `package-lock.json`,
  restores `web/node_modules` from a read-only, manifest-verified cache keyed by `package-lock.json`,
  dependency-relevant `package.json` fields and install-lifecycle scripts, `web/.npmrc`, and `file:` tarball content
  hashes (or runs `npm ci --prefer-offline --no-audit --no-fund`; a failing dependency install script refuses only when
  the PR changed those install inputs, otherwise it is an infrastructure failure), runs all `prebuild` steps except
  `check:privacy`,
  runs `npm run typecheck`, runs all remaining `scripts.build` steps (omitting only the duplicate leading
  `typecheck.mjs`), and runs any `postbuild` steps.

Note on `PERSONA_MERGE_VERIFY_TMPDIR`: on POSIX systems, keep the resolved path short (at most 40 bytes, e.g.
`/home/<user>/mv`) so Go tests creating unix domain sockets under `TMPDIR` stay within the 108-byte `sun_path` limit;
a warning is printed to stderr when the resolved path exceeds 40 bytes.

Full failure logs are persisted under `<git-common-dir>/persona-merge-verify/logs/`. Temporary worktrees, sandbox
homes, and `GOTMPDIR` are always removed on exit; SIGTERM immediately SIGKILLs active child process groups so
cleanup finishes well inside pr_watch's stop grace window.

Exit codes: 0 passed (or nothing touched needed verification), 1 code/build/vet/test/typecheck/conflict/lockfile
refusal, 2 timeout, infrastructure error, or unexpected Python runtime exception.
"""
import argparse
import base64
from collections import Counter
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import platform
import re
import shlex
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import time
import traceback
from urllib.parse import parse_qsl, urlencode, urlsplit, urlunsplit

sys.path.insert(0, str(Path(__file__).resolve().parent))
import go_failure_compare as gfc  # noqa: E402

WINDOWS = os.name == "nt"

SKIP_ENV = "PERSONA_MERGE_SKIP_VERIFY"
BUILD_TIMEOUT_ENV = "PERSONA_MERGE_VERIFY_BUILD_TIMEOUT"
TEST_TIMEOUT_ENV = "PERSONA_MERGE_VERIFY_TEST_TIMEOUT"
WEB_TIMEOUT_ENV = "PERSONA_MERGE_VERIFY_WEB_TIMEOUT"
TOTAL_TIMEOUT_ENV = "PERSONA_MERGE_VERIFY_TIMEOUT"
MAX_IMPORTERS_ENV = "PERSONA_MERGE_VERIFY_MAX_IMPORTERS"
MAX_TOTAL_IMPORTERS_ENV = "PERSONA_MERGE_VERIFY_MAX_TOTAL_IMPORTERS"
GOCACHE_ENV = "PERSONA_MERGE_VERIFY_GOCACHE"
WEB_CACHE_ENV = "PERSONA_MERGE_VERIFY_WEB_CACHE"
EPHEMERAL_CACHE_ENV = "PERSONA_MERGE_VERIFY_EPHEMERAL_CACHE"
GOFLAGS_ENV = "PERSONA_MERGE_VERIFY_GOFLAGS"
GOTOOLCHAIN_ENV = "PERSONA_MERGE_VERIFY_GOTOOLCHAIN"
CI_HOST_ENV = "PERSONA_CI_HOST"
CI_HOST_MARKER_ENV = "PERSONA_CI_HOST_MARKER"
CI_SLOT_ENV = "PERSONA_CI_SLOT"
ALLOW_CI_HOST_ENV = "PERSONA_MERGE_VERIFY_ALLOW_CI_HOST"
DEFAULT_CI_HOST_MARKER = "/etc/persona-ci-host"
DATABASE_FILE_ENV = "PERSONA_MERGE_VERIFY_DATABASE_FILE"
TMPDIR_ENV = "PERSONA_MERGE_VERIFY_TMPDIR"

DEFAULT_BUILD_TIMEOUT = 180
DEFAULT_TEST_TIMEOUT = 180
DEFAULT_WEB_TIMEOUT = 240
DEFAULT_TOTAL_TIMEOUT = 600
DEFAULT_GIT_TIMEOUT = 120
DEFAULT_LIST_TIMEOUT = 90
DEFAULT_BASE_COMPARE_TIMEOUT = 90
CLEANUP_RESERVE_SECONDS = 30
DEFAULT_MAX_REVERSE_IMPORTERS = 15
DEFAULT_MAX_TOTAL_IMPORTERS = 25
MAX_GO_PARALLEL = 2
MAX_BASE_COMPARE_TESTS = 20
MAX_BASE_COMPARE_PACKAGES = 3
MAX_WEB_CACHE_ENTRIES = 2
MAX_FAILURE_LOGS = 30
TMPDIR_MAX_RECOMMENDED_BYTES = 40

GROUP_TERM_GRACE_SECONDS = 5.0
GROUP_POLL_INTERVAL = 0.1
GROUP_KILL_CONFIRM_SECONDS = 5.0

DEFAULT_HEAVY_PACKAGES = frozenset({
    "./internal/node",
    "./internal/assistant",
    "./internal/hub",
    "./internal/devices",
    "./internal/extmgr",
    "./internal/modules/voice",
    "./internal/db",
})

IGNORED_GO_WALK_DIRS = frozenset({".git", "node_modules", "testdata", "vendor"})
IGNORED_GO_PATH_PARTS = frozenset({"testdata", "vendor", "node_modules"})

# Strict non-secret allowlist passed into PR-controlled builds and tests (after server_test_env.clean_environment).
ALLOWLIST_COMMON_ENV = (
    "LANG", "LC_ALL", "LC_CTYPE", "TZ", "TERM",
    "GOPROXY", "GOSUMDB", "NODE_ENV", "NPM_CONFIG_REGISTRY", "npm_config_registry",
)
ALLOWLIST_WINDOWS_ENV = (
    "SYSTEMROOT", "SystemRoot", "COMSPEC", "ComSpec", "WINDIR", "PATHEXT",
    "OS", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE",
)
ALLOWLIST_PROXY_ENV = (
    "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY",
    "http_proxy", "https_proxy", "all_proxy", "no_proxy",
)
DATABASE_QUERY_KEYS = frozenset({
    "sslmode", "sslrootcert", "sslcert", "sslkey", "sslpassword", "sslsni", "sslnegotiation",
    "connect_timeout", "target_session_attrs", "application_name",
})
DATABASE_QUERY_DEFAULTS = {"passfile": "", "sslcert": "", "sslkey": "", "sslrootcert": ""}

GO_BUILD_PKG_RE = re.compile(r"^#\s+(\S+)")
GO_VET_TEST_COMPILE_RE = re.compile(r"^# \[[^\]]+\]\s*$|^# \S+ \[\S+\.test\]\s*$", re.M)
GO_VET_TEST_FILE_ERR_RE = re.compile(r"^(?:vet:\s+)?\S+_test\.go:\d+:", re.M)
GO_FAIL_TEST_RE = re.compile(r"^\s*--- FAIL:\s+(\S+)")
GO_FAIL_PKG_RE = re.compile(r"^FAIL\t(\S+)")
TS_ERROR_FILE_RE = re.compile(r"^([^\s:(][^:(]*\.(?:[cm]?[jt]sx?|json))\(\d+,\d+\):\s+error TS\d+:")
REPLACE_BLOCK_OPEN_RE = re.compile(r"^replace\s*\($")
REPLACE_LINE_RE = re.compile(r"^\s*(?:replace\s+)?(\S+)\s+(?:\S+\s+)?=>\s+(\S+)\s*$")
GO_BUILD_CONSTRAINT_RE = re.compile(r"^//go:build\s+(.+)$")
# npm ci failures caused by the PR's package.json / package-lock.json content: always a code refusal.
NPM_LOCK_ERROR_RE = re.compile(
    r"(?:EUSAGE|EINTEGRITY|"
    r"can only install packages when your package\.json and package-lock\.json are in sync|"
    r"Invalid:\s+lock file|JSONParseError|EJSONPARSE|Missing:.*from lock file)",
    re.I,
)
# A dependency install script failed. It is the PR's fault only when the PR changed what npm ci installs or runs
# (package.json, package-lock.json, web/.npmrc, or a vendored `file:` dependency); otherwise it is treated as an
# infrastructure failure (network, registry, host toolchain) and retried instead of blocking the PR (nit-b).
NPM_LIFECYCLE_ERROR_RE = re.compile(r"(?:ELIFECYCLE|npm (?:error|ERR!) command failed)", re.I)
WEB_INSTALL_INPUT_FILES = frozenset({"web/package.json", "web/package-lock.json", "web/.npmrc"})

# Active child processes tracked so SIGTERM immediately SIGKILLs them without waiting 5s.
_ACTIVE_PROCS = set()
_OWNER_META_STATE = {"path": None, "root": None, "pid": None}
_SERVER_TEST_ENV_CACHE = None


def _pid_is_alive(pid):
    """True when pid refers to an existing live process."""
    if not isinstance(pid, int) or pid <= 0:
        return False
    if pid == os.getpid():
        return True
    try:
        os.kill(pid, 0)
        return True
    except ProcessLookupError:
        return False
    except PermissionError:
        return True
    except OSError:
        return False


def _write_owner_meta():
    """Atomically persist current owner PID and active child process group IDs into .owner.json."""
    path = _OWNER_META_STATE.get("path")
    if path is None:
        return
    pgids = []
    if not WINDOWS:
        for proc in list(_ACTIVE_PROCS):
            if proc.poll() is None and isinstance(proc.pid, int) and proc.pid > 1:
                pgids.append(proc.pid)
    target = Path(path)
    payload = {
        "root": _OWNER_META_STATE.get("root"),
        "pid": _OWNER_META_STATE.get("pid"),
        "temp_dir": str(target.parent.resolve()),
        "child_pgids": sorted(set(pgids)),
    }
    tmp = target.parent / f".owner.{os.getpid()}.tmp"
    try:
        if not target.parent.is_dir():
            return
        tmp.write_text(json.dumps(payload) + "\n", encoding="utf-8")
        tmp.replace(target)
    except OSError:
        try:
            tmp.unlink(missing_ok=True)
        except OSError:
            pass


def _read_owner_meta(parent_dir):
    marker = Path(parent_dir) / ".owner.json"
    if not marker.is_file():
        return None
    try:
        data = json.loads(marker.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return None
    return data if isinstance(data, dict) else None


def _pgid_belongs_to_dir(pgid, owner_dir):
    """Verify at least one live member of process group `pgid` belongs to `owner_dir` (cwd, environ, or cmdline).

    Prevents killing an unrelated process group if the OS reused `pgid` after a dead merge_verify owner (K4).
    """
    if WINDOWS or not owner_dir:
        return False
    try:
        owner_str = str(Path(owner_dir).resolve())
    except OSError:
        owner_str = str(owner_dir)
    if not owner_str:
        return False
    owner_bytes = owner_str.encode("utf-8", errors="surrogateescape")
    proc_root = Path("/proc")
    if proc_root.is_dir():
        try:
            entries = list(proc_root.iterdir())
        except OSError:
            return False
        for entry in entries:
            if not entry.name.isdigit():
                continue
            try:
                stat_text = (entry / "stat").read_text(encoding="utf-8", errors="replace")
                rparen = stat_text.rfind(")")
                if rparen == -1:
                    continue
                fields = stat_text[rparen + 1:].split()
                if len(fields) < 3 or int(fields[2]) != pgid:
                    continue
            except (OSError, ValueError):
                continue
            try:
                cwd = os.readlink(entry / "cwd")
                if cwd == owner_str or cwd.startswith(owner_str + "/") or cwd.startswith(owner_str + " (deleted)"):
                    return True
            except OSError:
                pass
            for attr in ("environ", "cmdline"):
                try:
                    if owner_bytes in (entry / attr).read_bytes():
                        return True
                except OSError:
                    pass
        return False
    # Non-Linux POSIX fallback (e.g., macOS): inspect processes in `pgid` via ps.
    try:
        res = subprocess.run(
            ["ps", "-eww", "-o", "pgid=,command="],
            capture_output=True, encoding="utf-8", errors="replace", timeout=5, check=False,
        )
    except (OSError, subprocess.TimeoutExpired):
        return False
    if res.returncode != 0:
        return False
    pgid_str = str(pgid)
    for line in res.stdout.splitlines():
        parts = line.strip().split(None, 1)
        if len(parts) == 2 and parts[0] == pgid_str and owner_str in parts[1]:
            return True
    return False


def _kill_stale_child_pgids(meta, owner_dir=None):
    """Kill any orphan child process groups recorded by a dead merge_verify owner after verifying ownership (S-8/K4)."""
    if WINDOWS or not isinstance(meta, dict):
        return
    pgids = meta.get("child_pgids")
    if not isinstance(pgids, list):
        return
    resolved_dir = owner_dir or meta.get("temp_dir")
    my_pgid = os.getpgrp()
    my_pid = os.getpid()
    for pgid in pgids:
        if not isinstance(pgid, int) or pgid <= 1 or pgid == my_pgid or pgid == my_pid:
            continue
        if not _pgid_belongs_to_dir(pgid, resolved_dir):
            continue
        _kill_process_group(pgid, signal.SIGKILL)


class VerifyError(Exception):
    """Infrastructure failure or timeout (exit 2)."""


class Refusal(Exception):
    """Actionable build, test, typecheck or merge-conflict refusal (exit 1)."""


def _load_server_test_env():
    """Load scripts/test/server_test_env.py dynamically so merge_verify reuses its exact isolation helpers."""
    global _SERVER_TEST_ENV_CACHE
    if _SERVER_TEST_ENV_CACHE is not None:
        return _SERVER_TEST_ENV_CACHE
    path = Path(__file__).resolve().parents[1] / "test/server_test_env.py"
    if not path.is_file():
        return None
    spec = importlib.util.spec_from_file_location("persona_merge_verify_server_test_env", path)
    if spec is None or spec.loader is None:
        return None
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    _SERVER_TEST_ENV_CACHE = mod
    return mod


def env_positive_float(name, default):
    raw = os.environ.get(name)
    if raw is None or not raw.strip():
        return float(default)
    try:
        value = float(raw.strip())
    except ValueError:
        raise VerifyError(f"{name} must be a positive number of seconds, got {raw!r}") from None
    if value <= 0:
        raise VerifyError(f"{name} must be a positive number of seconds, got {raw!r}")
    return value


def env_nonneg_int(name, default):
    raw = os.environ.get(name)
    if raw is None or not raw.strip():
        return int(default)
    try:
        value = int(raw.strip())
    except ValueError:
        raise VerifyError(f"{name} must be a non-negative integer, got {raw!r}") from None
    if value < 0:
        raise VerifyError(f"{name} must be a non-negative integer, got {raw!r}")
    return value


def resolve_command(command, env=None):
    if not WINDOWS or not command:
        return command
    search_path = env.get("PATH") if env else None
    found = shutil.which(command[0], path=search_path)
    return [found, *command[1:]] if found else command


def _kill_process_group(pgid, sig):
    try:
        os.killpg(pgid, sig)
    except (ProcessLookupError, PermissionError):
        # Nothing left to signal; macOS raises EPERM when every group member is already a zombie.
        pass


def _group_has_members(pgid):
    try:
        os.killpg(pgid, 0)
    except ProcessLookupError:
        return False
    except PermissionError:
        return True
    return True


def _close_pipes(process):
    for stream in (process.stdin, process.stdout, process.stderr):
        if stream is not None:
            try:
                stream.close()
            except OSError:
                pass


def terminate_process_group(process, grace=GROUP_TERM_GRACE_SECONDS, immediate_kill=False):
    """Terminate a child process and EVERY descendant in its process group, even if the direct child exits first."""
    try:
        if WINDOWS:
            subprocess.run(["taskkill", "/T", "/F", "/PID", str(process.pid)],
                           capture_output=True, encoding="utf-8", errors="replace", check=False)
            try:
                process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                try:
                    process.kill()
                    process.wait(timeout=5)
                except (OSError, subprocess.TimeoutExpired):
                    pass
            return

        pgid = process.pid
        if not immediate_kill and grace > 0:
            _kill_process_group(pgid, signal.SIGTERM)
            deadline = time.monotonic() + grace
            while time.monotonic() < deadline:
                if process.poll() is None:
                    try:
                        process.wait(timeout=GROUP_POLL_INTERVAL)
                    except subprocess.TimeoutExpired:
                        pass
                if not _group_has_members(pgid):
                    break
                time.sleep(GROUP_POLL_INTERVAL)

        if immediate_kill or _group_has_members(pgid) or process.poll() is None:
            _kill_process_group(pgid, signal.SIGKILL)
            confirm_deadline = time.monotonic() + GROUP_KILL_CONFIRM_SECONDS
            while time.monotonic() < confirm_deadline:
                if process.poll() is None:
                    try:
                        process.wait(timeout=GROUP_POLL_INTERVAL)
                    except subprocess.TimeoutExpired:
                        pass
                if not _group_has_members(pgid):
                    break
                time.sleep(GROUP_POLL_INTERVAL)
        if process.poll() is None:
            try:
                process.wait(timeout=2)
            except subprocess.TimeoutExpired:
                pass
    finally:
        _close_pipes(process)


def run_bounded(command, cwd, timeout, env=None, label="", merge_stderr=True):
    """Run command in its own process group with a strict timeout; return (returncode, stdout, stderr)."""
    if timeout <= 0:
        raise VerifyError(
            f"merge verify: {label or command[0]} timed out (total budget exhausted); merge refused "
            f"(adjust {TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1 for an emergency bypass)"
        )
    popen_kwargs = {
        "cwd": str(cwd),
        "env": env,
        "stdin": subprocess.DEVNULL,
        "stdout": subprocess.PIPE,
        "stderr": subprocess.STDOUT if merge_stderr else subprocess.PIPE,
        "encoding": "utf-8",
        "errors": "replace",
    }
    if WINDOWS:
        popen_kwargs["creationflags"] = getattr(subprocess, "CREATE_NEW_PROCESS_GROUP", 0)
    else:
        popen_kwargs["start_new_session"] = True
    try:
        process = subprocess.Popen(resolve_command(command, env=env), **popen_kwargs)
    except OSError as error:
        raise VerifyError(f"merge verify: could not run {label or command[0]}: {error}") from None
    _ACTIVE_PROCS.add(process)
    _write_owner_meta()
    try:
        stdout, stderr = process.communicate(timeout=timeout)
    except subprocess.TimeoutExpired:
        terminate_process_group(process)
        raise TimeoutError(label or command[0]) from None
    except BaseException:
        terminate_process_group(process, immediate_kill=True)
        raise
    finally:
        _ACTIVE_PROCS.discard(process)
        _write_owner_meta()
    return process.returncode, stdout or "", stderr or ""


def _git_subcommand(args):
    """Return the actual git subcommand name, skipping leading `-c key=val` or `-C dir` pairs."""
    idx = 0
    while idx < len(args):
        tok = args[idx]
        if tok in ("-c", "-C", "--git-dir", "--work-tree"):
            idx += 2
            continue
        if tok.startswith("-"):
            idx += 1
            continue
        return tok
    return " ".join(args[:3])


def git(cwd, *args, timeout=DEFAULT_GIT_TIMEOUT, check=True):
    subcmd = _git_subcommand(args)
    try:
        code, stdout, stderr = run_bounded(
            ["git", "-C", str(cwd), *args],
            cwd=cwd,
            timeout=timeout,
            label=f"git {subcmd}",
            merge_stderr=False,
        )
    except TimeoutError:
        raise VerifyError(f"merge verify: git {subcmd} timed out after {timeout:.0f}s") from None
    result = subprocess.CompletedProcess(["git", "-C", str(cwd), *args], code, stdout, stderr)
    if check and code != 0:
        detail = (stderr or stdout).strip()
        raise VerifyError(f"merge verify: git {subcmd} failed: {detail}")
    return result


def changed_paths(root, base, head, timeout=DEFAULT_GIT_TIMEOUT):
    """Files touched by head since its merge base with base, listing both sides of renames."""
    result = git(root, "diff", "--name-only", "--no-renames", "-z", f"{base}...{head}", timeout=timeout)
    return [p for p in result.stdout.split("\0") if p]


def is_web_path(path):
    return path.startswith("web/") and not path.endswith(".md")


def _has_ignored_go_part(rel_path):
    parts = Path(rel_path).parts
    return any(part in IGNORED_GO_PATH_PARTS or (part.startswith((".", "_")) and part not in (".", ".."))
               for part in parts[:-1])


def discover_repo_manifests(root, revs, timeout=DEFAULT_GIT_TIMEOUT):
    """Return (all_go_mod_dirs, base_go_mod_dirs, has_web_pkg) across revs without checking out a worktree."""
    all_go_mod_dirs = set()
    base_go_mod_dirs = set()
    has_web_pkg = False
    for idx, rev in enumerate(revs):
        result = git(root, "ls-tree", "-r", "--name-only", "-z", rev, timeout=timeout)
        for path in result.stdout.split("\0"):
            if not path:
                continue
            if path == "web/package.json":
                has_web_pkg = True
            elif path == "go.mod":
                all_go_mod_dirs.add(".")
                if idx == 0:
                    base_go_mod_dirs.add(".")
            elif path.endswith("/go.mod") and not _has_ignored_go_part(path):
                mod_dir = path[:-len("/go.mod")]
                all_go_mod_dirs.add(mod_dir)
                if idx == 0:
                    base_go_mod_dirs.add(mod_dir)
    return all_go_mod_dirs, base_go_mod_dirs, has_web_pkg


def is_go_candidate(path, go_mod_dirs):
    """True when a changed path belongs to any Go module (including //go:embed assets) or Go build files."""
    if path.endswith(".md"):
        return False
    name = path.rsplit("/", 1)[-1]
    if name in ("go.mod", "go.sum", "go.work", "go.work.sum") or path.endswith((".go", ".s", ".c", ".h")):
        return True
    for mod_dir in go_mod_dirs:
        if mod_dir == ".":
            return True
        if path.startswith(mod_dir + "/"):
            return True
    return False


def _long_path(path):
    text = str(Path(path).resolve())
    if WINDOWS and len(text) > 200 and not text.startswith("\\\\?\\"):
        return "\\\\?\\" + text
    return text


def _handle_remove_readonly(func, path, exc_info):
    try:
        parent = os.path.dirname(path)
        if parent and os.path.exists(parent):
            try:
                os.chmod(parent, os.stat(parent).st_mode | stat.S_IWRITE)
            except OSError:
                pass
        os.chmod(path, stat.S_IWRITE | stat.S_IREAD)
        func(path)
    except OSError:
        pass


def rmtree_force(path):
    target = Path(path)
    if not target.exists():
        return
    resolved = _long_path(target)
    try:
        if sys.version_info >= (3, 12):
            shutil.rmtree(resolved, onexc=_handle_remove_readonly)
        else:
            shutil.rmtree(resolved, onerror=_handle_remove_readonly)
    except OSError as error:
        print(f"merge verify: warning: could not fully remove {target}: {error}", file=sys.stderr)
    if target.exists():
        print(f"merge verify: warning: temporary directory remained after cleanup: {target}", file=sys.stderr)


def cleanup_worktrees_and_temp(root, trees, temp_dir):
    """Remove temporary detached worktrees and temp directory, guarded against duplicate SIGTERM."""
    prev_sigterm = None
    if not WINDOWS:
        try:
            prev_sigterm = signal.getsignal(signal.SIGTERM)
            signal.signal(signal.SIGTERM, signal.SIG_IGN)
        except (ValueError, OSError):
            prev_sigterm = None
    try:
        for tree in trees:
            if tree is None:
                continue
            try:
                git(root, "worktree", "remove", "--force", str(tree), check=False, timeout=20)
            except VerifyError:
                pass
            if Path(tree).exists():
                rmtree_force(tree)
        try:
            git(root, "worktree", "prune", check=False, timeout=15)
        except VerifyError:
            pass
        if temp_dir is not None and Path(temp_dir).exists():
            rmtree_force(temp_dir)
    finally:
        if prev_sigterm is not None:
            try:
                signal.signal(signal.SIGTERM, prev_sigterm)
            except (ValueError, OSError):
                pass


def sweep_stale_worktrees(root, temp_parent, timeout=30):
    """Under persona-pr-merge.lock, sweep stale merge-verify-* worktrees whose owner PID is dead.

    Skips any worktree whose `.owner.json` records a still-live PID (S-7) and kills any orphan child
    process groups recorded by a dead owner before removing its worktree/temp dir (S-8).
    """
    try:
        listed = git(root, "worktree", "list", "--porcelain", check=False, timeout=timeout)
    except VerifyError:
        return
    if listed.returncode != 0:
        return
    stale_parents = set()
    for line in listed.stdout.splitlines():
        if not line.startswith("worktree "):
            continue
        wt_path = Path(line[len("worktree "):].strip())
        # Worktrees created by merge_verify live at <merge-verify-XXXXXX>/(tree|base-tree).
        if wt_path.name in ("tree", "base-tree") and wt_path.parent.name.startswith("merge-verify-"):
            meta = _read_owner_meta(wt_path.parent)
            if meta is not None:
                owner_pid = meta.get("pid")
                if isinstance(owner_pid, int) and owner_pid != os.getpid() and _pid_is_alive(owner_pid):
                    continue
                _kill_stale_child_pgids(meta, owner_dir=wt_path.parent)
            try:
                git(root, "worktree", "remove", "--force", str(wt_path), check=False, timeout=15)
            except VerifyError:
                pass
            if wt_path.exists():
                rmtree_force(wt_path)
            stale_parents.add(wt_path.parent)
    for parent in sorted(stale_parents):
        if parent.exists():
            rmtree_force(parent)
    try:
        git(root, "worktree", "prune", check=False, timeout=15)
    except VerifyError:
        pass
    # Also remove orphaned merge-verify-* temp dirs in temp_parent belonging to this repo whose owner PID is dead.
    if temp_parent and Path(temp_parent).is_dir():
        resolved_root = str(Path(root).resolve())
        try:
            entries = list(Path(temp_parent).glob("merge-verify-*"))
        except OSError:
            entries = []
        for entry in entries:
            meta = _read_owner_meta(entry)
            if meta is None or meta.get("root") != resolved_root:
                continue
            owner_pid = meta.get("pid")
            if isinstance(owner_pid, int) and owner_pid != os.getpid() and _pid_is_alive(owner_pid):
                continue
            _kill_stale_child_pgids(meta, owner_dir=entry)
            rmtree_force(entry)


def git_common_dir(root):
    raw = git(root, "rev-parse", "--git-common-dir").stdout.strip()
    path = Path(raw)
    return path.resolve() if path.is_absolute() else (Path(root) / path).resolve()


def state_root_dir(root):
    path = git_common_dir(root) / "persona-merge-verify"
    path.mkdir(parents=True, exist_ok=True)
    return path


def save_failure_log(root, head_sha, step_slug, output):
    """Persist full failure output outside the temporary worktree and return its path."""
    logs_dir = state_root_dir(root) / "logs"
    logs_dir.mkdir(parents=True, exist_ok=True)
    safe_slug = re.sub(r"[^A-Za-z0-9._-]+", "-", step_slug).strip("-") or "failure"
    target = logs_dir / f"{head_sha[:12]}-{safe_slug}-{os.getpid()}.log"
    try:
        target.write_text(output, encoding="utf-8", errors="replace")
    except OSError:
        return None
    # Prune oldest logs beyond MAX_FAILURE_LOGS.
    try:
        files = sorted((p for p in logs_dir.glob("*.log") if p.is_file()),
                       key=lambda p: p.stat().st_mtime, reverse=True)
        for old in files[MAX_FAILURE_LOGS:]:
            old.unlink(missing_ok=True)
    except OSError:
        pass
    return target


def resolve_persistent_gocache(root, temp_dir, base_env):
    """Resolve the Go build cache directory."""
    explicit = (base_env.get(GOCACHE_ENV) or "").strip()
    if explicit:
        path = Path(explicit).expanduser().resolve()
        path.mkdir(parents=True, exist_ok=True)
        return path
    caller_cache = (base_env.get("GOCACHE") or "").strip()
    if caller_cache:
        path = Path(caller_cache).expanduser().resolve()
        path.mkdir(parents=True, exist_ok=True)
        return path
    if (base_env.get(EPHEMERAL_CACHE_ENV) or "").strip() == "1":
        path = Path(temp_dir) / "gocache"
        path.mkdir(parents=True, exist_ok=True)
        return path
    path = state_root_dir(root) / "gocache"
    path.mkdir(parents=True, exist_ok=True)
    return path


def resolve_web_cache_root(root, base_env):
    if (base_env.get(EPHEMERAL_CACHE_ENV) or "").strip() == "1":
        return None
    explicit = (base_env.get(WEB_CACHE_ENV) or "").strip()
    if explicit:
        path = Path(explicit).expanduser().resolve()
        path.mkdir(parents=True, exist_ok=True)
        return path
    path = state_root_dir(root) / "web-nm"
    path.mkdir(parents=True, exist_ok=True)
    return path


def resolve_host_go_paths(base_env, timeout=30):
    """Resolve Go paths and the host GOFLAGS before isolating HOME."""
    values = {}
    for key in ("GOMODCACHE", "GOPATH", "GOROOT", "GOFLAGS"):
        val = (base_env.get(key) or "").strip()
        if val:
            values[key] = val
    if all(key in values for key in ("GOMODCACHE", "GOPATH", "GOFLAGS")):
        return values
    if shutil.which("go", path=base_env.get("PATH")) is None:
        return values
    lookup_env = {k: v for k, v in base_env.items() if k != "GOWORK"}
    lookup_env["GOWORK"] = "off"
    try:
        code, stdout, _ = run_bounded(
            ["go", "env", "-json", "GOMODCACHE", "GOPATH", "GOROOT", "GOFLAGS"],
            cwd=Path.cwd(),
            timeout=timeout,
            env=lookup_env,
            label="go env",
            merge_stderr=False,
        )
    except (VerifyError, TimeoutError):
        return values
    if code == 0 and stdout.strip():
        try:
            parsed = json.loads(stdout)
        except ValueError:
            parsed = {}
        if isinstance(parsed, dict):
            for key in ("GOMODCACHE", "GOPATH", "GOROOT", "GOFLAGS"):
                if key not in values and isinstance(parsed.get(key), str) and parsed[key].strip():
                    values[key] = parsed[key].strip()
    return values


def resolve_host_npm_cache(root, base_env):
    """Find an existing npm cache directory so isolated `npm ci --prefer-offline` works without real HOME."""
    for key in ("npm_config_cache", "NPM_CONFIG_CACHE"):
        val = (base_env.get(key) or "").strip()
        if val:
            return val
    orig_home = base_env.get("HOME") or base_env.get("USERPROFILE") or ""
    if orig_home:
        candidate = Path(orig_home) / ".npm"
        if candidate.is_dir():
            return str(candidate)
    if (base_env.get(EPHEMERAL_CACHE_ENV) or "").strip() != "1":
        cache_dir = state_root_dir(root) / "npm-cache"
        cache_dir.mkdir(parents=True, exist_ok=True)
        return str(cache_dir)
    return None


def _goflags_tokens(goflags):
    """Split GOFLAGS like Go's quoted.Split; malformed quotes fall back to whitespace."""
    try:
        return shlex.split(goflags or "", posix=True)
    except ValueError:
        return (goflags or "").split()


def _go_parallel_value(token, next_token=None):
    match = re.fullmatch(r"-{1,2}p(?:=(.*))?", token)
    if not match:
        return None, False
    raw = match.group(1)
    separate = raw is None
    if separate:
        raw = next_token
    try:
        value = int(raw)
    except (TypeError, ValueError):
        return None, separate
    return (value if value > 0 else None), separate


def _go_parallel_values(*flag_sets):
    values = []
    for flags in flag_sets:
        tokens = _goflags_tokens(flags)
        for i, token in enumerate(tokens):
            value, _ = _go_parallel_value(token, tokens[i + 1] if i + 1 < len(tokens) else None)
            if value is not None:
                values.append(value)
    return values


def _with_go_parallel(goflags, limit):
    """Replace every -p form, including a separate value, with one bounded token."""
    tokens = _goflags_tokens(goflags)
    kept = []
    skip_next = False
    for i, token in enumerate(tokens):
        if skip_next:
            skip_next = False
            continue
        if re.fullmatch(r"-{1,2}p(?:=.*)?", token):
            if "=" not in token and i + 1 < len(tokens):
                skip_next = True
            continue
        kept.append(token)
    kept.append(f"-p={limit}")
    return shlex.join(kept)


def _controlled_goflags(base_env, host_goflags=""):
    """Use controlled GOFLAGS with -trimpath and a bounded package parallelism.

    The explicit merge-verify value, the process GOFLAGS and `go env GOFLAGS` may all carry -p. The smallest
    positive value wins and no source can raise it above MAX_GO_PARALLEL, so a host's low-memory limit is never
    silently discarded.
    """
    explicit = (base_env.get(GOFLAGS_ENV) or "").strip()
    raw = explicit if explicit else "-gcflags=all=-dwarf=false -ldflags=-w"
    limit = min([MAX_GO_PARALLEL] + _go_parallel_values(explicit, base_env.get("GOFLAGS"), host_goflags))
    raw = _with_go_parallel(raw, limit)
    ste = _load_server_test_env()
    if ste is not None and hasattr(ste, "with_trimpath"):
        return ste.with_trimpath(raw)
    tokens = raw.split()
    if not any(tok.lstrip("-").split("=", 1)[0] == "trimpath" for tok in tokens):
        return f"{raw} -trimpath"
    return raw


def _goflags_for_vet(goflags):
    """Strip -ldflags entries for `go vet` while preserving quoted values and -p."""
    tokens = _goflags_tokens(goflags)
    kept = []
    skip_next = False
    for token in tokens:
        if skip_next:
            skip_next = False
            continue
        key = token.lstrip("-").split("=", 1)[0]
        if key == "ldflags":
            if "=" not in token:
                skip_next = True
            continue
        kept.append(token)
    return shlex.join(kept)


def _truthy_env(value):
    return (value or "").strip().lower() in {"1", "true", "yes", "on"}


def controlled_ci_host_reason(base_env):
    """Return why this process is on a controlled CI host, or None outside one.

    A scheduled gate ticket already supplies its own resource admission and is allowed through. The marker is
    configurable and defaults to a generic system file; no machine-specific path belongs in this repository.
    """
    if (base_env.get(CI_SLOT_ENV) or "").strip() or (base_env.get("PERSONA_CI_TICKET") or "").strip():
        return None
    host = (base_env.get(CI_HOST_ENV) or "").strip()
    if host and host.lower() not in {"0", "false", "no", "off"}:
        return CI_HOST_ENV
    marker = (base_env.get(CI_HOST_MARKER_ENV) or DEFAULT_CI_HOST_MARKER).strip()
    if marker and os.path.isfile(marker):
        return CI_HOST_MARKER_ENV
    return None


def enforce_controlled_ci_host(base_env):
    """Refuse an unadmitted build/vet on a host that requires scheduled gate tickets."""
    if _truthy_env(base_env.get(ALLOW_CI_HOST_ENV)):
        return
    reason = controlled_ci_host_reason(base_env)
    if reason:
        raise VerifyError(
            "merge verify: refusing an uncontrolled Go/web build or typecheck on a controlled CI host "
            f"({reason}); submit the work through the scheduled gate queue so memory admission and package "
            "parallelism are enforced. For an attended recovery with the queue idle, set "
            f"{ALLOW_CI_HOST_ENV}=1 for this invocation only."
        )


def _load_test_database_url(base_env):
    """Optionally read an explicit test database JSON file (refusing any non-test database)."""
    path_str = (base_env.get(DATABASE_FILE_ENV) or "").strip()
    if not path_str:
        return None
    try:
        data = json.loads(Path(path_str).read_text(encoding="utf-8"))
    except (OSError, ValueError) as error:
        raise VerifyError(f"merge verify: could not read {DATABASE_FILE_ENV}: {error}") from None
    url = data.get("database_url", "") if isinstance(data, dict) else ""
    if not isinstance(url, str) or not url or any(ord(c) <= 32 or ord(c) == 127 for c in url):
        raise VerifyError(f"merge verify: {DATABASE_FILE_ENV} must contain a valid Postgres database_url")
    parsed = urlsplit(url)
    if parsed.scheme not in {"postgres", "postgresql"} or not parsed.netloc or parsed.fragment:
        raise VerifyError(f"merge verify: {DATABASE_FILE_ENV} database_url must be a Postgres URL")
    if not parsed.path.endswith("_test"):
        raise VerifyError(f"merge verify: {DATABASE_FILE_ENV} database_url must target a *_test database")
    if ";" in parsed.query or re.search(r"%(?![0-9A-Fa-f]{2})", parsed.query):
        raise VerifyError(f"merge verify: {DATABASE_FILE_ENV} has invalid database query")
    pairs = parse_qsl(parsed.query, keep_blank_values=True, strict_parsing=True, errors="strict") if parsed.query else []
    settings = {}
    for k, v in pairs:
        if k not in DATABASE_QUERY_KEYS or k in settings:
            raise VerifyError(f"merge verify: {DATABASE_FILE_ENV} has unsupported or repeated query option {k!r}")
        settings[k] = v
    for k, v in DATABASE_QUERY_DEFAULTS.items():
        settings.setdefault(k, v)
    return urlunsplit(parsed._replace(query=urlencode(settings)))


def build_sandbox_env(base_env, temp_dir, gocache_dir, go_paths, *, allow_proxy=False, npm_cache=None,
                      test_db_url=None):
    """Build an allowlisted environment with credential env vars stripped, matching server_test_env.py.

    Matches scripts/test/server_test_env.py:
    - Calls server_test_env.clean_environment(base_env) (removes RUNTIME_PREFIXES, PROFILE_VARIABLES including
      all XDG_*, PROXY_VARIABLES, and PERSONA_HOME PATH entries).
    - Leaves XDG_* UNSET (never re-populates XDG_DATA_HOME etc., matching server_test_env.py so tests like
      TestConfigureExtraPath behave identically to standard server tests).
    - Strips all non-allowlisted variables (GH_TOKEN, GITHUB_TOKEN, NPM_TOKEN, model/cloud API keys, etc.).
    """
    ste = _load_server_test_env()
    cleaned = ste.clean_environment(base_env) if ste is not None else dict(base_env)
    sandbox_home = Path(temp_dir) / "home"
    sandbox_tmp = Path(temp_dir) / "tmp"
    gotmp = sandbox_tmp / "gotmp"
    for d in (sandbox_home, sandbox_tmp, gotmp):
        d.mkdir(parents=True, exist_ok=True)

    env = {
        "PATH": cleaned.get("PATH", os.defpath),
        "HOME": str(sandbox_home),
        "TMPDIR": str(sandbox_tmp),
        "TMP": str(sandbox_tmp),
        "TEMP": str(sandbox_tmp),
        "GIT_TERMINAL_PROMPT": "0",
        "GH_PROMPT_DISABLED": "1",
        "CI": "1",
        "PYTHONUTF8": "1",
        "GOCACHE": str(gocache_dir),
        "GOTMPDIR": str(gotmp),
        "GOWORK": "off",
        "GOFLAGS": _controlled_goflags(base_env, go_paths.get("GOFLAGS", "")),
        "GOTOOLCHAIN": (base_env.get(GOTOOLCHAIN_ENV) or "local").strip() or "local",
    }
    if WINDOWS:
        env["USERPROFILE"] = str(sandbox_home)
        env["APPDATA"] = str(sandbox_home / "AppData/Roaming")
        env["LOCALAPPDATA"] = str(sandbox_home / "AppData/Local")
        for key in ALLOWLIST_WINDOWS_ENV:
            val = cleaned.get(key)
            if val:
                env[key] = val
    for key in ALLOWLIST_COMMON_ENV:
        val = cleaned.get(key)
        if val:
            env[key] = val
    if allow_proxy:
        for key in ALLOWLIST_PROXY_ENV:
            val = base_env.get(key)
            if val:
                env[key] = val
    for key in ("GOMODCACHE", "GOPATH", "GOROOT"):
        val = go_paths.get(key)
        if val:
            env[key] = val
    orig_home = base_env.get("HOME") or base_env.get("USERPROFILE") or ""
    for key, rel in (("RUSTUP_HOME", ".rustup"), ("CARGO_HOME", ".cargo")):
        val = (base_env.get(key) or "").strip()
        if val:
            env[key] = val
        elif orig_home and (Path(orig_home) / rel).is_dir():
            env[key] = str(Path(orig_home) / rel)
    if npm_cache:
        env["npm_config_cache"] = npm_cache
    if test_db_url:
        env["PERSONA_TEST_DATABASE_URL"] = test_db_url
    _turn_go_telemetry_off(sandbox_home, env)
    return env


def go_user_config_dir(home, env, platform=None):
    """os.UserConfigDir() as go sees it with this sandbox env (XDG_* is never set there): $HOME/.config, macOS
    $HOME/Library/Application Support, Windows %AppData%; None when it cannot be determined."""
    platform = platform or sys.platform
    if platform.startswith("win"):
        appdata = env.get("APPDATA")
        return Path(appdata) if appdata else None
    if platform == "darwin":
        return Path(home) / "Library" / "Application Support"
    return Path(home) / ".config"


def _turn_go_telemetry_off(home, env):
    """Write Go's telemetry mode "off" into a sandbox HOME before any go command uses it.

    In its default local mode every go command writes counters under os.UserConfigDir()/go/telemetry and starts a
    detached telemetry child that nothing waits for (its output goes to /dev/null, so it does not hold the gate's
    pipe). A child that runs late creates those directories again with os.MkdirAll after the gate removed its
    temporary directory, which leaves a merge-verify-* directory behind. With mode "off" go starts no child and
    writes no counters, so nothing outlives the go command.
    """
    config_dir = go_user_config_dir(home, env)
    if config_dir is None:
        return
    mode_file = config_dir / "go" / "telemetry" / "mode"
    mode_file.parent.mkdir(parents=True, exist_ok=True)
    mode_file.write_text("off\n", encoding="utf-8")


def fresh_test_env(env, temp_dir):
    """Copy of a sandbox env with a new, empty HOME and TMPDIR/GOTMPDIR for one `go test` run (P3-L1 / L1).

    Every test execution (the merged run, base comparisons, rechecks, and the `-skip` backstop) starts from clean
    directories like a fresh CI job, so files a test leaves in os.TempDir(), under t.TempDir() or in HOME during one
    run cannot make a later run pass. GOTMPDIR points at the same directory as TMPDIR because `testing.T.TempDir()`
    creates its directories under GOTMPDIR when it is set (the go command's build work directory lands there too).
    Directories are `<temp_dir>/t<N>` and `<temp_dir>/h<N>` (short, for the unix-socket path limit) and are removed
    with the rest of the temporary directory.
    """
    temp_dir = Path(temp_dir)
    index = 1
    while True:
        tmp = temp_dir / f"t{index}"
        try:
            tmp.mkdir()
            break
        except FileExistsError:
            index += 1
    home = temp_dir / f"h{index}"
    home.mkdir(exist_ok=True)
    fresh = dict(env, HOME=str(home), TMPDIR=str(tmp), TMP=str(tmp), TEMP=str(tmp), GOTMPDIR=str(tmp))
    if WINDOWS:
        fresh["USERPROFILE"] = str(home)
        fresh["APPDATA"] = str(home / "AppData/Roaming")
        fresh["LOCALAPPDATA"] = str(home / "AppData/Local")
    _turn_go_telemetry_off(home, fresh)
    return fresh


def discover_worktree_go_modules(tree):
    """Find every non-testdata/vendor go.mod directory (relative POSIX path, '.' for root) in tree."""
    modules = []
    tree_root = Path(tree)
    for dirpath, dirnames, filenames in os.walk(tree_root):
        dirnames[:] = sorted(
            d for d in dirnames
            if d not in IGNORED_GO_WALK_DIRS and not d.startswith((".", "_"))
        )
        if "go.mod" in filenames:
            rel = Path(dirpath).relative_to(tree_root).as_posix()
            modules.append("." if rel in ("", ".") else rel)
    return sorted(modules)


def find_enclosing_go_mod(rel_path, known_modules):
    """Nearest ancestor directory (in known_modules) containing rel_path, or None."""
    current = Path(rel_path).parent
    while True:
        rel = current.as_posix()
        key = "." if rel in ("", ".") else rel
        if key in known_modules:
            return key
        if current == current.parent:
            return None
        current = current.parent


def find_owning_go_pkg_dir(tree, mod_dir, rel_path):
    """Find the owning Go package dir inside mod_dir for rel_path.

    For files inside `testdata`/hidden/`_` directories (e.g. `pkg/parser/testdata/sub/fixture.go`) or non-`.go`
    embedded assets, walks upward to the owning package directory.
    For deleted `.go` files whose own package directory no longer exists in `tree`, returns None instead of
    climbing into an unrelated parent package (e.g. deleting `internal/node/subpkg/` does not treat
    `internal/node` as directly modified; `go build` + `go list -test` still catch broken imports).
    """
    mod_root = Path(tree) if mod_dir == "." else Path(tree) / mod_dir
    start = (Path(tree) / rel_path).parent
    try:
        start_rel_parts = start.relative_to(mod_root).parts
    except ValueError:
        return None

    in_ignored = any(part in IGNORED_GO_PATH_PARTS or part.startswith((".", "_")) for part in start_rel_parts)
    if rel_path.endswith(".go") and not in_ignored:
        if start.is_dir() and any(f.suffix == ".go" and f.is_file() for f in start.iterdir()):
            rel = start.relative_to(mod_root).as_posix()
            return "." if rel in ("", ".") else "./" + rel
        return None

    current = start
    while True:
        rel_parts = current.relative_to(mod_root).parts
        ignored = any(part in IGNORED_GO_PATH_PARTS or part.startswith((".", "_")) for part in rel_parts)
        if not ignored and current.is_dir() and any(f.suffix == ".go" and f.is_file() for f in current.iterdir()):
            rel = current.relative_to(mod_root).as_posix()
            return "." if rel in ("", ".") else "./" + rel
        if current == mod_root or current == current.parent:
            return None
        current = current.parent


def parse_local_replaces(go_mod_path):
    """Return {module_path: resolved_target_path} for local filesystem `replace` directives in go.mod."""
    replaces = {}
    if not go_mod_path.is_file():
        return replaces
    mod_dir = go_mod_path.parent
    in_block = False
    for raw_line in go_mod_path.read_text(encoding="utf-8", errors="replace").splitlines():
        line = raw_line.split("//", 1)[0].strip()
        if not line:
            continue
        if REPLACE_BLOCK_OPEN_RE.match(line):
            in_block = True
            continue
        if in_block and line == ")":
            in_block = False
            continue
        if in_block or line.startswith("replace ") or line.startswith("replace\t"):
            match = REPLACE_LINE_RE.match(line)
            if not match:
                continue
            mod_path, target = match.group(1), match.group(2)
            if target.startswith((".", "/", "\\")):
                replaces[mod_path] = (mod_dir / target).resolve()
    return replaces


def build_module_replace_graph(tree, all_modules, deleted_old_modules=()):
    """Return (deps_of, dependents_of, broken_replace_modules) for local `replace` edges.

    Any module whose local `replace` target points to a missing directory or to a deleted/moved old module
    is added to `broken_replace_modules` so `go build ./...` catches stale replacements (A2).
    """
    tree_root = Path(tree)
    resolved_to_mod = {
        (tree_root if m == "." else tree_root / m).resolve(): m
        for m in all_modules
    }
    deleted_resolved = {
        (tree_root if m == "." else tree_root / m).resolve()
        for m in deleted_old_modules
    }
    deps_of = {m: set() for m in all_modules}
    dependents_of = {m: set() for m in all_modules}
    broken_replace_modules = set()
    for mod in all_modules:
        go_mod = (tree_root if mod == "." else tree_root / mod) / "go.mod"
        for target_path in parse_local_replaces(go_mod).values():
            target_mod = resolved_to_mod.get(target_path)
            if target_mod and target_mod != mod:
                deps_of[mod].add(target_mod)
                dependents_of[target_mod].add(mod)
            elif target_path in deleted_resolved or not target_path.exists():
                broken_replace_modules.add(mod)
    return deps_of, dependents_of, broken_replace_modules


def expand_and_order_modules(touched_modules, deps_of, dependents_of):
    """Include all modules that transitively replace any touched module, ordered dependencies-first."""
    expanded = set(touched_modules)
    queue = list(touched_modules)
    while queue:
        cur = queue.pop(0)
        for dep_mod in sorted(dependents_of.get(cur, ())):
            if dep_mod not in expanded:
                expanded.add(dep_mod)
                queue.append(dep_mod)

    in_degree = {m: len(deps_of.get(m, set()) & expanded) for m in expanded}
    ready = sorted(m for m, deg in in_degree.items() if deg == 0)
    ordered = []
    while ready:
        cur = ready.pop(0)
        ordered.append(cur)
        for dep_mod in sorted(dependents_of.get(cur, set()) & expanded):
            in_degree[dep_mod] -= 1
            if in_degree[dep_mod] == 0:
                ready.append(dep_mod)
                ready.sort()
    for m in sorted(expanded):
        if m not in ordered:
            ordered.append(m)
    return ordered


def heavy_packages_in(tree):
    """Read partitioned heavy package names if scripts/test/go_partitions.py exists, else default set."""
    partitions_file = Path(tree) / "scripts/test/go_partitions.py"
    if not partitions_file.is_file():
        return DEFAULT_HEAVY_PACKAGES
    text = partitions_file.read_text(encoding="utf-8", errors="replace")
    match = re.search(r"^PACKAGES\s*=\s*\{(?P<body>[^}]*)\}", text, re.M | re.S)
    if not match:
        return DEFAULT_HEAVY_PACKAGES
    found = set(re.findall(r'"(\./[^"]+)"', match.group("body")))
    return frozenset(found) if found else DEFAULT_HEAVY_PACKAGES


def _host_goos():
    sys_name = platform.system().lower()
    if sys_name.startswith("darwin"):
        return "darwin"
    if sys_name.startswith("windows"):
        return "windows"
    return "linux"


_GO_OS_TAGS = frozenset({
    "linux", "darwin", "windows", "unix", "freebsd", "openbsd", "netbsd",
    "solaris", "aix", "plan9", "android", "ios", "js", "wasip1", "wasm",
})
_UNIX_OS = frozenset({"linux", "darwin", "freebsd", "openbsd", "netbsd", "solaris", "aix", "android", "ios"})
_GO_BUILD_TOK_RE = re.compile(r"\s*(\|\||&&|[!()]|[A-Za-z0-9_.-]+)")


def _eval_go_build_expr(expr, target_os):
    """Evaluate a `//go:build` boolean expression for `target_os`; returns bool or None if unparseable."""
    tokens = []
    pos = 0
    while pos < len(expr):
        m = _GO_BUILD_TOK_RE.match(expr, pos)
        if not m:
            if expr[pos:].strip() == "":
                break
            return None
        tokens.append(m.group(1))
        pos = m.end()
    if not tokens:
        return None
    idx = [0]

    def peek():
        return tokens[idx[0]] if idx[0] < len(tokens) else None

    def parse_or():
        val = parse_and()
        if val is None:
            return None
        while peek() == "||":
            idx[0] += 1
            rhs = parse_and()
            if rhs is None:
                return None
            val = val or rhs
        return val

    def parse_and():
        val = parse_unary()
        if val is None:
            return None
        while peek() == "&&":
            idx[0] += 1
            rhs = parse_unary()
            if rhs is None:
                return None
            val = val and rhs
        return val

    def parse_unary():
        tok = peek()
        if tok == "!":
            idx[0] += 1
            inner = parse_unary()
            return None if inner is None else (not inner)
        if tok == "(":
            idx[0] += 1
            inner = parse_or()
            if inner is None or peek() != ")":
                return None
            idx[0] += 1
            return inner
        if tok is None or tok in (")", "&&", "||"):
            return None
        idx[0] += 1
        if tok == "unix":
            return target_os in _UNIX_OS
        if tok in _GO_OS_TAGS:
            return tok == target_os
        # Non-OS tags (cgo, amd64, build tags): treat as satisfiable on target_os so OS exclusion is isolated.
        return True

    result = parse_or()
    if result is None or idx[0] != len(tokens):
        return None
    return result


def detect_cross_goos_targets(tree, mod_dir, go_paths):
    """Return {target_goos: sorted_rel_pkgs} for changed `.go` files targeting a non-host GOOS."""
    host = _host_goos()
    mod_prefix = "" if mod_dir == "." else mod_dir + "/"
    targets = {}
    # Prefer darwin before windows for generic `!linux` constraints (POSIX-friendly), while `windows`/`!unix` picks windows.
    candidates = [c for c in ("darwin", "windows", "linux") if c != host]
    for rel_path in go_paths:
        if not rel_path.endswith(".go"):
            continue
        if mod_prefix and not rel_path.startswith(mod_prefix):
            continue
        full_path = Path(tree) / rel_path
        if not full_path.is_file():
            continue
        pkg_rel = find_owning_go_pkg_dir(tree, mod_dir, rel_path)
        if not pkg_rel:
            continue
        name = full_path.name
        found_os = None
        for candidate in ("windows", "darwin", "linux"):
            if name.endswith(f"_{candidate}.go") or name.endswith(f"_{candidate}_test.go"):
                found_os = candidate
                break
        if found_os is None:
            try:
                head_lines = full_path.read_text(encoding="utf-8", errors="replace").splitlines()[:10]
            except OSError:
                head_lines = []
            for line in head_lines:
                m = GO_BUILD_CONSTRAINT_RE.match(line.strip())
                if not m:
                    continue
                expr = m.group(1)
                if re.search(r"\b(?:wasm|js|wasip1|ios|android)\b", expr):
                    continue
                if not re.search(r"\b(?:windows|darwin|linux|unix)\b", expr):
                    continue
                host_ok = _eval_go_build_expr(expr, host)
                if host_ok is False:
                    for candidate in candidates:
                        if _eval_go_build_expr(expr, candidate) is True:
                            found_os = candidate
                            break
                break
        if found_os and found_os != host:
            targets.setdefault(found_os, set()).add(pkg_rel)
    return {os_name: sorted(pkgs) for os_name, pkgs in sorted(targets.items())}


def format_go_list_failure(mod_dir, output, log_path=None):
    lines = [ln for ln in output.splitlines() if ln.strip()]
    snippet = "\n".join(lines[-30:])
    tail = f"\nfull log: {log_path}" if log_path else ""
    return f"merge verify: go list -test ./... failed in {mod_dir} (broken package or test import):\n{snippet}{tail}"


def list_module_packages(root, head_sha, mod_dir, mod_root, env, timeout):
    """Run one fail-closed `go list -test ./...` and return (dir_to_import, import_to_rel, reverse_importers, pkg_imports)."""
    fmt = '{{if not .ForTest}}{{.ImportPath}}\t{{.Dir}}\t{{join .Imports " "}}\t{{join .TestImports " "}}\t{{join .XTestImports " "}}{{end}}'
    code, out, _ = run_bounded(["go", "list", "-test", "-f", fmt, "./..."], cwd=mod_root, timeout=timeout, env=env,
                               label=f"go list in {mod_dir}")
    if code != 0:
        log_path = save_failure_log(root, head_sha, f"go-list-{mod_dir}", out)
        if gfc.is_toolchain_mismatch(out):
            tail = f"\nfull log: {log_path}" if log_path else ""
            raise VerifyError(f"merge verify: Go toolchain mismatch in {mod_dir}:\n{out.strip()[-1500:]}{tail}")
        raise Refusal(format_go_list_failure(mod_dir, out, log_path=log_path))
    dir_to_import = {}
    import_to_rel = {}
    reverse_importers = {}
    pkg_imports = {}
    resolved_mod_root = mod_root.resolve()
    for line in out.splitlines():
        if "\t" not in line:
            continue
        parts = line.split("\t")
        if len(parts) < 2:
            continue
        imp_path = parts[0].strip()
        if not imp_path or imp_path.endswith(".test"):
            continue
        pkg_dir = Path(parts[1].strip()).resolve()
        try:
            rel = pkg_dir.relative_to(resolved_mod_root).as_posix()
        except ValueError:
            continue
        rel_pkg = "." if rel in ("", ".") else "./" + rel
        dir_to_import[rel_pkg] = imp_path
        import_to_rel[imp_path] = rel_pkg
        deps = set()
        for col in parts[2:]:
            deps.update(col.split())
        pkg_imports[rel_pkg] = deps
        for dep in deps:
            reverse_importers.setdefault(dep, set()).add(imp_path)
    return dir_to_import, import_to_rel, reverse_importers, pkg_imports


def select_packages_to_test(
    direct_rel_pkgs,
    api_changed_rel_pkgs,
    cross_module_api_imports,
    dir_to_import,
    import_to_rel,
    reverse_importers,
    heavy_pkgs,
    max_per_pkg,
    max_total,
    *,
    exclude_direct_heavy=True,
):
    """Compute (selected_light_pkgs, heavy_direct_pkgs, notes) for `go test -count=1` in one module.

    Full-module test compilation (`go test -vet=off -run=^$ -exec=... ./...`) runs separately for every touched
    module, so skipped reverse importers and heavy packages are always compile-checked.
    """
    valid_direct = {p for p in direct_rel_pkgs if p in dir_to_import}
    heavy_direct = sorted(p for p in valid_direct if exclude_direct_heavy and p in heavy_pkgs)
    light_direct = valid_direct - set(heavy_direct)
    api_imports = {dir_to_import[p] for p in api_changed_rel_pkgs if p in dir_to_import}
    api_imports.update(cross_module_api_imports)

    added_importers = set()
    notes = []
    if heavy_direct:
        notes.append(
            f"heavy package(s) {', '.join(heavy_direct)} compiled and test-compiled only under merge lock "
            f"(full partitioned tests run in pr_watch / CI verification)"
        )
    for imp in sorted(api_imports):
        importers = sorted(reverse_importers.get(imp, ()))
        if not importers:
            continue
        if len(importers) > max_per_pkg:
            notes.append(f"test-compiling only for {len(importers)} reverse importers of {imp} (cap {max_per_pkg})")
            continue
        for importer in importers:
            rel = import_to_rel.get(importer)
            if not rel or rel in valid_direct:
                continue
            if rel in heavy_pkgs:
                notes.append(f"test-compiling only for heavy reverse importer {rel} of {imp}")
                continue
            if len(added_importers) >= max_total:
                if not any("total reverse-importer cap" in n for n in notes):
                    notes.append(f"reached total reverse-importer cap ({max_total}); remaining importers test-compiled")
                continue
            added_importers.add(rel)
    selected = sorted(light_direct | added_importers)
    return selected, heavy_direct, notes


_VET_GROUP_TOP_DIRS = frozenset({"internal", "cmd", "plugins", "scripts"})


def select_windows_vet_patterns(
    mod_dir,
    go_paths,
    direct_rel_pkgs,
    api_changed_rel_pkgs,
    cross_module_api_imports,
    dir_to_import,
    import_to_rel,
    reverse_importers,
    explicit_windows_pkgs=(),
):
    """Compute (whole_module, group_prefixes, exact_pkgs) for `GOOS=windows GOARCH=amd64 go vet` (P2-3 / V3).

    Matches scripts/ci/check_fast_map.py `_vet_group` (<top>/<name> for `{internal,cmd,plugins,scripts}/<name>`,
    `.` whole-module for other paths in the module) and also includes direct importers of API-changed packages
    and any explicitly detected Windows-specific changed packages.
    """
    mod_prefix = "" if mod_dir == "." else mod_dir + "/"
    whole_module = False
    group_prefixes = set()
    exact_pkgs = set(explicit_windows_pkgs)
    saw_mod_path = False

    for rel_path in go_paths:
        if mod_prefix:
            if not rel_path.startswith(mod_prefix):
                continue
            rel_in_mod = rel_path[len(mod_prefix):]
        else:
            rel_in_mod = rel_path
        saw_mod_path = True
        parts = Path(rel_in_mod).parts
        if len(parts) > 2 and parts[0] in _VET_GROUP_TOP_DIRS:
            group_prefixes.add(f"./{parts[0]}/{parts[1]}")
        else:
            whole_module = True

    exact_pkgs.update(p for p in direct_rel_pkgs if p in dir_to_import)

    api_imports = {dir_to_import[p] for p in api_changed_rel_pkgs if p in dir_to_import}
    api_imports.update(cross_module_api_imports)
    importer_pkgs = set()
    for imp in sorted(api_imports):
        for importer in reverse_importers.get(imp, ()):
            rel = import_to_rel.get(importer)
            if rel:
                importer_pkgs.add(rel)
    exact_pkgs.update(importer_pkgs)

    if not saw_mod_path and not exact_pkgs:
        whole_module = True

    return whole_module, sorted(group_prefixes), sorted(exact_pkgs)


def _resolve_windows_vet_targets(
    mod_dir,
    mod_root,
    vet_env,
    whole_module,
    group_prefixes,
    exact_pkgs,
    timeout,
    api_imports=(),
    api_rel_pkgs=(),
):
    """Filter Windows vet targets against packages that actually build for `GOOS=windows GOARCH=amd64`.

    Also adds the Windows reverse importers (imports, test imports, external test imports) of API-changed packages
    (`api_imports` import paths plus `api_rel_pkgs` directories, which also names Windows-only packages) computed from
    the same `GOOS=windows go list`, so a package importing a changed package only from a `_windows.go` file
    (invisible to the host's `go list`) is vetted too (P3-b / V3c).

    Returns (targets_list, skipped_note). If `go list` fails (e.g. syntax/import break in a `_windows.go` file),
    falls back to the raw patterns so `go vet` fails closed with the exact diagnostic.
    """
    win_env = dict(vet_env, GOOS="windows", GOARCH="amd64")
    raw_fallback = ["./..."] if whole_module else sorted(
        {*(f"{g}/..." for g in group_prefixes), *exact_pkgs}
    )
    api_imports = set(api_imports or ())
    api_rel_pkgs = set(api_rel_pkgs or ())
    if not raw_fallback and not api_imports and not api_rel_pkgs:
        return [], None

    try:
        code, stdout, _ = run_bounded(
            ["go", "list", "-f",
             '{{.Dir}}\t{{.ImportPath}}\t{{join .Imports " "}}\t{{join .TestImports " "}}\t{{join .XTestImports " "}}',
             "./..."],
            cwd=mod_root,
            timeout=min(DEFAULT_LIST_TIMEOUT, timeout),
            env=win_env,
            label=f"GOOS=windows go list in {mod_dir}",
            merge_stderr=False,
        )
    except TimeoutError:
        raise VerifyError(
            f"merge verify: GOOS=windows go list in {mod_dir} timed out; merge refused "
            f"(adjust {BUILD_TIMEOUT_ENV}/{TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1)"
        ) from None

    if code != 0:
        return (raw_fallback or ["./..."]), None

    resolved_mod_root = mod_root.resolve()
    listed = []
    for line in stdout.splitlines():
        parts = line.rstrip("\r").split("\t")
        raw_dir = parts[0].strip()
        if not raw_dir:
            continue
        try:
            rel = Path(raw_dir).resolve().relative_to(resolved_mod_root).as_posix()
        except ValueError:
            continue
        rel_pkg = "." if rel in ("", ".") else "./" + rel
        import_path = parts[1].strip() if len(parts) > 1 else ""
        deps = set()
        for col in parts[2:]:
            deps.update(col.split())
        listed.append((rel_pkg, import_path, deps))
        # Windows-only changed packages are absent from the host's `go list`; name them by their Windows import path.
        if rel_pkg in api_rel_pkgs and import_path:
            api_imports.add(import_path)
    win_pkgs = {rel_pkg for rel_pkg, _, _ in listed}
    win_importers = {rel_pkg for rel_pkg, _, deps in listed if deps & api_imports}

    if not win_pkgs:
        return [], f"GOOS=windows go vet skipped in {mod_dir}: no package builds for windows"
    if whole_module:
        return ["./..."], None

    matched = set(win_importers)
    for grp in group_prefixes:
        prefix = grp + "/"
        for pkg in win_pkgs:
            if pkg == grp or pkg.startswith(prefix):
                matched.add(pkg)
    for pkg in exact_pkgs:
        if pkg in win_pkgs:
            matched.add(pkg)

    if not matched:
        return [], f"GOOS=windows go vet skipped in {mod_dir}: no changed package or importer builds for windows"
    if matched == win_pkgs:
        return ["./..."], None
    return sorted(matched), None


def _is_go_vet_test_compile_failure(output):
    """True when `go vet` failed due to a test-file compilation/typecheck error rather than a vet analyzer finding."""
    text = output or ""
    return bool(GO_VET_TEST_COMPILE_RE.search(text) and GO_VET_TEST_FILE_ERR_RE.search(text))


def _extract_vet_failure_rel_pkgs(output, mod_root):
    """Map `# <import_path>` headers in `go vet` output to relative package paths inside `mod_root`."""
    go_mod = Path(mod_root) / "go.mod"
    mod_path = None
    if go_mod.is_file():
        for raw_line in go_mod.read_text(encoding="utf-8", errors="replace").splitlines():
            line = raw_line.split("//", 1)[0].strip()
            if line.startswith("module "):
                mod_path = line.split()[1].strip().strip('"')
                break
    if not mod_path:
        return []
    rel_pkgs = []
    for line in (output or "").splitlines():
        match = GO_BUILD_PKG_RE.match(line.strip())
        if not match:
            continue
        imp = match.group(1)
        if imp.startswith("["):
            continue
        if imp.endswith("_test"):
            imp = imp[:-len("_test")]
        if imp == mod_path:
            rel = "."
        elif imp.startswith(mod_path + "/"):
            rel = "./" + imp[len(mod_path) + 1:]
        else:
            continue
        if rel not in rel_pkgs:
            rel_pkgs.append(rel)
    return rel_pkgs


GO_DIAGNOSTIC_RE = re.compile(r"^(?:vet:\s+)?(\S+?\.go):\d+(?::\d+)?:\s*(.*)$")


def _go_diagnostic_counts(output, cwd=None, roots=()):
    """Counter of `file.go:LINE:COL: message` diagnostics keyed by (file, message), ignoring positions (nit-c).

    File paths are made relative to whichever of `roots` (the merged and base module roots) contains them, resolving
    relative paths against `cwd`: Go replays cached vet results for identical files, so base's vet can name the merged
    tree's copy (`../../tree/server/x.go`).
    """
    resolved_roots = []
    for root_dir in roots:
        try:
            resolved_roots.append(Path(root_dir).resolve())
        except OSError:
            continue
    counts = Counter()
    for line in (output or "").splitlines():
        match = GO_DIAGNOSTIC_RE.match(line.strip())
        if not match:
            continue
        path = match.group(1)
        key_path = None
        if cwd is not None and resolved_roots:
            try:
                absolute = (Path(cwd) / path).resolve()
            except OSError:
                absolute = None
            for root_dir in resolved_roots if absolute is not None else ():
                try:
                    key_path = absolute.relative_to(root_dir).as_posix()
                    break
                except ValueError:
                    continue
        if key_path is None:
            key_path = gfc.TEMP_WORKTREE_RE.sub("<worktree>", path)
        counts[(key_path, match.group(2).strip())] += 1
    return counts


def _vet_failure_reproduces_on_base(
    root,
    base_sha,
    mod_dir,
    merged_output,
    env,
    temp_dir,
    worktrees_to_clean,
    base_tree_box,
    deadline,
    fallback_targets=("./...",),
):
    """Best-effort check whether a `go vet` failure also reproduces on clean base_sha (nit 4 / V4).

    True only when base's vet of the same packages fails with every merged diagnostic (same file and message, at
    least as many times; line and column may move), so a PR adding a new diagnostic to a package that is already
    vet-red on base is not told the failure is base's (nit-c). Never exempts the failure and never converts a code
    refusal into a VerifyError.
    """
    # check() merges into <temp_dir>/tree; the base worktree is <temp_dir>/base-tree.
    merged_mod_root = Path(temp_dir) / "tree" if mod_dir == "." else Path(temp_dir) / "tree" / mod_dir
    remaining = deadline - time.monotonic()
    if remaining <= 10:
        return False
    check_budget = min(45.0, remaining)
    try:
        if base_tree_box[0] is None:
            bt = Path(temp_dir) / "base-tree"
            git(root, "worktree", "add", "-q", "--detach", str(bt), base_sha,
                timeout=min(DEFAULT_GIT_TIMEOUT, check_budget))
            base_tree_box[0] = bt
            worktrees_to_clean.append(bt)
        bt = base_tree_box[0]
        base_mod_root = bt if mod_dir == "." else bt / mod_dir
        roots = (merged_mod_root, base_mod_root)
        merged_diags = _go_diagnostic_counts(merged_output, cwd=merged_mod_root, roots=roots)
        if not merged_diags:
            return False
        if not (base_mod_root / "go.mod").is_file():
            return False
        failing_pkgs = _extract_vet_failure_rel_pkgs(merged_output, base_mod_root)
        targets = []
        if failing_pkgs:
            for rel in failing_pkgs:
                rel_dir = rel[2:] if rel.startswith("./") else ("" if rel == "." else rel)
                pkg_dir = base_mod_root if not rel_dir else base_mod_root / rel_dir
                if pkg_dir.is_dir():
                    targets.append(rel)
            if not targets:
                return False
        else:
            targets = list(fallback_targets)
        remaining_after_wt = min(check_budget, deadline - time.monotonic())
        if remaining_after_wt <= 5:
            return False
        code, base_out, _ = run_bounded(
            ["go", "vet", *targets],
            cwd=base_mod_root,
            timeout=remaining_after_wt,
            env=env,
            label=f"base go vet check in {mod_dir}",
        )
        if code == 0 or gfc.is_toolchain_mismatch(base_out):
            return False
        base_diags = _go_diagnostic_counts(base_out, cwd=base_mod_root, roots=roots)
        return all(base_diags[key] >= count for key, count in merged_diags.items())
    except (VerifyError, TimeoutError, OSError):
        return False


def format_go_build_failure(mod_dir, output, cmd="go build ./...", log_path=None, base_reproduced_sha=None):
    lines = [ln for ln in output.splitlines() if ln.strip()]
    pkgs = []
    for ln in lines:
        match = GO_BUILD_PKG_RE.match(ln)
        if match:
            pkg = match.group(1)
            if pkg.startswith("["):
                continue
            if pkg not in pkgs:
                pkgs.append(pkg)
    pkg_note = f" (packages: {', '.join(pkgs[:6])})" if pkgs else ""
    base_note = ""
    if base_reproduced_sha:
        base_note = (
            f"\n  note: this {cmd} failure also reproduces on base {base_reproduced_sha[:10]} "
            f"(still refused; fix on main or wait for base to turn green)"
        )
    snippet = "\n".join(lines[-30:])
    tail = f"\nfull log: {log_path}" if log_path else ""
    return f"merge verify: {cmd} failed in {mod_dir}{pkg_note}:{base_note}\n{snippet}{tail}"


def format_flaky_summary(mod_dir, base_sha, flaky_passed, base_state=None):
    """One-line notice for merged-only failures that passed the full-package recheck (nit-i: exact base wording)."""
    state_notes = {"absent": "package absent on base", "build-failed": "package does not build on base"}
    parts = []
    for pkg, tests in sorted(flaky_passed.items()):
        note = state_notes.get((base_state or {}).get(pkg, ""))
        label = f"{pkg} ({note})" if note else pkg
        parts.append(f"{label}: {', '.join(tests)}")
    return (f"merge verify: FLAKY TEST(S) PASSED ON RERUN in {mod_dir} (failed in the merged run, not reproduced on "
            f"base {base_sha[:10]}, passed the merged full-package recheck): {'; '.join(parts)}")


def format_go_test_failure(mod_dir, output, phase="go test", log_path=None,
                           new_failures=None, base_owned=None, base_sha=None,
                           unattributed_pkgs=None, details=None, crashed=None):
    lines = [ln for ln in output.splitlines() if ln.strip()]
    pkgs = []
    tests = []
    for ln in lines:
        m_pkg = GO_FAIL_PKG_RE.match(ln)
        if m_pkg and m_pkg.group(1) not in pkgs:
            pkgs.append(m_pkg.group(1))
        m_build = GO_BUILD_PKG_RE.match(ln)
        if m_build:
            pkg = m_build.group(1)
            if not pkg.startswith("[") and pkg not in pkgs:
                pkgs.append(pkg)
        m_test = GO_FAIL_TEST_RE.match(ln)
        if m_test and m_test.group(1) not in tests:
            tests.append(m_test.group(1))
    parts = []
    if pkgs:
        parts.append("packages: " + ", ".join(pkgs[:6]))
    if tests and not new_failures and not unattributed_pkgs and not crashed:
        parts.append("tests: " + ", ".join(tests[:8]))
    detail = f" ({'; '.join(parts)})" if parts else ""
    sections = [f"merge verify: {phase} failed in {mod_dir}{detail}:"]
    if crashed:
        crash_summary = "; ".join(f"{pkg}: {', '.join(ts)}" for pkg, ts in sorted(crashed.items()))
        sections.append(
            f"  tests that did not finish (the test binary exited mid-run: os.Exit, a panic in another goroutine, "
            f"or a crash; never exempted): {crash_summary}"
        )
    if unattributed_pkgs:
        sections.append(
            f"  package failure(s) without a failing test name (TestMain, os.Exit, or panic): "
            f"{', '.join(unattributed_pkgs)}"
        )
    if new_failures:
        new_summary = "; ".join(f"{pkg}: {', '.join(ts)}" for pkg, ts in sorted(new_failures.items()))
        sections.append(f"  new failures (attributed to PR): {new_summary}")
    if base_owned:
        base_label = f"base {base_sha[:10]}" if base_sha else "base"
        base_summary = "; ".join(f"{pkg}: {', '.join(ts)}" for pkg, ts in sorted(base_owned.items()))
        sections.append(f"  base-existing failures (also failed on {base_label}, not attributed to PR): {base_summary}")
    if details:
        sections.extend(details)
        sections.append("  first merged run output (last 40 lines):")
    snippet = "\n".join(lines[-40:])
    sections.append(snippet)
    if log_path:
        sections.append(f"full log: {log_path}")
    return "\n".join(sections)


def format_web_typecheck_failure(output, log_path=None):
    lines = [ln for ln in output.splitlines() if ln.strip()]
    files = []
    for ln in lines:
        match = TS_ERROR_FILE_RE.match(ln)
        if match and match.group(1) not in files:
            files.append(match.group(1))
    file_note = f" (files: {', '.join(files[:6])})" if files else ""
    snippet = "\n".join(lines[-30:])
    tail = f"\nfull log: {log_path}" if log_path else ""
    return f"merge verify: web typecheck failed{file_note}:\n{snippet}{tail}"


def format_web_build_failure(step, output, log_path=None):
    lines = [ln for ln in output.splitlines() if ln.strip()]
    snippet = "\n".join(lines[-30:])
    tail = f"\nfull log: {log_path}" if log_path else ""
    return f"merge verify: web build ({step}) failed:\n{snippet}{tail}"


def _noop_exec_flag():
    """Cross-platform -exec argument for `go test` that compiles test binaries without running them."""
    if not WINDOWS:
        return "true"
    exe = sys.executable
    quoted = f'"{exe}"' if (" " in exe or "\t" in exe) else exe
    return f"{quoted} -c pass"


def _uses_postgres_tests(selected, pkg_imports):
    db_markers = ("/internal/db", "github.com/jackc/pgx")
    for pkg in selected:
        if pkg in ("./internal/db", "./internal/assistant", "./internal/hub"):
            return True
        for dep in pkg_imports.get(pkg, ()):
            if any(marker in dep for marker in db_markers):
                return True
    return False


class BaseComparison:
    """Outcome of _compare_light_failures_on_base; maps are {rel_pkg: [test names]}."""

    def __init__(self, all_ok=False, unattributed_pkgs=None, crashed=None):
        self.all_ok = all_ok
        # {rel_pkg: tests that never finished (+ CRASH_OUTSIDE_TESTS)} in the first merged run (R2-F1).
        self.crashed = dict(crashed or {})
        self.base_owned = {}
        self.new_failures = {}
        self.flaky_passed = {}
        self.flaky_base_state = {}
        self.unattributed_pkgs = list(unattributed_pkgs or [])
        self.details = []


CRASH_OUTSIDE_TESTS = "(panic outside any test)"


def _json_hard_failure(run):
    """Build, setup or vet failure in a `go test -json` run: the structured build-fail signal or the text patterns."""
    return run.build_failed() or gfc.is_hard_compile_or_setup_failure(run.failure_text())


def _exact_test_pattern(names):
    return "^(" + "|".join(re.escape(name) for name in sorted(names)) + ")$"


def _deepest_test_names(names):
    """Drop names that are ancestors of other names in the set, so reports name the deepest failing subtests."""
    names = set(names)
    return sorted(name for name in names if not any(other.startswith(name + "/") for other in names))


def _names_under(full_names, top):
    return {name for name in full_names if name.split("/")[0] == top}


def _base_cache_entry(sig, seen_full, line_counts):
    """v4 base-failure cache entry, or None when the failure output is too large to cache."""
    lines = {key: count for key, count in (line_counts or {}).items() if count > 0}
    if len(lines) > gfc.MAX_CACHED_FAILURE_LINES:
        return None
    return {"sig": sig or "", "full": sorted(seen_full), "lines": lines}


RECHECK_FAILED_AGAIN = "failed again"
RECHECK_FAILED_ONLY = "failed only in the recheck"
RECHECK_UNFINISHED = "did not finish (the test binary exited mid-test: panic in another goroutine, os.Exit, or crash)"
RECHECK_SKIPPED = "skipped in the recheck"
RECHECK_NOT_RUN = "did not run in the recheck"
RECHECK_NO_BUILD = "recheck did not build"
RECHECK_NEW_OUTPUT = "new failure output"
_RECHECK_REASON_ORDER = (
    RECHECK_FAILED_AGAIN, RECHECK_FAILED_ONLY, RECHECK_UNFINISHED, RECHECK_SKIPPED, RECHECK_NOT_RUN, RECHECK_NO_BUILD,
)


def _compare_light_failures_on_base(
    root,
    base_sha,
    head_sha,
    tree,
    mod_dir,
    merged_run,
    import_to_rel,
    go_env,
    temp_dir,
    worktrees_to_clean,
    base_tree_box,
    deadline,
    out,
):
    """Attribute named light-package Go test failures to the PR or to clean base_sha (same sandbox env).

    Returns a BaseComparison. Refuses only NEW failures:
    - The first merged run (merged_run) and every base run are `go test -json`: failed packages, failed tests, failure
      lines and signatures come from go's events, attributed by package and test (#33612). Lines a test prints that
      look like summaries or framing cannot move failures between packages or hide them, and a panic inside a test
      is part of that test's failure lines (F4 / E9b).
    - Build/setup/vet failures, failed packages without a failed test (unattributed), and packages whose first run
      has a test that never finished or a panic outside any test (crashed, R2-F1) are never exempted (MF-1 / nit 3).
    - A failing top-level test is base-owned only when it fails 2/2 consecutive focused runs on base; those results are
      cached with a normalized signature, the union of failing subtests from every base run, and the most times each
      normalized failure line was printed in one base run. A cache hit still confirms once on base (dropping the entry
      if base passes, P3-1 / N4b) and unions that run in (P3-a / F2, F2c).
    - Inside a base-owned test, failing subtests never seen failing on base (P2-2 / M1) and failure lines printed more
      often than on base (P2-2b / M1b) are candidates for new failures.
    - Merged-only failures and those candidates are rechecked ONCE in the same context as the first run: the full
      package with no `-skip` (P2-H1 / H1, H1sub), as `go test -json` with a fresh TMPDIR/GOTMPDIR/HOME (P3-L1 / L1).
      A test or subtest counts as a one-off flake only on positive evidence: its own `pass` event. It is a new failure
      when it fails again, is skipped, or does not run (P3-SUBABORT); any other test or unseen base subtest failing
      only in the recheck, any test that never finishes (panic in another goroutine, os.Exit), or a package failure
      without a failing test refuses too. Candidate lines are new when the recheck repeats them and a base
      full-package run does not print them as often. The recheck output is saved and cited in the refusal (nit-g).
    - Every failed package then needs a passing run: a recheck that exited 0, or else (always when base-owned tests
      exist) a full-package `go test -count=1 -skip '^(base_owned)$'` run that must exit 0, which catches log.Fatal,
      os.Exit, TestMain exits, and goroutine panics hidden behind base-red tests.
    """
    if _json_hard_failure(merged_run):
        return BaseComparison()
    # #33612: failures come from the `go test -json` events of each package (Package field), never from text.
    # Unmapped import paths stay as they are, so they can only be refused as unattributed.
    pkg_runs = {}
    for imp in merged_run.failed_packages():
        pkg_runs[(import_to_rel or {}).get(imp, imp)] = merged_run.for_package(imp)
    failed_pkgs = sorted(pkg_runs)
    grouped = {rel_pkg: run.failed_tops() for rel_pkg, run in pkg_runs.items() if run.failed_tops()}
    if not failed_pkgs:
        return BaseComparison()
    # R2-F1: a test that started and never finished means the test binary died mid-run (os.Exit, a panic in another
    # goroutine, a leaked goroutine killing a later test), and a panic outside any test (TestMain) is a crash too.
    # They refuse at once and are never exempted, like other crashes: what would have run after them was not
    # tested, and the -skip run would skip a base-red test that started the crash.
    crashed = {}
    for rel_pkg, run in sorted(pkg_runs.items()):
        names = run.unfinished() + ([CRASH_OUTSIDE_TESTS] if run.panicked_outside_tests() else [])
        if names:
            crashed[rel_pkg] = names
    # MF-1 / nit 3: any `FAIL\t<pkg>` without named failing tests (e.g. goroutine panic, TestMain os.Exit) must refuse.
    unattributed_pkgs = sorted(set(failed_pkgs) - set(grouped) - set(crashed))
    if crashed:
        return BaseComparison(unattributed_pkgs=unattributed_pkgs, crashed=crashed)
    if unattributed_pkgs or not grouped:
        return BaseComparison(unattributed_pkgs=unattributed_pkgs or sorted(failed_pkgs))
    total_tests = sum(len(tests) for tests in grouped.values())
    if len(grouped) > MAX_BASE_COMPARE_PACKAGES or total_tests > MAX_BASE_COMPARE_TESTS:
        return BaseComparison()

    compare_deadline = min(deadline, time.monotonic() + DEFAULT_BASE_COMPARE_TIMEOUT)
    mod_root = Path(tree) if mod_dir == "." else Path(tree) / mod_dir

    cache_dir = state_root_dir(root) / "base-failures"
    cached = gfc.load_base_failures_cache(cache_dir, base_sha)
    cache_dirty = False
    result = BaseComparison(all_ok=True)

    def _budget():
        return compare_deadline - time.monotonic()

    def ensure_base_tree():
        if base_tree_box[0] is not None:
            return base_tree_box[0]
        remaining = _budget()
        if remaining <= 0:
            raise VerifyError(
                f"merge verify: base comparison in {mod_dir} timed out before worktree add; merge refused "
                f"(adjust {TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1)"
            )
        bt = Path(temp_dir) / "base-tree"
        git(root, "worktree", "add", "-q", "--detach", str(bt), base_sha,
            timeout=min(DEFAULT_GIT_TIMEOUT, remaining))
        base_tree_box[0] = bt
        worktrees_to_clean.append(bt)
        return bt

    def _go_test(cwd, pkg, label, run=None, skip=None, json_output=False):
        """One bounded `go test -count=1` run in fresh TMPDIR/GOTMPDIR/HOME; returns (code, output, JSON run|None)."""
        budget = _budget()
        if budget <= 0:
            raise VerifyError(
                f"merge verify: {label} timed out (base comparison budget exhausted); merge refused "
                f"(adjust {TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1)"
            )
        go_timeout_s = max(1, int(budget) - 5) if budget > 10 else max(1, int(budget))
        cmd = ["go", "test", "-count=1", f"-timeout={go_timeout_s}s"]
        if json_output:
            cmd.append("-json")
        if run:
            cmd.extend(["-run", run])
        if skip:
            cmd.extend(["-skip", skip])
        cmd.append(pkg)
        try:
            code, raw_out, _ = run_bounded(cmd, cwd=cwd, timeout=budget, env=fresh_test_env(go_env, temp_dir),
                                           label=label)
        except TimeoutError:
            raise VerifyError(
                f"merge verify: {label} timed out after {budget:.0f}s; merge refused "
                f"(adjust {TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1)"
            ) from None
        parsed = gfc.GoTestJSONRun(raw_out) if json_output else None
        text = parsed.text if parsed is not None else raw_out
        if code != 0 and gfc.is_timeout_panic(parsed.failure_text() if parsed is not None else raw_out):
            raise VerifyError(
                f"merge verify: {label} hit internal -timeout panic; merge refused "
                f"(adjust {TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1)"
            )
        return code, text, parsed

    def _recheck(rel_pkg, unconfirmed, new_subtests, reproduced, base_seen, base_lines, line_candidates,
                 base_mod_root, merged_samples):
        """Full-package `go test -json` recheck on merged with no -skip; returns (new {name: reason}, flaky, nameless,
        exit code, detail lines)."""
        code_r, text_r, run_r = _go_test(
            mod_root, rel_pkg, f"merged full-package recheck go test -json in {mod_dir} ({rel_pkg})", json_output=True,
        )
        new = {}
        flaky = set()
        details = []
        nameless = False
        stable = {}
        if code_r != 0 and _json_hard_failure(run_r):
            for name in list(unconfirmed) + _deepest_test_names(new_subtests):
                new[name] = RECHECK_NO_BUILD
            line_candidates = {}
        else:
            # Positive evidence only: an unconfirmed test or subtest is a one-off flake when the recheck reports `pass`.
            for name in list(unconfirmed) + sorted(new_subtests):
                state = run_r.status.get(name)
                if state == "pass":
                    flaky.add(name)
                elif state == "fail":
                    new[name] = RECHECK_FAILED_AGAIN
                elif state == "skip":
                    new[name] = RECHECK_SKIPPED
                else:
                    new[name] = RECHECK_NOT_RUN
            # Any failure other than a base-owned test (and its base-observed subtests) refuses too.
            unconfirmed_set = set(unconfirmed)
            failed = run_r.failed()
            for name in sorted(failed):
                if name in new or name in flaky:
                    continue
                top = name.split("/")[0]
                if top in reproduced:
                    if "/" in name and name not in base_seen[top]:
                        new[name] = RECHECK_FAILED_ONLY
                elif top not in unconfirmed_set:
                    new[name] = RECHECK_FAILED_ONLY
            for name in run_r.unfinished():
                new[name] = RECHECK_UNFINISHED
            nameless = code_r != 0 and not failed and not run_r.unfinished()

        # P2-2b (M1b): failure lines of a base-owned test that the merged run printed more often than any base run
        # are new failures when the recheck repeats them and a base full-package run (same context) does not.
        for top, candidates in sorted(line_candidates.items()):
            recheck_counts = run_r.line_counts(top, exclude=new_subtests)
            keep = {key: min(count, recheck_counts.get(key, 0)) for key, count in candidates.items()
                    if recheck_counts.get(key, 0) > base_lines[top].get(key, 0)}
            if keep:
                stable[top] = keep
        if stable:
            code_b, _, base_full_run = _go_test(
                base_mod_root, rel_pkg, f"base full-package go test in {mod_dir} ({rel_pkg})", json_output=True,
            )
            base_full_lines = {}
            if not (code_b != 0 and _json_hard_failure(base_full_run)):
                base_full_lines, _ = base_full_run.failure_lines()
            for top, keep in stable.items():
                extra = [key for key, count in keep.items() if count > base_full_lines.get(top, {}).get(key, 0)]
                if not extra:
                    continue
                new[f"{top} (new failure output)"] = RECHECK_NEW_OUTPUT
                samples = merged_samples.get(top, {})
                shown = sorted(samples.get(key, key) for key in extra)
                details.append(
                    f"  new failure output in base-red test {rel_pkg} {top} (printed by the merged run and the "
                    f"recheck, not by base {base_sha[:10]}):"
                )
                details.extend(f"      {line}" for line in shown[:8])
                if len(shown) > 8:
                    details.append(f"      ... and {len(shown) - 8} more line(s)")

        by_reason = {}
        for name, reason in new.items():
            if reason != RECHECK_NEW_OUTPUT:
                by_reason.setdefault(reason, []).append(name)
        parts = []
        for reason in _RECHECK_REASON_ORDER:
            names = by_reason.get(reason)
            if names:
                parts.append(f"{reason}: {', '.join(_deepest_test_names(names))}")
        if nameless:
            parts.append("the package failed without a failing test name (TestMain, os.Exit, or panic)")
        if parts:
            details.insert(0, f"  full-package recheck of {rel_pkg} (go test -count=1 -json, no -skip): "
                              + "; ".join(parts))
        return new, flaky, nameless, code_r, details, text_r

    full_rerun_satisfied = set()

    for rel_pkg, tests in sorted(grouped.items()):
        # Signatures and failure lines come from this package's own events: another selected package can have a
        # failing test with the same name. A panic inside a test is part of that test's lines (F4 / E9b).
        merged_sigs = pkg_runs[rel_pkg].signatures()
        merged_lines, merged_samples = pkg_runs[rel_pkg].failure_lines()
        cache_key = f"{mod_dir}:{rel_pkg}"
        cached_pkg = dict(cached.get(cache_key) or {})
        reproduced = set()
        base_seen = {}
        base_lines = {}
        base_state = ""
        cache_hits = [t for t in tests if t in cached_pkg and cached_pkg[t]["sig"] == merged_sigs.get(t, "")]
        to_check = [t for t in tests if t not in cache_hits]

        bt = ensure_base_tree()
        base_mod_root = bt if mod_dir == "." else bt / mod_dir
        pkg_rel_dir = rel_pkg[2:] if rel_pkg.startswith("./") else ("" if rel_pkg == "." else rel_pkg)
        base_pkg_dir = base_mod_root if not pkg_rel_dir else base_mod_root / pkg_rel_dir

        if not base_pkg_dir.is_dir():
            base_state = "absent"
            for t in cache_hits:
                cached_pkg.pop(t, None)
                cache_dirty = True
        else:
            if cache_hits:
                # P3-1 (N4b): a cache hit with a matching signature still confirms once on base; if base passes, the
                # entry is dropped and the test is treated as unconfirmed (new).
                code_c, _, confirm_run = _go_test(
                    base_mod_root, rel_pkg, f"base comparison cache-confirm go test (1/1) in {mod_dir} ({rel_pkg})",
                    run=_exact_test_pattern(cache_hits), json_output=True,
                )
                confirmed = set()
                if code_c != 0:
                    if _json_hard_failure(confirm_run):
                        base_state = "build-failed"
                    else:
                        confirmed = set(confirm_run.failed_tops()) & set(cache_hits)
                confirm_full = confirm_run.failed() if confirmed else set()
                confirm_lines = confirm_run.failure_lines()[0] if confirmed else {}
                for t in cache_hits:
                    entry = cached_pkg.pop(t)
                    cache_dirty = True
                    if t not in confirmed:
                        continue
                    reproduced.add(t)
                    # P3-a (F2c): union of failing subtests and failure lines over every base run, cached ones included.
                    base_seen[t] = set(entry["full"]) | _names_under(confirm_full, t)
                    base_lines[t] = gfc.max_line_counts(entry["lines"], confirm_lines.get(t))
                    cached_pkg[t] = _base_cache_entry(entry["sig"], base_seen[t], base_lines[t])

            if to_check:
                code1, _, base_run_1 = _go_test(
                    base_mod_root, rel_pkg, f"base comparison go test (1/2) in {mod_dir} ({rel_pkg})",
                    run=_exact_test_pattern(to_check), json_output=True,
                )
                base_failed_1 = []
                if code1 != 0:
                    if _json_hard_failure(base_run_1):
                        base_state = "build-failed"
                    else:
                        base_failed_1 = sorted(set(base_run_1.failed_tops()) & set(to_check))
                if base_failed_1:
                    # S-1: require 2/2 consecutive failures on base before treating a test as base-owned and caching it.
                    code2, _, base_run_2 = _go_test(
                        base_mod_root, rel_pkg, f"base comparison go test (2/2) in {mod_dir} ({rel_pkg})",
                        run=_exact_test_pattern(base_failed_1), json_output=True,
                    )
                    if code2 != 0 and not _json_hard_failure(base_run_2):
                        base_failed_2 = set(base_run_2.failed_tops()) & set(base_failed_1)
                        sigs_1 = base_run_1.signatures()
                        sigs_2 = base_run_2.signatures()
                        # P3-a (F2): subtests failing in EITHER base run are base-observed (union, not intersection).
                        full_any = base_run_1.failed() | base_run_2.failed()
                        lines_1 = base_run_1.failure_lines()[0]
                        lines_2 = base_run_2.failure_lines()[0]
                        for t in sorted(base_failed_2):
                            reproduced.add(t)
                            base_seen[t] = _names_under(full_any, t)
                            base_lines[t] = gfc.max_line_counts(lines_1.get(t), lines_2.get(t))
                            cached_pkg[t] = _base_cache_entry(sigs_2.get(t, sigs_1.get(t, "")), base_seen[t],
                                                              base_lines[t])
                            cache_dirty = True

        cached_pkg = {t: entry for t, entry in cached_pkg.items() if entry is not None}
        if cached_pkg:
            cached[cache_key] = cached_pkg
        else:
            cached.pop(cache_key, None)

        unconfirmed = sorted(set(tests) - reproduced)
        merged_by_top = pkg_runs[rel_pkg].failed_full()
        new_subtests = set()
        line_candidates = {}
        for t in sorted(reproduced):
            # P2-2 (M1): subtests failing on merged but never seen failing on base.
            new_subtests.update(name for name in merged_by_top.get(t, ()) if "/" in name and name not in base_seen[t])
            candidates = {key: count for key, count in merged_lines.get(t, {}).items()
                          if count > base_lines[t].get(key, 0)}
            if candidates:
                line_candidates[t] = candidates

        pkg_new = {}
        pkg_flaky = set()
        if unconfirmed or new_subtests or line_candidates:
            pkg_new, pkg_flaky, nameless, code_r, details, recheck_text = _recheck(
                rel_pkg, unconfirmed, new_subtests, reproduced, base_seen, base_lines, line_candidates, base_mod_root,
                merged_samples,
            )
            if nameless:
                result.unattributed_pkgs.append(rel_pkg)
            if pkg_new or nameless:
                pkg_slug = rel_pkg[2:] if rel_pkg.startswith("./") else rel_pkg
                log_path = save_failure_log(root, head_sha, f"go-test-recheck-{mod_dir}-{pkg_slug}", recheck_text)
                result.details.extend(details)
                if log_path:
                    result.details.append(f"  recheck log ({rel_pkg}): {log_path}")
            elif code_r == 0:
                # A recheck that exits 0 with no -skip already verified the whole package.
                full_rerun_satisfied.add(rel_pkg)

        if reproduced:
            result.base_owned[rel_pkg] = sorted(reproduced)
        if pkg_new:
            result.new_failures[rel_pkg] = _deepest_test_names(pkg_new)
        if pkg_flaky:
            result.flaky_passed[rel_pkg] = _deepest_test_names(pkg_flaky)
            result.flaky_base_state[rel_pkg] = base_state

    if cache_dirty:
        gfc.save_base_failures_cache(cache_dir, base_sha, cached)

    if result.new_failures or result.unattributed_pkgs:
        result.all_ok = False
        return result

    # MF-1: every failed package needs a passing full-package run on merged. Unless the recheck above already exited 0,
    # run it skipping ONLY confirmed base-owned tests (never flaky ones) and require exit 0.
    for rel_pkg in sorted(grouped.keys()):
        if rel_pkg in full_rerun_satisfied:
            continue
        base_tests = result.base_owned.get(rel_pkg, [])
        code, rerun_out, _ = _go_test(
            mod_root, rel_pkg, f"go test -skip base failures in {mod_dir} ({rel_pkg})",
            skip=_exact_test_pattern(base_tests) if base_tests else None,
        )
        if code != 0:
            log_path = save_failure_log(root, head_sha, f"go-test-skip-{mod_dir}", rerun_out)
            rerun_failed_pkgs = gfc.failed_go_packages(rerun_out, mod_dir=mod_dir, import_to_rel=import_to_rel)
            rerun_grouped = gfc.failed_go_tests(tree, rerun_out, mod_dir=mod_dir, import_to_rel=import_to_rel)
            rerun_unattributed = sorted(set(rerun_failed_pkgs) - set(rerun_grouped))
            raise Refusal(format_go_test_failure(
                mod_dir, rerun_out,
                phase="go test (after skipping base-existing failures)",
                log_path=log_path,
                base_owned=result.base_owned,
                base_sha=base_sha,
                unattributed_pkgs=rerun_unattributed,
            ))

    return result


def verify_go(
    root,
    base_sha,
    head_sha,
    tree,
    go_paths,
    base_go_mod_dirs,
    base_env,
    temp_dir,
    gocache_dir,
    go_paths_env,
    worktrees_to_clean,
    deadline,
    build_timeout,
    test_timeout,
    max_per_pkg,
    max_total,
    out,
):
    """Build touched & dependent Go modules, run full-module test compilation, cross-GOOS vet, and light Go tests."""
    if not go_paths:
        return False

    all_modules = discover_worktree_go_modules(tree)
    if not all_modules:
        return False
    known_modules = set(all_modules)
    deleted_old_modules = set(base_go_mod_dirs) - known_modules

    touched_modules = set()
    direct_pkgs = {}
    api_changed_pkgs = {}
    for path in go_paths:
        mod_dir = find_enclosing_go_mod(path, known_modules)
        if mod_dir is None:
            old_mod = find_enclosing_go_mod(path, base_go_mod_dirs)
            if old_mod is not None:
                deleted_old_modules.add(old_mod)
            continue
        touched_modules.add(mod_dir)
        direct_pkgs.setdefault(mod_dir, set())
        api_changed_pkgs.setdefault(mod_dir, set())
        pkg_rel = find_owning_go_pkg_dir(tree, mod_dir, path)
        if pkg_rel is not None:
            direct_pkgs[mod_dir].add(pkg_rel)
            if path.endswith(".go") and not path.endswith("_test.go"):
                api_changed_pkgs[mod_dir].add(pkg_rel)

    deps_of, dependents_of, broken_replace_modules = build_module_replace_graph(
        tree, all_modules, deleted_old_modules=deleted_old_modules
    )
    touched_modules.update(broken_replace_modules)
    if not touched_modules:
        return False

    if shutil.which("go", path=base_env.get("PATH")) is None:
        raise VerifyError(
            f"merge verify: go is not on PATH; run merge-pr.sh where Go is installed "
            f"(or set {SKIP_ENV}=1 for an emergency bypass)"
        )

    ordered_modules = expand_and_order_modules(touched_modules, deps_of, dependents_of)
    for mod_dir in ordered_modules:
        direct_pkgs.setdefault(mod_dir, set())
        api_changed_pkgs.setdefault(mod_dir, set())

    heavy_pkgs = heavy_packages_in(tree)
    test_db_url = _load_test_database_url(base_env)
    go_env = build_sandbox_env(base_env, temp_dir, gocache_dir, go_paths_env, allow_proxy=False,
                               test_db_url=test_db_url)
    build_env = {k: v for k, v in go_env.items() if k != "PERSONA_TEST_DATABASE_URL"}
    vet_env = dict(build_env, GOFLAGS=_goflags_for_vet(build_env["GOFLAGS"]))
    cross_module_api_imports = set()
    base_tree_box = [None]

    for mod_dir in ordered_modules:
        mod_root = Path(tree) if mod_dir == "." else Path(tree) / mod_dir

        # 1. Production build for the whole module.
        remaining = deadline - time.monotonic()
        budget = min(build_timeout, remaining)
        started = time.monotonic()
        try:
            code, output, _ = run_bounded(["go", "build", "./..."], cwd=mod_root, timeout=budget, env=build_env,
                                          label=f"go build ./... in {mod_dir}")
        except TimeoutError:
            raise VerifyError(
                f"merge verify: go build ./... in {mod_dir} timed out after {budget:.0f}s; merge refused "
                f"(adjust {BUILD_TIMEOUT_ENV}/{TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1 for an emergency bypass)"
            ) from None
        if code != 0:
            log_path = save_failure_log(root, head_sha, f"go-build-{mod_dir}", output)
            if gfc.is_toolchain_mismatch(output):
                tail = f"\nfull log: {log_path}" if log_path else ""
                raise VerifyError(f"merge verify: Go toolchain mismatch in {mod_dir}:\n{output.strip()[-1500:]}{tail}")
            raise Refusal(format_go_build_failure(mod_dir, output, log_path=log_path))
        out(f"merge verify: go build ./... in {mod_dir} passed ({time.monotonic() - started:.1f}s)")

        # 1a. Full-module `go vet ./...` (MF-2: covers heavy packages and full analyzer set like lostcancel; no base exemption).
        remaining = deadline - time.monotonic()
        budget = min(build_timeout, remaining)
        started = time.monotonic()
        try:
            code, output, _ = run_bounded(["go", "vet", "./..."], cwd=mod_root, timeout=budget, env=vet_env,
                                          label=f"go vet ./... in {mod_dir}")
        except TimeoutError:
            raise VerifyError(
                f"merge verify: go vet ./... in {mod_dir} timed out after {budget:.0f}s; merge refused "
                f"(adjust {BUILD_TIMEOUT_ENV}/{TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1 for an emergency bypass)"
            ) from None
        if code != 0:
            log_path = save_failure_log(root, head_sha, f"go-vet-{mod_dir}", output)
            if gfc.is_toolchain_mismatch(output):
                tail = f"\nfull log: {log_path}" if log_path else ""
                raise VerifyError(f"merge verify: Go toolchain mismatch in {mod_dir}:\n{output.strip()[-1500:]}{tail}")
            vet_cmd = "go vet ./... (test compilation)" if _is_go_vet_test_compile_failure(output) else "go vet ./..."
            base_repro = base_sha if _vet_failure_reproduces_on_base(
                root, base_sha, mod_dir, output, vet_env, temp_dir, worktrees_to_clean, base_tree_box, deadline,
            ) else None
            raise Refusal(format_go_build_failure(
                mod_dir, output, cmd=vet_cmd, log_path=log_path, base_reproduced_sha=base_repro,
            ))
        out(f"merge verify: go vet ./... in {mod_dir} passed ({time.monotonic() - started:.1f}s)")

        # 1b. Conditional-build WASM binary check.
        if mod_dir == "server" and (mod_root / "cmd/password-wasm").is_dir():
            if any(p.startswith(("server/cmd/password-wasm/", "server/internal/passwordpake/")) for p in go_paths):
                remaining = deadline - time.monotonic()
                budget = min(build_timeout, remaining)
                wasm_env = dict(build_env, GOOS="js", GOARCH="wasm")
                started = time.monotonic()
                try:
                    code, output, _ = run_bounded(["go", "build", "./cmd/password-wasm"], cwd=mod_root, timeout=budget,
                                                  env=wasm_env, label="go build (js/wasm) ./cmd/password-wasm")
                except TimeoutError:
                    raise VerifyError(
                        f"merge verify: go build (js/wasm) ./cmd/password-wasm timed out after {budget:.0f}s; "
                        f"merge refused (adjust {BUILD_TIMEOUT_ENV}/{TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1)"
                    ) from None
                if code != 0:
                    log_path = save_failure_log(root, head_sha, "go-build-wasm", output)
                    raise Refusal(format_go_build_failure("server (js/wasm)", output,
                                                          cmd="go build ./cmd/password-wasm", log_path=log_path))
                out(f"merge verify: go build (js/wasm) ./cmd/password-wasm passed ({time.monotonic() - started:.1f}s)")

        # 2. Fail-closed `go list -test ./...` (resolves Imports, TestImports, XTestImports).
        remaining = deadline - time.monotonic()
        list_budget = min(DEFAULT_LIST_TIMEOUT, remaining)
        try:
            dir_to_import, import_to_rel, reverse_importers, pkg_imports = list_module_packages(
                root, head_sha, mod_dir, mod_root, build_env, list_budget
            )
        except TimeoutError:
            raise VerifyError(
                f"merge verify: go list in {mod_dir} timed out after {list_budget:.0f}s; merge refused "
                f"(adjust {TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1 for an emergency bypass)"
            ) from None

        mod_direct = direct_pkgs.get(mod_dir, set())
        mod_api = api_changed_pkgs.get(mod_dir, set())

        # 2a. Cross-GOOS vet: non-Windows targets for changed platform-specific files (A3/A3c), plus
        # GOOS=windows GOARCH=amd64 go vet over changed package groups and direct importers (P2-3/V3).
        cross_targets = detect_cross_goos_targets(tree, mod_dir, go_paths)
        explicit_win_pkgs = cross_targets.pop("windows", [])
        for target_goos, target_pkgs in cross_targets.items():
            remaining = deadline - time.monotonic()
            budget = min(build_timeout, remaining)
            cross_env = dict(vet_env, GOOS=target_goos, GOARCH="amd64")
            started = time.monotonic()
            try:
                code, output, _ = run_bounded(["go", "vet", *target_pkgs], cwd=mod_root, timeout=budget, env=cross_env,
                                              label=f"GOOS={target_goos} go vet in {mod_dir}")
            except TimeoutError:
                raise VerifyError(
                    f"merge verify: GOOS={target_goos} go vet in {mod_dir} timed out after {budget:.0f}s; "
                    f"merge refused (adjust {BUILD_TIMEOUT_ENV}/{TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1)"
                ) from None
            if code != 0:
                log_path = save_failure_log(root, head_sha, f"go-vet-{target_goos}-{mod_dir}", output)
                vet_cmd = (f"GOOS={target_goos} go vet (test compilation)"
                           if _is_go_vet_test_compile_failure(output) else f"GOOS={target_goos} go vet")
                base_repro = base_sha if _vet_failure_reproduces_on_base(
                    root, base_sha, mod_dir, output, cross_env, temp_dir, worktrees_to_clean, base_tree_box,
                    deadline, fallback_targets=target_pkgs,
                ) else None
                raise Refusal(format_go_build_failure(
                    f"{mod_dir} (GOOS={target_goos})", output, cmd=vet_cmd, log_path=log_path,
                    base_reproduced_sha=base_repro,
                ))
            out(f"merge verify: GOOS={target_goos} go vet ({len(target_pkgs)} pkg(s)) in {mod_dir} "
                f"passed ({time.monotonic() - started:.1f}s)")

        if _host_goos() != "windows":
            whole_mod, win_groups, win_exact = select_windows_vet_patterns(
                mod_dir, go_paths, mod_direct, mod_api, cross_module_api_imports,
                dir_to_import, import_to_rel, reverse_importers,
                explicit_windows_pkgs=explicit_win_pkgs,
            )
            remaining = deadline - time.monotonic()
            win_api_imports = {dir_to_import[p] for p in mod_api if p in dir_to_import} | cross_module_api_imports
            win_targets, win_skip_note = _resolve_windows_vet_targets(
                mod_dir, mod_root, vet_env, whole_mod, win_groups, win_exact,
                timeout=min(build_timeout, remaining), api_imports=win_api_imports, api_rel_pkgs=mod_api,
            )
            if win_skip_note:
                out(f"merge verify: {win_skip_note}")
            elif win_targets:
                remaining = deadline - time.monotonic()
                budget = min(build_timeout, remaining)
                win_env = dict(vet_env, GOOS="windows", GOARCH="amd64")
                started = time.monotonic()
                try:
                    code, output, _ = run_bounded(
                        ["go", "vet", *win_targets], cwd=mod_root, timeout=budget, env=win_env,
                        label=f"GOOS=windows go vet in {mod_dir}",
                    )
                except TimeoutError:
                    raise VerifyError(
                        f"merge verify: GOOS=windows go vet in {mod_dir} timed out after {budget:.0f}s; "
                        f"merge refused (adjust {BUILD_TIMEOUT_ENV}/{TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1)"
                    ) from None
                if code != 0:
                    log_path = save_failure_log(root, head_sha, f"go-vet-windows-{mod_dir}", output)
                    vet_cmd = ("GOOS=windows go vet (test compilation)"
                               if _is_go_vet_test_compile_failure(output) else "GOOS=windows go vet")
                    base_repro = base_sha if _vet_failure_reproduces_on_base(
                        root, base_sha, mod_dir, output, win_env, temp_dir, worktrees_to_clean, base_tree_box,
                        deadline, fallback_targets=win_targets,
                    ) else None
                    raise Refusal(format_go_build_failure(
                        f"{mod_dir} (GOOS=windows)", output, cmd=vet_cmd, log_path=log_path,
                        base_reproduced_sha=base_repro,
                    ))
                desc = "./..." if win_targets == ["./..."] else f"{len(win_targets)} pkg(s)"
                out(f"merge verify: GOOS=windows go vet ({desc}) in {mod_dir} "
                    f"passed ({time.monotonic() - started:.1f}s)")

        # 3. Full-module test compilation (covers transitive importers A1, go.mod-only A11, and heavy packages).
        remaining = deadline - time.monotonic()
        budget = min(build_timeout, remaining)
        compile_cmd = ["go", "test", "-vet=off", "-run=^$", f"-exec={_noop_exec_flag()}", "./..."]
        started = time.monotonic()
        try:
            code, output, _ = run_bounded(
                compile_cmd, cwd=mod_root, timeout=budget, env=build_env,
                label=f"full-module test compilation in {mod_dir}",
            )
        except TimeoutError:
            raise VerifyError(
                f"merge verify: full-module test compilation in {mod_dir} timed out after {budget:.0f}s; "
                f"merge refused (adjust {BUILD_TIMEOUT_ENV}/{TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1)"
            ) from None
        if code != 0:
            log_path = save_failure_log(root, head_sha, f"go-test-compile-{mod_dir}", output)
            if gfc.is_toolchain_mismatch(output):
                tail = f"\nfull log: {log_path}" if log_path else ""
                raise VerifyError(f"merge verify: Go toolchain mismatch in {mod_dir}:\n{output.strip()[-1500:]}{tail}")
            raise Refusal(format_go_test_failure(mod_dir, output, phase="go test (compile check)", log_path=log_path))
        out(f"merge verify: full-module test compilation in {mod_dir} passed ({time.monotonic() - started:.1f}s)")

        # 4. Select light packages to execute with `go test -count=1` (heavy server packages stay compile-only under lock).
        for p in mod_api:
            if p in dir_to_import:
                cross_module_api_imports.add(dir_to_import[p])

        selected, _, notes = select_packages_to_test(
            mod_direct, mod_api, cross_module_api_imports, dir_to_import, import_to_rel,
            reverse_importers, heavy_pkgs if mod_dir == "server" else frozenset(),
            max_per_pkg, max_total, exclude_direct_heavy=(mod_dir == "server"),
        )
        for note in notes:
            out(f"merge verify: {mod_dir}: {note}")

        if not selected:
            continue

        if not test_db_url and _uses_postgres_tests(selected, pkg_imports):
            out(f"merge verify: note: Postgres-backed tests in {mod_dir} were skipped "
                f"(no {DATABASE_FILE_ENV} configured)")

        remaining = deadline - time.monotonic()
        budget = min(test_timeout, remaining)
        go_timeout_s = max(1, int(budget) - 5) if budget > 10 else max(1, int(budget))
        # -json (#33612): packages and tests are attributed from go's own events, so lines a test prints cannot move
        # failures between packages or hide them; output keeps the non-verbose look for checks and messages.
        cmd = ["go", "test", "-count=1", "-json", f"-timeout={go_timeout_s}s", *selected]
        started = time.monotonic()
        try:
            code, raw_output, _ = run_bounded(
                cmd, cwd=mod_root, timeout=budget, env=fresh_test_env(go_env, temp_dir),
                label=f"go test in {mod_dir} ({', '.join(selected[:4])})",
            )
        except TimeoutError:
            pkg_preview = ", ".join(selected[:4]) + ("..." if len(selected) > 4 else "")
            raise VerifyError(
                f"merge verify: go test in {mod_dir} ({pkg_preview}) timed out after {budget:.0f}s; "
                f"merge refused (adjust {TEST_TIMEOUT_ENV}/{TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1 for an "
                f"emergency bypass)"
            ) from None

        if code != 0:
            merged_run = gfc.GoTestJSONRun(raw_output)
            output = merged_run.failure_text()
            log_path = save_failure_log(root, head_sha, f"go-test-{mod_dir}", merged_run.text)
            if gfc.is_timeout_panic(output):
                tail = f"\nfull log: {log_path}" if log_path else ""
                raise VerifyError(
                    f"merge verify: go test in {mod_dir} hit internal -timeout panic; merge refused "
                    f"(adjust {TEST_TIMEOUT_ENV}/{TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1){tail}"
                )
            if gfc.is_toolchain_mismatch(output):
                tail = f"\nfull log: {log_path}" if log_path else ""
                raise VerifyError(f"merge verify: Go toolchain mismatch in {mod_dir}:\n{output.strip()[-1500:]}{tail}")

            comparison = _compare_light_failures_on_base(
                root, base_sha, head_sha, tree, mod_dir, merged_run, import_to_rel,
                go_env, temp_dir, worktrees_to_clean, base_tree_box, deadline, out,
            )
            if comparison.all_ok:
                if comparison.base_owned:
                    summary = "; ".join(f"{pkg}: {', '.join(tests)}"
                                        for pkg, tests in sorted(comparison.base_owned.items()))
                    out(f"merge verify: BASE-EXISTING FAILURES in {mod_dir} "
                        f"(reproduced on base {base_sha[:10]}, not attributed to PR): {summary}")
                if comparison.flaky_passed:
                    out(format_flaky_summary(mod_dir, base_sha, comparison.flaky_passed, comparison.flaky_base_state))
            else:
                raise Refusal(format_go_test_failure(
                    mod_dir, output, log_path=log_path,
                    new_failures=comparison.new_failures, base_owned=comparison.base_owned, base_sha=base_sha,
                    unattributed_pkgs=comparison.unattributed_pkgs, details=comparison.details,
                    crashed=comparison.crashed,
                ))
        else:
            out(f"merge verify: go test ({len(selected)} pkg(s)) in {mod_dir} "
                f"passed ({time.monotonic() - started:.1f}s)")

    return True


def _snapshot_manifest(directory):
    """Return {rel_posix: [size, mtime_ns]} for regular files in directory (excluding .cache/.vite/.tmp)."""
    manifest = {}
    root_path = Path(directory)
    for dirpath, dirnames, filenames in os.walk(root_path):
        dirnames[:] = sorted(d for d in dirnames if d not in (".cache", ".vite", ".tmp"))
        base = Path(dirpath)
        for name in filenames:
            p = base / name
            if p.is_symlink():
                continue
            try:
                st = p.stat()
            except OSError:
                continue
            manifest[p.relative_to(root_path).as_posix()] = [st.st_size, st.st_mtime_ns]
    return manifest


def _make_files_readonly(directory):
    """Strip write bits on regular files inside cached node_modules so PR hardlinks cannot poison the cache."""
    for dirpath, dirnames, filenames in os.walk(directory):
        dirnames[:] = [d for d in dirnames if d not in (".cache", ".vite", ".tmp")]
        base = Path(dirpath)
        for name in filenames:
            p = base / name
            if p.is_symlink():
                continue
            try:
                mode = p.stat().st_mode
                os.chmod(p, mode & ~0o222)
            except OSError:
                pass


def _verify_cache_manifest(cache_dir, manifest_path):
    if not cache_dir.is_dir() or not manifest_path.is_file():
        return False
    try:
        expected = json.loads(manifest_path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return False
    if not isinstance(expected, dict):
        return False
    actual = _snapshot_manifest(cache_dir)
    return actual == expected


def _copy_node_modules_hardlink(src, dst, deadline=None):
    """Clone a cached node_modules snapshot into dst using hardlinks when possible (isolated .cache per worktree)."""
    def _link_or_copy(s, d):
        if deadline is not None and time.monotonic() > deadline:
            raise TimeoutError("web node_modules cache restore")
        try:
            os.link(s, d)
        except OSError:
            shutil.copy2(s, d)

    shutil.copytree(src, dst, symlinks=True, copy_function=_link_or_copy,
                    ignore=shutil.ignore_patterns(".cache", ".vite", ".tmp"))


def _prune_web_cache(cache_root, keep_name):
    try:
        entries = [p for p in Path(cache_root).iterdir() if p.is_dir() and not p.name.startswith(".tmp-")]
    except OSError:
        return
    entries.sort(key=lambda p: p.stat().st_mtime, reverse=True)
    kept = 0
    for entry in entries:
        if entry.name == keep_name or kept < MAX_WEB_CACHE_ENTRIES:
            kept += 1
            continue
        rmtree_force(entry)
        manifest = Path(cache_root) / f"{entry.name}.manifest.json"
        try:
            manifest.unlink(missing_ok=True)
        except OSError:
            pass


WEB_DEP_FIELDS = (
    "dependencies",
    "devDependencies",
    "optionalDependencies",
    "peerDependencies",
    "peerDependenciesMeta",
    "bundledDependencies",
    "bundleDependencies",
    "overrides",
    "workspaces",
    "engines",
    "packageManager",
)

WEB_INSTALL_SCRIPT_KEYS = (
    "preinstall",
    "install",
    "postinstall",
    "prepare",
    "preprepare",
    "postprepare",
)

_SRI_ALGORITHMS = {
    "sha512": hashlib.sha512,
    "sha384": hashlib.sha384,
    "sha256": hashlib.sha256,
    "sha1": hashlib.sha1,
}


def _collect_lock_file_entries(lock_data):
    """Return sorted [(resolved_rel, integrity_or_empty)] for every `file:` entry in package-lock.json."""
    entries = set()
    if not isinstance(lock_data, dict):
        return []
    packages = lock_data.get("packages")
    if isinstance(packages, dict):
        for meta in packages.values():
            if not isinstance(meta, dict):
                continue
            resolved = meta.get("resolved")
            if isinstance(resolved, str) and resolved.startswith("file:"):
                integrity = meta.get("integrity") if isinstance(meta.get("integrity"), str) else ""
                entries.add((resolved[len("file:"):], integrity))

    def _walk_deps(deps):
        if not isinstance(deps, dict):
            return
        for meta in deps.values():
            if not isinstance(meta, dict):
                continue
            for key in ("resolved", "version"):
                val = meta.get(key)
                if isinstance(val, str) and val.startswith("file:"):
                    integrity = meta.get("integrity") if isinstance(meta.get("integrity"), str) else ""
                    entries.add((val[len("file:"):], integrity))
                    break
            _walk_deps(meta.get("dependencies"))

    _walk_deps(lock_data.get("dependencies"))
    return sorted(entries)


def _resolve_lock_file_target(web_dir, rel_target):
    """Resolve a `file:` target relative to `web_dir`, returning None if it escapes the worktree root."""
    web_path = Path(web_dir).resolve()
    repo_root = web_path.parent
    try:
        target = (web_path / rel_target).resolve()
        target.relative_to(repo_root)
    except (OSError, ValueError):
        return None
    return target


def _verify_local_file_tarballs(web_dir, lock_file):
    """Verify SRI integrity of every `file:` tarball in package-lock.json (P3-2 / W6, W6b).

    Runs before cache restore and before `npm ci --prefer-offline` (which can otherwise silently reuse a stale
    tarball from npm's `_cacache` by old integrity hash instead of noticing the changed local file).
    """
    try:
        lock_data = json.loads(lock_file.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return
    for rel_target, integrity in _collect_lock_file_entries(lock_data):
        if not integrity:
            continue
        target = _resolve_lock_file_target(web_dir, rel_target)
        if target is None:
            raise Refusal(
                f"merge verify: web local dependency {rel_target!r} in package-lock.json points outside the repository"
            )
        if not target.is_file():
            if target.is_dir():
                continue
            raise Refusal(
                f"merge verify: web local dependency {rel_target!r} referenced by package-lock.json is missing"
            )
        tokens = [tok.strip() for tok in integrity.split() if "-" in tok]
        recognized = []
        for tok in tokens:
            algo, expected_b64 = tok.split("-", 1)
            hash_fn = _SRI_ALGORITHMS.get(algo.lower())
            if hash_fn is not None:
                recognized.append((algo.lower(), hash_fn, expected_b64))
        if not recognized:
            continue
        content = target.read_bytes()
        actual_digests = []
        matched = False
        for algo, hash_fn, expected_b64 in recognized:
            actual_b64 = base64.b64encode(hash_fn(content).digest()).decode("ascii")
            actual_digests.append(f"{algo}-{actual_b64}")
            if actual_b64 == expected_b64:
                matched = True
                break
        if not matched:
            raise Refusal(
                f"merge verify: web local tarball {rel_target} failed integrity check against package-lock.json "
                f"(EINTEGRITY: wanted {integrity}, got {actual_digests[0]})"
            )


def _web_dep_cache_key(web_dir, lock_file):
    """Hash package-lock.json, dependency-relevant package.json fields and install-lifecycle scripts,
    web/.npmrc, and every `file:` tarball's content (S-5 / P3-2: W5, W6, W6b)."""
    hasher = hashlib.sha256()
    lock_bytes = lock_file.read_bytes()
    hasher.update(lock_bytes)
    hasher.update(b"\0")
    pkg_json_path = Path(web_dir) / "package.json"
    if pkg_json_path.is_file():
        raw = pkg_json_path.read_bytes()
        try:
            data = json.loads(raw.decode("utf-8"))
        except (UnicodeDecodeError, ValueError):
            hasher.update(raw)
        else:
            if isinstance(data, dict):
                subset = {k: data[k] for k in WEB_DEP_FIELDS if k in data}
                scripts = data.get("scripts")
                if isinstance(scripts, dict):
                    install_scripts = {k: scripts[k] for k in WEB_INSTALL_SCRIPT_KEYS if k in scripts}
                    if install_scripts:
                        subset["__install_scripts__"] = install_scripts
                hasher.update(json.dumps(subset, sort_keys=True, separators=(",", ":")).encode("utf-8"))
            else:
                hasher.update(raw)
    hasher.update(b"\0")
    npmrc_path = Path(web_dir) / ".npmrc"
    if npmrc_path.is_file():
        hasher.update(b"npmrc:1\0")
        hasher.update(npmrc_path.read_bytes())
    else:
        hasher.update(b"npmrc:0\0")
    try:
        lock_data = json.loads(lock_bytes.decode("utf-8"))
    except (UnicodeDecodeError, ValueError):
        lock_data = None
    for rel_target, _ in _collect_lock_file_entries(lock_data):
        hasher.update(b"\0file:")
        hasher.update(rel_target.encode("utf-8"))
        hasher.update(b"\0")
        target = _resolve_lock_file_target(web_dir, rel_target)
        if target is None:
            hasher.update(b"outside")
        elif target.is_file():
            hasher.update(b"f:")
            hasher.update(hashlib.sha256(target.read_bytes()).digest())
        elif target.is_dir():
            hasher.update(b"d:")
            for dirpath, dirnames, filenames in os.walk(target):
                dirnames[:] = sorted(d for d in dirnames if d not in ("node_modules", ".git"))
                base = Path(dirpath)
                for fname in sorted(filenames):
                    fp = base / fname
                    if fp.is_symlink() or not fp.is_file():
                        continue
                    rel_f = fp.relative_to(target).as_posix()
                    hasher.update(rel_f.encode("utf-8"))
                    hasher.update(b":")
                    hasher.update(hashlib.sha256(fp.read_bytes()).digest())
        else:
            hasher.update(b"missing")
    return hasher.hexdigest()[:16]


def _lock_link_targets(lock_data):
    """Relative targets of local directory dependencies (`"link": true` entries) in a v2/v3 package-lock.json.

    npm records a `file:<directory>` dependency as a link whose `resolved` is the bare relative path (no `file:`
    prefix), so _collect_lock_file_entries does not see it.
    """
    packages = lock_data.get("packages") if isinstance(lock_data, dict) else None
    if not isinstance(packages, dict):
        return []
    targets = set()
    for meta in packages.values():
        if isinstance(meta, dict) and meta.get("link") is True and isinstance(meta.get("resolved"), str):
            resolved = meta["resolved"]
            targets.add(resolved[len("file:"):] if resolved.startswith("file:") else resolved)
    return sorted(targets)


def _web_install_inputs_changed(web_dir, changed_paths):
    """True when the PR changed web/package.json, web/package-lock.json, web/.npmrc, or a local dependency.

    Local dependencies are `file:` tarballs and linked `file:` directories. changed_paths is every repository path the
    PR changed, not only those under web/, because a local dependency can live anywhere in the repository.
    """
    changed = set(changed_paths or ())
    if changed & WEB_INSTALL_INPUT_FILES:
        return True
    lock_file = Path(web_dir) / "package-lock.json"
    try:
        lock_data = json.loads(lock_file.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return False
    repo_root = Path(web_dir).resolve().parent
    rel_targets = {rel_target for rel_target, _ in _collect_lock_file_entries(lock_data)}
    rel_targets.update(_lock_link_targets(lock_data))
    for rel_target in sorted(rel_targets):
        target = _resolve_lock_file_target(web_dir, rel_target)
        if target is None:
            continue
        rel = target.relative_to(repo_root).as_posix()
        if any(path == rel or path.startswith(rel + "/") for path in changed):
            return True
    return False


def _install_web_deps(root, head_sha, web_dir, web_cache_root, install_env, deadline, web_timeout, out,
                      changed_paths=()):
    """Install or restore web/node_modules; returns (cached_nm, manifest_path) if a shared cache was used."""
    lock_file = web_dir / "package-lock.json"
    nm_dir = web_dir / "node_modules"
    if not lock_file.is_file() or nm_dir.is_dir():
        return None, None
    _verify_local_file_tarballs(web_dir, lock_file)
    lock_sha = _web_dep_cache_key(web_dir, lock_file)
    cached_nm = (Path(web_cache_root) / lock_sha) if web_cache_root is not None else None
    manifest_path = (Path(web_cache_root) / f"{lock_sha}.manifest.json") if web_cache_root is not None else None

    if cached_nm is not None and cached_nm.is_dir():
        if _verify_cache_manifest(cached_nm, manifest_path):
            started = time.monotonic()
            try:
                _copy_node_modules_hardlink(cached_nm, nm_dir, deadline=deadline)
                out(f"merge verify: web node_modules restored from cache ({lock_sha}, {time.monotonic() - started:.1f}s)")
                return cached_nm, manifest_path
            except TimeoutError:
                rmtree_force(nm_dir)
                raise VerifyError(
                    f"merge verify: web node_modules cache restore timed out; merge refused "
                    f"(adjust {TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1)"
                ) from None
            except OSError:
                rmtree_force(nm_dir)
        else:
            out(f"merge verify: web node_modules cache ({lock_sha}) failed integrity check; rebuilding")
            rmtree_force(cached_nm)
            try:
                manifest_path.unlink(missing_ok=True)
            except OSError:
                pass

    remaining = deadline - time.monotonic()
    budget = min(web_timeout, remaining)
    started = time.monotonic()
    try:
        code, output, _ = run_bounded(
            ["npm", "ci", "--prefer-offline", "--no-audit", "--no-fund"],
            cwd=web_dir, timeout=budget, env=install_env, label="npm ci in web",
        )
    except TimeoutError:
        raise VerifyError(
            f"merge verify: npm ci in web timed out after {budget:.0f}s; merge refused "
            f"(adjust {WEB_TIMEOUT_ENV}/{TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1 for an emergency bypass)"
        ) from None
    if code != 0:
        log_path = save_failure_log(root, head_sha, "web-npm-ci", output)
        tail = f"\nfull log: {log_path}" if log_path else ""
        msg = "merge verify: npm ci in web failed:\n" + "\n".join(output.splitlines()[-25:]) + tail
        if NPM_LOCK_ERROR_RE.search(output):
            raise Refusal(msg)
        if NPM_LIFECYCLE_ERROR_RE.search(output):
            if _web_install_inputs_changed(web_dir, changed_paths):
                raise Refusal(msg)
            raise VerifyError(
                msg + "\nnote: a dependency install script failed although the PR did not change web/package.json, "
                "web/package-lock.json, web/.npmrc, or a vendored dependency; treated as an infrastructure failure"
            )
        raise VerifyError(msg)
    out(f"merge verify: web npm ci passed ({time.monotonic() - started:.1f}s)")

    if cached_nm is not None and not cached_nm.exists() and nm_dir.is_dir():
        staging = Path(web_cache_root) / f".tmp-{lock_sha}-{os.getpid()}"
        try:
            rmtree_force(staging)
            shutil.copytree(nm_dir, staging, symlinks=True,
                            ignore=shutil.ignore_patterns(".cache", ".vite", ".tmp"))
            _make_files_readonly(staging)
            manifest_data = _snapshot_manifest(staging)
            try:
                staging.replace(cached_nm)
                manifest_path.write_text(json.dumps(manifest_data, sort_keys=True) + "\n", encoding="utf-8")
            except OSError:
                rmtree_force(staging)
            _prune_web_cache(web_cache_root, lock_sha)
        except OSError:
            rmtree_force(staging)
    return None, None


def _split_and_steps(script_text):
    """Split a simple `cmd1 && cmd2 && ...` package.json script into argv lists, or None if shell syntax is used."""
    if not script_text or not script_text.strip():
        return []
    if any(tok in script_text for tok in ("|", ";", ">", "<", "`", "$(", "\n")):
        return None
    parts = [part.strip() for part in script_text.split("&&")]
    if not parts or any(not p for p in parts):
        return None
    argv_list = []
    for part in parts:
        try:
            argv = shlex.split(part)
        except ValueError:
            return None
        if not argv:
            return None
        argv_list.append(argv)
    return argv_list


def _is_privacy_step(argv):
    joined = " ".join(argv)
    return (
        argv == ["npm", "run", "check:privacy"]
        or "privacy_check.py" in joined
    )


def _is_typecheck_step(argv):
    return (
        len(argv) >= 2
        and argv[0] == "node"
        and argv[1].replace("\\", "/").endswith("scripts/typecheck.mjs")
    )


def verify_web(root, head_sha, tree, web_paths, base_env, temp_dir, gocache_dir, go_paths_env,
               deadline, web_timeout, out, changed_paths=None):
    """Run web dependency install, prebuild (minus check:privacy), typecheck, build, and postbuild.

    changed_paths (every path the PR changed; defaults to web_paths) decides whether an install-script failure is the
    PR's (it changed an install input, possibly a `file:` dependency outside web/) or the host's.
    """
    if not web_paths:
        return False
    web_dir = Path(tree) / "web"
    pkg_json_path = web_dir / "package.json"
    if not pkg_json_path.is_file():
        return False

    if shutil.which("npm", path=base_env.get("PATH")) is None or shutil.which("node", path=base_env.get("PATH")) is None:
        raise VerifyError(
            f"merge verify: npm/node is not on PATH; run merge-pr.sh where Node is installed "
            f"(or set {SKIP_ENV}=1 for an emergency bypass)"
        )

    try:
        pkg_data = json.loads(pkg_json_path.read_text(encoding="utf-8"))
    except (OSError, ValueError) as error:
        raise VerifyError(f"merge verify: could not read web/package.json: {error}") from None
    scripts = pkg_data.get("scripts") if isinstance(pkg_data.get("scripts"), dict) else {}

    npm_cache = resolve_host_npm_cache(root, base_env)
    install_env = build_sandbox_env(base_env, temp_dir, gocache_dir, go_paths_env, allow_proxy=True,
                                    npm_cache=npm_cache)
    web_env = build_sandbox_env(base_env, temp_dir, gocache_dir, go_paths_env, allow_proxy=False,
                                npm_cache=npm_cache)
    web_cache_root = resolve_web_cache_root(root, base_env)
    cached_nm, manifest_path = _install_web_deps(
        root, head_sha, web_dir, web_cache_root, install_env, deadline, web_timeout, out,
        changed_paths=web_paths if changed_paths is None else changed_paths,
    )

    bin_dir = web_dir / "node_modules/.bin"
    build_env = dict(web_env)
    if bin_dir.is_dir():
        build_env["PATH"] = str(bin_dir) + os.pathsep + build_env.get("PATH", "")

    try:
        prebuild_raw = str(scripts.get("prebuild", ""))
        build_raw = str(scripts.get("build", ""))
        postbuild_raw = str(scripts.get("postbuild", ""))
        skip_privacy_prebuild = "check:privacy" in prebuild_raw

        prebuild_steps = _split_and_steps(prebuild_raw) if skip_privacy_prebuild else None
        build_steps = _split_and_steps(build_raw) if skip_privacy_prebuild else None
        postbuild_steps = _split_and_steps(postbuild_raw) if skip_privacy_prebuild else None
        use_parsed_lifecycle = (
            skip_privacy_prebuild
            and prebuild_steps is not None
            and build_steps is not None
            and postbuild_steps is not None
        )

        # 1. Run all prebuild steps except check:privacy (before typecheck, matching `npm run build`).
        if use_parsed_lifecycle:
            filtered_prebuild = [argv for argv in prebuild_steps if not _is_privacy_step(argv)]
            for argv in filtered_prebuild:
                step_name = " ".join(argv[:4])
                if "pake:build" in step_name and shutil.which("go", path=base_env.get("PATH")) is None:
                    raise VerifyError(
                        f"merge verify: go is not on PATH (needed by web pake:build); run merge-pr.sh where Go is "
                        f"installed (or set {SKIP_ENV}=1 for an emergency bypass)"
                    )
                remaining = deadline - time.monotonic()
                budget = min(web_timeout, remaining)
                started = time.monotonic()
                try:
                    code, output, _ = run_bounded(argv, cwd=web_dir, timeout=budget, env=build_env,
                                                  label=f"web prebuild ({step_name})")
                except TimeoutError:
                    raise VerifyError(
                        f"merge verify: web prebuild ({step_name}) timed out after {budget:.0f}s; merge refused "
                        f"(adjust {WEB_TIMEOUT_ENV}/{TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1)"
                    ) from None
                if code != 0:
                    log_path = save_failure_log(root, head_sha, f"web-prebuild-{step_name}", output)
                    raise Refusal(format_web_build_failure(f"prebuild: {step_name}", output, log_path=log_path))
                out(f"merge verify: web prebuild ({step_name}) passed ({time.monotonic() - started:.1f}s)")

        # 2. npm run typecheck
        ran_typecheck = False
        if "typecheck" in scripts:
            remaining = deadline - time.monotonic()
            budget = min(web_timeout, remaining)
            started = time.monotonic()
            try:
                code, output, _ = run_bounded(["npm", "run", "typecheck"], cwd=web_dir, timeout=budget, env=web_env,
                                              label="npm run typecheck in web")
            except TimeoutError:
                raise VerifyError(
                    f"merge verify: npm run typecheck in web timed out after {budget:.0f}s; merge refused "
                    f"(adjust {WEB_TIMEOUT_ENV}/{TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1 for an emergency bypass)"
                ) from None
            if code != 0:
                log_path = save_failure_log(root, head_sha, "web-typecheck", output)
                raise Refusal(format_web_typecheck_failure(output, log_path=log_path))
            ran_typecheck = True
            out(f"merge verify: web npm run typecheck passed ({time.monotonic() - started:.1f}s)")

        # 3. Web build (+ postbuild)
        if "build" in scripts:
            if use_parsed_lifecycle:
                steps = [argv for argv in build_steps if not (ran_typecheck and _is_typecheck_step(argv))]
                steps.extend(postbuild_steps)
                started = time.monotonic()
                for argv in steps:
                    step_name = " ".join(argv[:4])
                    remaining = deadline - time.monotonic()
                    budget = min(web_timeout, remaining)
                    try:
                        code, output, _ = run_bounded(argv, cwd=web_dir, timeout=budget, env=build_env,
                                                      label=f"web build ({step_name})")
                    except TimeoutError:
                        raise VerifyError(
                            f"merge verify: web build ({step_name}) timed out after {budget:.0f}s; merge refused "
                            f"(adjust {WEB_TIMEOUT_ENV}/{TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1)"
                        ) from None
                    if code != 0:
                        log_path = save_failure_log(root, head_sha, f"web-build-{step_name}", output)
                        raise Refusal(format_web_build_failure(step_name, output, log_path=log_path))
                out(f"merge verify: web build passed ({time.monotonic() - started:.1f}s)")
            else:
                remaining = deadline - time.monotonic()
                budget = min(web_timeout, remaining)
                started = time.monotonic()
                try:
                    code, output, _ = run_bounded(["npm", "run", "build"], cwd=web_dir, timeout=budget, env=web_env,
                                                  label="npm run build in web")
                except TimeoutError:
                    raise VerifyError(
                        f"merge verify: npm run build in web timed out after {budget:.0f}s; merge refused "
                        f"(adjust {WEB_TIMEOUT_ENV}/{TOTAL_TIMEOUT_ENV} or set {SKIP_ENV}=1)"
                    ) from None
                if code != 0:
                    log_path = save_failure_log(root, head_sha, "web-build", output)
                    raise Refusal(format_web_build_failure("npm run build", output, log_path=log_path))
                out(f"merge verify: web npm run build passed ({time.monotonic() - started:.1f}s)")
    finally:
        # Verify the hardlinked cache was not tampered with by PR build scripts (A7).
        if cached_nm is not None and manifest_path is not None:
            if not _verify_cache_manifest(cached_nm, manifest_path):
                print("merge verify: warning: web node_modules cache was modified during build; invalidating cache",
                      file=sys.stderr)
                rmtree_force(cached_nm)
                try:
                    manifest_path.unlink(missing_ok=True)
                except OSError:
                    pass

    return True


def _temp_parent_dir(base_env):
    """Match server_test_env.py:231: use /tmp on POSIX unless PERSONA_MERGE_VERIFY_TMPDIR overrides it.

    Resolves symlinks (nit 4) so tests comparing /proc/<pid>/fd paths against TMPDIR match the real path,
    and warns when a POSIX resolved override exceeds 40 bytes (P3-5: unix socket 108-byte sun_path limit).
    """
    override = (base_env.get(TMPDIR_ENV) or "").strip()
    if override:
        resolved = Path(override).expanduser().resolve()
        resolved.mkdir(parents=True, exist_ok=True)
        resolved_str = str(resolved)
        path_bytes = len(resolved_str.encode("utf-8"))
        if not WINDOWS and path_bytes > TMPDIR_MAX_RECOMMENDED_BYTES:
            print(
                f"merge verify: warning: resolved {TMPDIR_ENV} ({resolved_str}, {path_bytes} bytes) exceeds "
                f"{TMPDIR_MAX_RECOMMENDED_BYTES} bytes; Go tests creating unix sockets under TMPDIR may hit "
                f"the 108-byte sun_path limit (use a shorter path such as /home/<user>/mv)",
                file=sys.stderr,
            )
        return resolved_str
    if not WINDOWS and os.path.isdir("/tmp"):
        return str(Path("/tmp").resolve())
    return None


def check(root, base, head, out=print):
    """Run pre-merge build/test verification on head merged onto base."""
    root = Path(root).resolve()
    base_env = dict(os.environ)
    build_timeout = env_positive_float(BUILD_TIMEOUT_ENV, DEFAULT_BUILD_TIMEOUT)
    test_timeout = env_positive_float(TEST_TIMEOUT_ENV, DEFAULT_TEST_TIMEOUT)
    web_timeout = env_positive_float(WEB_TIMEOUT_ENV, DEFAULT_WEB_TIMEOUT)
    total_timeout = env_positive_float(TOTAL_TIMEOUT_ENV, DEFAULT_TOTAL_TIMEOUT)
    max_per_pkg = env_nonneg_int(MAX_IMPORTERS_ENV, DEFAULT_MAX_REVERSE_IMPORTERS)
    max_total = env_nonneg_int(MAX_TOTAL_IMPORTERS_ENV, DEFAULT_MAX_TOTAL_IMPORTERS)

    started_at = time.monotonic()
    # Reserve CLEANUP_RESERVE_SECONDS for cleanup when total_timeout allows, so pr_watch never SIGKILLs mid-cleanup.
    work_budget = max(1.0, total_timeout - CLEANUP_RESERVE_SECONDS) if total_timeout > 60 else total_timeout
    deadline = started_at + work_budget
    temp_parent = _temp_parent_dir(base_env)

    # Sweep stale merge-verify-* worktrees under persona-pr-merge.lock before starting.
    sweep_stale_worktrees(root, temp_parent, timeout=min(30.0, max(5.0, deadline - time.monotonic())))

    base_sha = git(root, "rev-parse", "--verify", "--end-of-options", f"{base}^{{commit}}",
                   timeout=min(DEFAULT_GIT_TIMEOUT, deadline - time.monotonic())).stdout.strip()
    head_sha = git(root, "rev-parse", "--verify", "--end-of-options", f"{head}^{{commit}}",
                   timeout=min(DEFAULT_GIT_TIMEOUT, deadline - time.monotonic())).stdout.strip()
    paths = changed_paths(root, base_sha, head_sha, timeout=min(DEFAULT_GIT_TIMEOUT, deadline - time.monotonic()))
    if not paths:
        out("merge verify: the PR changes no files; skipped")
        return

    all_go_mod_dirs, base_go_mod_dirs, has_web_pkg = discover_repo_manifests(
        root, (base_sha, head_sha), timeout=min(DEFAULT_GIT_TIMEOUT, deadline - time.monotonic())
    )
    go_paths = [p for p in paths if is_go_candidate(p, all_go_mod_dirs)] if all_go_mod_dirs else []
    web_paths = [p for p in paths if is_web_path(p)] if has_web_pkg else []
    if not go_paths and not web_paths:
        out("merge verify: the PR changes no Go or web files; skipped")
        return
    # Documentation-only changes never build. Gate this only after deciding verification is needed, so a controlled
    # host does not refuse a PR that has nothing to compile or typecheck.
    enforce_controlled_ci_host(base_env)

    temp_dir = None
    worktrees_to_clean = []
    prev_umask = None
    if not WINDOWS:
        prev_umask = os.umask(0o022)
        os.umask(prev_umask | 0o022)
    try:
        temp_dir = Path(tempfile.mkdtemp(prefix="merge-verify-", dir=temp_parent))
        _OWNER_META_STATE["path"] = temp_dir / ".owner.json"
        _OWNER_META_STATE["root"] = str(root)
        _OWNER_META_STATE["pid"] = os.getpid()
        _write_owner_meta()
        gocache_dir = resolve_persistent_gocache(root, temp_dir, base_env)
        go_paths_env = resolve_host_go_paths(base_env, timeout=min(30.0, max(5.0, deadline - time.monotonic())))
        tree = temp_dir / "tree"
        git(root, "worktree", "add", "-q", "--detach", str(tree), base_sha,
            timeout=min(DEFAULT_GIT_TIMEOUT, deadline - time.monotonic()))
        worktrees_to_clean.append(tree)
        merged = git(
            tree,
            "-c", "user.name=merge-pr",
            "-c", "user.email=merge-pr@example.com",
            "-c", "commit.gpgSign=false",
            "-c", "tag.gpgSign=false",
            "-c", "merge.verifySignatures=false",
            "merge", "-q", "--no-edit", "--no-verify", "--no-gpg-sign", head_sha,
            timeout=min(DEFAULT_GIT_TIMEOUT, deadline - time.monotonic()),
            check=False,
        )
        if merged.returncode != 0:
            unmerged = git(tree, "ls-files", "-u", check=False, timeout=30).stdout.strip()
            if unmerged:
                conflicts = sorted({line.split("\t", 1)[1] for line in unmerged.splitlines() if "\t" in line})
                preview = ", ".join(conflicts[:10])
                extra = f" ({preview})" if preview else ""
                raise Refusal(
                    f"merge verify: the PR does not merge cleanly onto the base{extra}; "
                    f"merge origin/main into it first"
                )
            detail = (merged.stderr or merged.stdout).strip()
            raise VerifyError(f"merge verify: git merge failed: {detail}")

        ran_go = verify_go(
            root, base_sha, head_sha, tree, go_paths, base_go_mod_dirs, base_env, temp_dir,
            gocache_dir, go_paths_env, worktrees_to_clean, deadline, build_timeout, test_timeout,
            max_per_pkg, max_total, out,
        )
        ran_web = verify_web(
            root, head_sha, tree, web_paths, base_env, temp_dir, gocache_dir, go_paths_env,
            deadline, web_timeout, out, changed_paths=paths,
        )
        if not ran_go and not ran_web:
            out("merge verify: no Go module or web package found for changed files; skipped")
    finally:
        _OWNER_META_STATE["path"] = None
        _OWNER_META_STATE["root"] = None
        _OWNER_META_STATE["pid"] = None
        cleanup_worktrees_and_temp(root, worktrees_to_clean, temp_dir)
        if prev_umask is not None:
            os.umask(prev_umask)


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--root", default=str(Path(__file__).resolve().parents[2]))
    parser.add_argument("--base", required=True)
    parser.add_argument("--head", required=True)
    args = parser.parse_args(argv)
    if not WINDOWS:
        def _handle_sigterm(signum, _frame):
            # Immediately SIGKILL active child process groups so cleanup finishes well inside pr_watch's stop grace.
            for proc in list(_ACTIVE_PROCS):
                terminate_process_group(proc, immediate_kill=True)
            raise SystemExit(128 + signum)
        signal.signal(signal.SIGTERM, _handle_sigterm)
        signal.signal(signal.SIGINT, _handle_sigterm)
    try:
        check(args.root, args.base, args.head)
    except Refusal as error:
        print(str(error), file=sys.stderr)
        return 1
    except VerifyError as error:
        print(str(error), file=sys.stderr)
        return 2
    except Exception:
        # S-4: Unexpected runtime/environment exceptions (e.g. ENOSPC, EACCES on mkdtemp) are infrastructure errors
        # (exit 2), never code refusals (exit 1 -> merge-pr.sh exit 3).
        traceback.print_exc(file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())

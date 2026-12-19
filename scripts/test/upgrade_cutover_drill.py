#!/usr/bin/env python3
"""Rehearse a real Hub, Manager and Node upgrade in a disposable Linux sandbox."""

import argparse
import base64
from contextlib import contextmanager, suppress
from datetime import datetime, timezone
from functools import partial
import gzip
import hashlib
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import platform
import re
import secrets
import shlex
import shutil
import signal
import socket
import stat
import subprocess
import sys
import tempfile
import threading
import time
import traceback
import urllib.error
import urllib.parse
import urllib.request

if __name__ == "__main__":
    sys.dont_write_bytecode = True

from server_test_env import PROXY_VARIABLES, clean_environment

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent.parent
FIXTURE = HERE / "testdata/upgrade_cutover_drill"
WEBDEV_HELPER = Path("server/internal/update/webdev.py")
# The parent of #19911, before personad could fence writes by database generation.
LEGACY_REVISION = "32c1e23dd28bfcb3558960190800c81f199568cf"
SCENARIOS = ("normal", "fresh-install", "controlled", "pre-commit-rollback", "post-commit-restore",
             "legacy-backup", "plain-packages", "release-confirm-restart", "dev-confirm-restart")
DATABASES = {"hub": "hub", "hub_manager": "manager", "external": "manager"}
COMPANIONS = ("persona-hub", "persona-manager")
POLICY = {"format": 1, "hub_from_generation": 3, "manager_from_generation": 3,
          "config": [{"path": "token", "warning": True}]}
UPDATE = "/api/v1/hub/update"
READ_SETTINGS = "/api/v1/read-settings"
PREVIOUS = "v0.16.0"
INSTALL_COMMAND = 'curl -fsSL "$bridge/install.sh" | PERSONA_DL="$bridge" sh -s -- --hub'
HISTORY = (PREVIOUS, "v0.17.0", "v0.18.0")
HTTP = urllib.request.build_opener(urllib.request.ProxyHandler({}))


class DrillError(Exception):
    """A drill assertion or prerequisite failed."""


def parse_args(argv):
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--scenario", choices=("all", *SCENARIOS, "history", "client-compat"), default="all",
                        help="history builds all stable tags since v0.16.0 and the bridge. client-compat is opt-in: requires v0.16.0, npm ci in web/ and Chromium (CHROME_BIN); "
                             "waits for the real 15-minute confirmation expiry and Watchdog rollback")
    parser.add_argument("--from-bin", type=Path, help="trusted predecessor personad release binary")
    parser.add_argument("--to-bin", type=Path,
                        help="trusted candidate for the selected scenario (controlled release candidate for all)")
    parser.add_argument("--keep-on-fail", action="store_true", help="keep private sandbox files after a failed run")
    args = parser.parse_args(argv)
    if args.scenario == "history" and (args.from_bin or args.to_bin):
        parser.error("history requires the actual tagged sources and the current checkout")
    if args.scenario == "client-compat" and args.to_bin:
        parser.error("client-compat builds its own protocol-2 candidate")
    return args


def emit(**record):
    print(json.dumps(record), flush=True)


@contextmanager
def timing(phase, **labels):
    start = time.monotonic()
    status = "FAIL"
    try:
        yield
        status = "PASS"
    finally:
        emit(phase=phase, seconds=round(time.monotonic() - start, 3), status=status, **labels)


def require(condition, label):
    if not condition:
        raise DrillError(label)


def require_go_pass(output, tests):
    passed = set(re.findall(r"^\s*--- PASS: (\S+) ", output, re.MULTILINE))
    require(output.splitlines()[-1:] == ["PASS"], "Go verification did not finish with PASS")
    require("--- SKIP:" not in output, "Go verification skipped a test")
    missing = set(tests) - passed
    require(not missing, "missing Go verification: " + ", ".join(sorted(missing)))


def check(condition, label):
    require(condition, label)
    emit(assertion=label, status="PASS")


@contextmanager
def block_web_cleanup(directory):
    mode = stat.S_IMODE(directory.stat().st_mode)
    # The installer renames the Web directory, so keep a handle to restore access.
    fd = os.open(directory, os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fchmod(fd, 0)
        yield
    finally:
        os.fchmod(fd, mode)
        os.close(fd)


def stop_process(process):
    if process.poll() is not None:
        return
    with suppress(ProcessLookupError):
        os.killpg(process.pid, signal.SIGTERM)
    try:
        process.wait(timeout=5)
    except subprocess.TimeoutExpired:
        with suppress(ProcessLookupError):
            os.killpg(process.pid, signal.SIGKILL)
        process.wait(timeout=5)


def finish_command(process, timeout):
    try:
        return process.wait(timeout=timeout)
    finally:
        stop_process(process)


def write_json(path, value):
    with path.open("w", encoding="utf-8") as out:
        json.dump(value, out)


def read_json(path):
    return json.loads(path.read_text(encoding="utf-8"))


def digest(path):
    with path.open("rb") as source:
        return hashlib.file_digest(source, "sha256").hexdigest()


def copy_program(source, target):
    target.parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(source, target)
    target.chmod(0o700)


def start(command, log, *, cwd, env, stdout=None, stdin=None):
    with log.open("ab") as out:
        return subprocess.Popen(command, cwd=cwd, env=env, start_new_session=True,
                                stdin=subprocess.DEVNULL if stdin is None else stdin,
                                stdout=out if stdout is None else stdout, stderr=out)


def command(args, log, *, cwd, env, timeout=30, capture=False):
    with tempfile.TemporaryFile(dir=log.parent) as output:
        process = start(args, log, cwd=cwd, env=env, stdout=output if capture else None)
        status = finish_command(process, timeout)
        if capture:
            output.seek(0)
            raw = output.read()
            if status:
                with log.open("ab") as out:
                    out.write(raw)
        require(status == 0, f"{log.stem} exited with status {status}")
        return raw.decode() if capture else None


def overlay(root, *, client=False):
    # Replace complete declarations. Keep validation, planning, authorization
    # and the historical Hub transform identical to the production build.
    internal = ROOT / "server/internal"
    if client:
        files = {"proto/features_protocol.go": FIXTURE / "protocol.go"}
    else:
        policy = root / "hub-preflight.json"
        write_json(policy, POLICY)
        files = {
            "upgrade/hub-preflight.json": policy,
            "upgrade/hub_registry.go": FIXTURE / "migration.go",
            "db/migration_window.go": FIXTURE / "window.go",
            "db/migration_step_catalog.go": FIXTURE / "steps.go",
            "hub/cutover_drill_packages.go": FIXTURE / "packages.go",
        }
        for part in ("hub", "manager"):
            base = f"db/migrations/{part}/"
            files[base + "20990101000000_upgrade_drill_layout.sql"] = FIXTURE / "target.sql"
            files[base + "20990101000001_drill_tail.sql"] = FIXTURE / "tail.sql"
    result = root / ("client-overlay.json" if client else "overlay.json")
    write_json(result, {"Replace": {str(internal / name): str(path) for name, path in files.items()}})
    return result


def build_metadata(version, build, commit):
    return {"version": version, "build": int(build), "commit": commit}


def platform_name():
    return {"x86_64": "linux-amd64", "aarch64": "linux-arm64"}[platform.machine()]


def bridge_notes(version):
    doc = (ROOT / "docs/operations/hub-update.md").read_text()
    opening = doc.split("<!-- bridge-notes-start -->")[1].split("<!-- bridge-notes-end -->")[0]
    return (opening.replace(" <!-- i18n-ignore -->", "").replace("**", "").replace("`", "")
            .replace("vX.Y.Z", version).strip())


def release_manifest(root, run, role, build, *, notes=""):
    directory = root / (role + "-release")
    directory.mkdir()
    archive = directory / f"personad-{platform_name()}.gz"
    binary = root / role
    with binary.open("rb") as source, gzip.open(archive, "wb", compresslevel=1) as target:
        shutil.copyfileobj(source, target)
    manifest = directory / "latest.json"
    run("manifest-" + role, [binary, "release", "manifest", "--dir", directory, "--out", manifest,
                             "--version", build["version"], "--build", str(build["build"]),
                             "--commit", build["commit"], "--notes", notes], timeout=120)
    run("verify-" + role, [binary, "release", "verify", "--dir", directory], timeout=120)
    declaration = json.loads(run("export-" + role, [binary, "hub", "preflight", "--export"], capture=True))
    published = read_json(manifest)
    require(published.get("notes", "") == notes, "release preserved the bridge instructions")
    require(all(published.get(key) == declaration[key] for key in
                ("protocol", "min_client_protocol", "min_app_build", "hub_preflight")), "release and candidate differ")
    (directory / "SHA256SUMS").write_text(f"{digest(archive)}  {archive.name}\n")
    return declaration


def local_binary(run, binary):
    import pwd

    profile_homes = {Path.home(), Path(pwd.getpwuid(os.getuid()).pw_dir)}
    runtime_roots = [home / name for home in profile_homes for name in (".persona", ".jarvis")]
    runtime_roots.extend(Path(os.environ[key]).expanduser() for key in ("PERSONA_HOME", "JARVIS_HOME")
                         if os.environ.get(key))
    require(not any(binary.is_relative_to(path.resolve()) for path in runtime_roots),
            "copy release binaries out of any live Persona home before using them")
    record = json.loads(run("binary-metadata", ["go", "version", "-m", "-json", binary], capture=True))
    require(record["Path"] == "github.com/nwverse/persona/server/cmd/personad", "expected a personad binary")
    settings = {item["Key"]: item["Value"] for item in record["Settings"]}
    commit = next((flag.removeprefix("main.commit=") for flag in shlex.split(settings.get("-ldflags", ""))
                   if flag.startswith("main.commit=")), settings.get("vcs.revision", ""))
    require(re.fullmatch(r"[0-9a-f]{40}", commit), "supplied personad needs an embedded source commit")
    return {"commit": commit}


def prepare(root, args, scenarios):
    host = os.environ
    env = clean_environment(host)
    # Resolve build caches before moving HOME. Only the compiler uses those
    # paths and the caller's network route for fetching Go dependencies.
    env.update({key: value for key, value in host.items() if key.upper() in PROXY_VARIABLES})

    def run(name, argv, *, cwd=ROOT / "server", **kwargs):
        return command(argv, root / (name + ".log"), cwd=cwd, env=env, **kwargs)

    def build_binary(kind, build, *, cwd=ROOT / "server", extra=(), program="personad"):
        flags = " ".join(["-s -w -X main.channel=release",
                          *(f"-X main.{key}={value}" for key, value in build.items())])
        run("build-" + kind, ["go", "build", "-trimpath", *extra, "-ldflags", flags,
                             "-o", root / kind, "./cmd/" + program], cwd=cwd, timeout=600)

    caches = json.loads(run("go-env", ["go", "env", "-json", "GOCACHE", "GOMODCACHE", "GOPATH"], capture=True))
    build_home = root / "build-home"
    build_home.mkdir()
    env.update(caches, HOME=str(build_home), TMPDIR=str(root), GOTMPDIR=str(root), GOFLAGS="", GOWORK="off",
               CGO_ENABLED="0")
    commit = run("source-commit", ["git", "-C", ROOT, "rev-parse", "HEAD"], capture=True).strip()
    client = "client-compat" in scenarios
    history = "history" in scenarios
    run("runtime-packages", ["go", "generate", "./internal/runtimepkg"], timeout=120)
    supplied = {}
    for role, binary in (("from", args.from_bin), ("to", args.to_bin)):
        if binary is not None:
            path = binary.resolve(strict=True)
            supplied[role] = (path, local_binary(run, path))
    variants = {"old": build_metadata("v0.0.1", 200001010000, commit)}
    if "normal" in scenarios:
        variants["normal"] = build_metadata("v0.0.2", 209901010000, commit)
    if client:
        previous = run("release-commit", ["git", "-C", ROOT, "rev-parse", PREVIOUS + "^{commit}"], capture=True).strip()
        if "from" in supplied:
            require(supplied["from"][1]["commit"] == previous, "--from-bin must be built from " + PREVIOUS)
        variants["old"] = build_metadata(PREVIOUS, 202612010000, previous)
        variants["bridge"] = build_metadata("v0.17.0", 209901010000, commit)
        variants["compat"] = build_metadata("v0.18.0", 209901010002, commit)
        client_overlay = overlay(root, client=True)
        dev_commit = hashlib.sha1((FIXTURE / "protocol.go").read_bytes()).hexdigest()
        variants["web-compat"] = build_metadata(f"web-dev-{dev_commit[:12]}-209901010001", 209901010001, dev_commit)
    if any(scenario not in ("normal", "dev-confirm-restart", "client-compat") for scenario in scenarios):
        variants["controlled"] = build_metadata("v0.0.2", 209901010000, commit)
    if "controlled" in scenarios:
        variants["successor"] = build_metadata("v0.0.3", 209901010002, commit)
    if "dev-confirm-restart" in scenarios:
        number = 209901010001
        variants["development"] = build_metadata(f"web-dev-{commit[:12]}-{number}", number, commit)
        shutil.copyfile(ROOT / WEBDEV_HELPER, root / "webdev.py")
    if history:
        awk = Path(shutil.which("awk") or "").resolve(strict=True)
        require(awk.is_file() and awk.is_relative_to("/usr"), "install awk under /usr")
        manager = ROOT / "server/internal/db/migrations/manager"
        latest = max(int(path.name.split("_")[0]) for path in manager.glob("*.sql"))
        write_json(root / "installer.json", {"awk": str(awk), "manager_version": latest})
        run("installer", [sys.executable, ROOT / "scripts/persona_identity.py", "--render-installer",
                          ROOT / "scripts/deploy/install.sh", root / "install.sh",
                          "https://github.com/nwverse/persona/releases/latest/download"])
        variants = {}
        for i, tag in enumerate(HISTORY):
            revision = run("tag", ["git", "-C", ROOT, "rev-parse", "refs/tags/" + tag + "^{commit}"],
                           capture=True).strip()
            variants[tag] = build_metadata(tag, 202612010000 + i, revision)
        variants["old"] = build_metadata("v0.19.0", 209901010000, commit)
        variants["controlled"] = build_metadata("v0.20.0", 209901010001, commit)
        for package in ("db", "managerupdate"):
            run("compile-" + package, ["go", "test", "-trimpath", "-c", "-o", root / (package + ".test"),
                                       "./internal/" + package], timeout=600)
    policy_overlay = None
    for kind, build in variants.items():
        with timing("prepare_binary", binary=kind):
            source = supplied.get("from" if kind == "old" else "to")
            if source and kind != "successor" and (kind in ("old", "controlled") or args.scenario != "all"):
                copy_program(source[0], root / kind)
                variants[kind] = source[1]
            elif (client and kind == "old") or kind in HISTORY:
                with tempfile.TemporaryDirectory(dir=root) as temporary:
                    archive = Path(temporary) / "source.tar"
                    run("archive-previous", ["git", "-C", ROOT, "archive", "--output", archive, build["commit"],
                                             "server", "sdk/go", "integrations"], timeout=120)
                    run("extract-previous", ["tar", "-xf", archive], cwd=temporary, timeout=120)
                    server = Path(temporary) / "server"
                    run("previous-packages", ["go", "generate", "./internal/runtimepkg"], cwd=server, timeout=120)
                    build_binary(kind, build, cwd=server)
                    if history:
                        # Give the existing release-row tests exactly this tag's ordinary file set.
                        files = sorted((server / "internal/db/migrations").glob("*/*.sql"))
                        (root / f"release-{kind}-migrations.txt").write_text(
                            "".join(str(path.relative_to(temporary)) + "\n" for path in files))
            else:
                extra = []
                if kind in ("compat", "web-compat"):
                    extra = ["-overlay", client_overlay]
                if kind in ("controlled", "development", "successor"):
                    policy_overlay = policy_overlay or overlay(root)
                    extra = ["-overlay", policy_overlay]
                build_binary(kind, build, extra=extra)
    if history:
        bridge = release_manifest(root, run, "old", variants["old"], notes=bridge_notes(variants["old"]["version"]))
        check(bridge["hub_preflight"] == {"format": 1} and bridge["min_client_protocol"] == 0,
              "verified expand-only Bridge release")
    if client:
        for program in (*COMPANIONS, "persona-node"):
            build_binary("web-compat-" + program, variants["web-compat"], extra=("-overlay", client_overlay),
                         program=program)
        with timing("verify_release_contracts"):
            for role, minimum in (("bridge", 0), ("compat", 2)):
                declaration = release_manifest(root, run, role, variants[role])
                check(declaration["min_client_protocol"] == minimum, f"{role}: compiled client floor {minimum}")
        shutil.copyfile(ROOT / f"server/internal/compatprobe/testdata/wire-corpus-{PREVIOUS}.json", root / "wire.json")
        env["PLAYWRIGHT_BROWSERS_PATH"] = host.get("PLAYWRIGHT_BROWSERS_PATH", str(Path.home() / ".cache/ms-playwright"))
        browser = run("build-tab", ["node", "--input-type=module", "-e", (FIXTURE / "build-tab.mjs").read_text(),
                                     root, FIXTURE], cwd=ROOT / "web", capture=True, timeout=120).strip()
        chrome = Path(host.get("CHROME_BIN", browser))
        require(chrome.is_file(), "install Playwright Chromium or set CHROME_BIN")
        write_json(root / "chrome.json", str(chrome.resolve()))
        copy_program(shutil.which("node"), root / "node")
        shutil.copytree(ROOT / "web/node_modules/playwright-core", root / "node_modules/playwright-core")
        shutil.copyfile(FIXTURE / "tab.mjs", root / "tab.mjs")
    if "controlled" in scenarios and not supplied:
        for role in ("old", "controlled", "successor"):
            for program in COMPANIONS:
                extra = () if role == "old" else ("-overlay", policy_overlay)
                with timing("prepare_binary", binary=f"{role}-{program}"):
                    build_binary(f"{role}-{program}", variants[role], extra=extra, program=program)
    if "legacy-backup" in scenarios:
        variants["legacy"] = build_metadata("v0.0.0", 199901010000, LEGACY_REVISION)
        with timing("prepare_binary", binary="legacy"), tempfile.TemporaryDirectory(dir=root) as temporary:
            source = Path(temporary)
            archive = source / "source.tar"
            run("archive-legacy", ["git", "-C", ROOT, "archive", "--output", archive, LEGACY_REVISION,
                                   "server", "sdk/go", "integrations"], timeout=120)
            run("extract-legacy", ["tar", "-xf", archive], cwd=source, timeout=120)
            run("legacy-packages", ["go", "generate", "./internal/runtimepkg"], cwd=source / "server", timeout=120)
            build_binary("legacy", variants["legacy"], cwd=source / "server")
            shutil.copyfile(source / WEBDEV_HELPER, root / "legacy-webdev.py")
    if any(scenario in ("controlled", "plain-packages", "client-compat", "history") for scenario in scenarios):
        run("build-ws-observer", ["go", "build", "-trimpath", "-buildvcs=false", "-o", root / "watch",
                                  FIXTURE / "watch.go"], timeout=120)
    pg_bin = Path(run("pg-config", ["pg_config", "--bindir"], capture=True).strip()).resolve()
    require(pg_bin.is_relative_to("/usr") and (pg_bin / "initdb").is_file(),
            "install PostgreSQL server and client tools under /usr")
    write_json(root / "builds.json", {"pg_bin": str(pg_bin), "built_predecessor": "from" not in supplied, **variants})


def namespace(root, scenario):
    # The allowlisted mounts contain the toolchain and the generated sandbox.
    # The caller's home, service sockets and network routes are unreachable.
    command = ["bwrap", "--unshare-user", "--unshare-net", "--unshare-pid", "--unshare-ipc",
               "--unshare-uts", "--hostname", "upgrade-drill", "--die-with-parent", "--new-session"]
    for path in ("/usr", "/bin", "/sbin", "/lib", "/lib64"):
        if Path(path).is_dir():
            command.extend(["--ro-bind", path, path])
    if scenario == "client-compat":
        chrome = Path(read_json(root / "chrome.json"))
        command.extend(["--ro-bind", chrome.parent, "/browser"])
    return [*command, "--proc", "/proc", "--dev", "/dev", "--dir", "/run",
            "--ro-bind", root / "etc", "/etc", "--bind", root, root, "--ro-bind", HERE, "/drill",
            "--chdir", root, "--clearenv", "--setenv", "PYTHONPATH", "/drill", "/usr/bin/python3", "-B",
            "-c", "import upgrade_cutover_drill as drill; drill.sandbox_main()", root, scenario]


def execute(root, args):
    require(sys.platform == "linux" and os.getuid() != 0 and shutil.which("bwrap"),
            "run as a non-root Linux user with bubblewrap installed")
    scenarios = SCENARIOS if args.scenario == "all" else (args.scenario,)
    (root / "etc").mkdir()
    (root / "etc/passwd").write_text(f"drill:x:{os.getuid()}:{os.getgid()}:Upgrade drill:{root}:/bin/sh\n")
    (root / "etc/group").write_text(f"drill:x:{os.getgid()}:\n")
    # The Web backup helper discovers libpq through the system library cache.
    library_cache = Path("/etc/ld.so.cache")
    if library_cache.is_file():
        shutil.copyfile(library_cache, root / "etc/ld.so.cache")
    with timing("build"):
        prepare(root, args, scenarios)
    for scenario in scenarios:
        with timing("scenario", scenario=scenario):
            run_sandbox(root, scenario)


def run_sandbox(root, scenario):
    process = start(namespace(root, scenario), root / (scenario + ".log"), cwd=root,
                    env=clean_environment(os.environ), stdout=sys.stdout)
    timeout = {"client-compat": 1800, "history": 600}.get(scenario, 240)
    require(finish_command(process, timeout) == 0, "isolated scenario failed")


def free_port():
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        return listener.getsockname()[1]


def wait(label, probe, timeout=60):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        try:
            if result := probe():
                return result
        except (OSError, urllib.error.URLError):
            pass
        time.sleep(0.1)
    raise DrillError("timed out waiting for " + label)


class ReleaseHandler(SimpleHTTPRequestHandler):
    def log_message(self, message, *args):
        pass

    def do_GET(self):
        if self.path.startswith("/standalone-manager-origin/"):
            with self.server.origin_lock:
                self.server.origin_requests += 1
            self.path = self.path.removeprefix("/standalone-manager-origin")
        if self.path.startswith("/package-origin/"):
            self.path = self.path.removeprefix("/package-origin")
        super().do_GET()


@contextmanager
def publish(directory):
    handler = partial(ReleaseHandler, directory=directory)
    with ThreadingHTTPServer(("127.0.0.1", 0), handler) as server:
        server.origin_requests = 0
        server.origin_lock = threading.Lock()
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        try:
            yield f"http://127.0.0.1:{server.server_port}", server
        finally:
            server.shutdown()
            worker.join()


def confirmation_history(records, build):
    # finishConfirmation refreshes the layer summary from the live fleet
    # on retry. The original result, timestamps and all other fields must survive.
    return [{key: value for key, value in row.items() if key != "layers"}
            for row in records if row["to_build"] == build]


def public_event(event, private):
    raw = json.dumps(event, ensure_ascii=False)
    return (event.get("redacted") is True and all(value not in raw for value in private)
            and re.search(r"(?i)postgres(?:ql)?://|(?:^|[\s\x22])/(?!/)[\w.~-]", raw) is None)


def warning(view, names):
    status = view.get("upgrade") or {}
    rows = status.get("affected_clients", [])
    require(status.get("risk") == "client_compat_warning" and status.get("newly_incompatible_count") == len(names)
            and len(rows) == len(names) and {row["name"] for row in rows} == set(names)
            and all(row["platform"] == "android" and row["version"] == "1.4.7" and row["build"] == "147"
                    and not row["previously_incompatible"] for row in rows)
            and view.get("confirm_client_compat"), "expected authorized client warning and exact device inventory")
    return view["confirm_client_compat"]


def rejection(frames, build):
    return (len(frames) == 3 and frames[0] == {"type": "hello", "build": build["build"],
            "server_version": build["version"], "protocol": 1, "min_client_protocol": 2, "min_app_build": 0}
            and frames[1].get("type") == "error" and frames[1].get("code") == "app_too_old"
            and frames[2] == {"close": 1008})


class Lab:
    def __init__(self, root, directory, scenario, source, *, external_fault=False):
        self.root, self.directory, self.scenario, self.source = root, directory, scenario, source
        self.builds = read_json(root / "builds.json")
        self.previous = "old"
        self.candidate = {"normal": "normal", "dev-confirm-restart": "development",
                          "client-compat": "bridge"}.get(scenario, "controlled")
        self.controlled = self.candidate != "normal"
        self.publisher_packages = scenario in ("controlled", "pre-commit-rollback", "post-commit-restore")
        self.companions = COMPANIONS if scenario == "controlled" and (root / "old-persona-hub").is_file() else ()
        self.platform = platform_name()
        self.pg_bin = Path(self.builds["pg_bin"])
        self.password, self.token = secrets.token_hex(24), secrets.token_hex(24)
        self.home = directory / "hub"
        self.manager = directory / "manager"
        self.hub_bin = self.home / "bin/personad"
        self.manager_bin = self.manager / "bin/personad"
        self.node_bin = directory / "node/personad"
        self.packages = self.hub_bin.parent / "nodes"
        self.attempt = self.home / "controlled-upgrade/attempt.json"
        self.pending = self.home / "update/pending.json"
        self.adopting = self.home / "update/development/adopting.json"
        self.dumps = directory / "dumps.log"
        self.health_port = free_port()
        self.pg_port = free_port()
        self.url = f"http://127.0.0.1:{self.health_port}"
        self.processes = []
        tmp = directory / "tmp"
        tmp.mkdir()
        tools = directory / "tools"
        tools.mkdir()
        copy_program(FIXTURE / "pg_dump", tools / "pg_dump")
        self.env = {"HOME": str(self.home), "PERSONA_HOME": str(self.home), "TMPDIR": str(tmp),
                    "PATH": f"{tools}:{self.pg_bin}:/usr/bin:/bin", "LC_ALL": "C",
                    "DRILL_PG_BIN": str(self.pg_bin), "DRILL_DUMPS": str(self.dumps), "GOMAXPROCS": "4"}
        self.manager_env = dict(self.env, HOME=str(self.manager), PERSONA_HOME=str(self.manager))
        if scenario == "client-compat":
            self.env.update(DRILL_BUILD_ROOT=str(root), DRILL_PLATFORM=self.platform)
        if scenario == "post-commit-restore":
            if external_fault:
                self.manager_env["CUTOVER_DRILL_FAIL_DATABASE"] = "external"
            else:
                self.env["CUTOVER_DRILL_FAIL_DATABASE"] = "hub_manager"

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        for process in reversed(self.processes):
            stop_process(process)

    def spawn(self, label, argv, env=None):
        process = start(argv, self.directory / (label + ".log"), cwd=self.directory, env=env or self.env)
        self.processes.append(process)
        return process

    def run(self, label, argv, *, env=None, capture=False, timeout=30):
        return command(argv, self.directory / (label + ".log"), cwd=self.directory,
                       env=env or self.env, capture=capture, timeout=timeout)

    def identity(self, role):
        build = self.builds[role]
        version, detail = self.run("identity", [self.root / role, "version", "-v"], capture=True).splitlines()
        matched = re.fullmatch(r"channel release, build (\d{12})", detail)
        require(matched and re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._+-]*", version), "expected a release build identity")
        return build_metadata(version, matched[1], build["commit"])

    def sql(self, database, statement):
        env = dict(self.env, PGHOST="127.0.0.1", PGPORT=str(self.pg_port), PGUSER="drill",
                   PGPASSWORD=self.password, PGSSLMODE="disable", PGDATABASE=database, PGCONNECT_TIMEOUT="3")
        return self.run("sql", ["psql", "-XAtw", "--set=ON_ERROR_STOP=1", "-c", statement], env=env, capture=True).strip()

    def dsn(self, database):
        return f"postgres://drill:{self.password}@127.0.0.1:{self.pg_port}/{database}?sslmode=disable&passfile="

    def api(self, path, payload=None, *, method=None, protocol=None, expect=None, raw=False):
        data = None if payload is None else json.dumps(payload).encode()
        headers = {"Authorization": "Bearer " + self.token, "Content-Type": "application/json", "Accept-Language": "en"}
        if self.scenario == "client-compat":
            headers.update({"X-Persona-Client-Protocol": str(protocol or 2), "X-Persona-Min-Hub-Protocol": "1",
                            "X-Persona-Client": "web/1"})
            if path == "/api/v1/assistant":
                headers["X-Persona-Manager"] = "assistant"
        request = urllib.request.Request(self.url + path, data=data, method=method, headers=headers)
        try:
            timeout = 40 if self.scenario == "client-compat" else 12
            with HTTP.open(request, timeout=timeout if payload is not None else 2) as response:
                require(expect is None, f"expected refusal for {path}")
                return response.read() if raw else json.load(response)
        except urllib.error.HTTPError as error:
            if error.code == expect:
                with error:
                    return json.load(error)
            with error, (self.directory / "http.log").open("ab") as log:
                log.write(error.read() + b"\n")
            raise

    def start_hub(self):
        self.hub_process = self.spawn("hub", [self.hub_bin, "hub", "run"])

    def start_builtin(self):
        return self.spawn("builtin", [self.hub_bin, "assistant"], dict(self.env, PERSONA_ASSISTANT_DEPLOY="service"))

    def slot_pid(self):
        log = (self.directory / "hub.log").read_text()
        return int(re.findall(r"hub edge: slot [ab] started .* pid (\d+)\)", log)[-1])

    def start_manager(self):
        self.manager_process = self.spawn("manager", [self.manager_bin, "manager", "run", "--dir", self.manager],
                                          self.manager_env)

    def hub_ready(self, build):
        result = self.api("/api/v1/health")
        return (all(result.get(key) == value for key, value in build.items())
                and result.get("update", {}).get("confirmed") is True)

    def manager_ready(self, manager_id, build):
        rows = self.api("/api/v1/managers")["managers"]
        return any(m["id"] == manager_id and m["online"] and m.get("version") == build["version"] for m in rows)

    def connected(self, hub, manager):
        wait("confirmed Hub", lambda: self.hub_ready(hub))
        wait("built-in Manager hello", lambda: self.manager_ready("assistant", hub))
        wait("external Manager hello", lambda: self.manager_ready(self.manager_id, manager))

        def node_ready():
            rows = self.api("/api/v1/machines")["machines"]
            return any(m["id"] == "drill-node" and m["online"] and m.get("node_version") == hub["version"] for m in rows)

        wait("resident Node hello", node_ready)
        check(digest(self.node_bin) == digest(self.root / (self.previous if hub == self.old else self.candidate)),
              "Hub, both Managers and resident Node report the expected builds")

    def boot(self, *, fresh=False):
        self.old, self.new = self.identity(self.previous), self.identity(self.candidate)
        require(self.new["build"] > self.old["build"] and self.new["version"] != self.old["version"],
                "candidate needs a newer build and a different version")
        initial = self.candidate if fresh else self.previous
        for path in (self.hub_bin, self.manager_bin, self.node_bin):
            copy_program(self.root / initial, path)
        for name in self.companions:
            copy_program(self.root / f"{initial}-{name}", self.hub_bin.with_name(name))
        # The local stdio relay reaches the resident socket, using a separate
        # executable so the Hub's exclusive-program cutover check can pass.
        (self.hub_bin.parent / "persona-node").symlink_to(self.node_bin)
        if self.publisher_packages:
            empty = self.directory / "packages/previous"
            empty.mkdir(parents=True)
            self.packages.symlink_to(empty)
        else:
            self.packages.mkdir()
        (self.home / "secret.key").write_bytes(secrets.token_bytes(32))
        pwfile = self.directory / "pg-password"
        pwfile.write_text(self.password + "\n")
        pgdata = self.directory / "pg"
        self.run("initdb", [self.pg_bin / "initdb", "-D", pgdata, "-U", "drill", "--auth=scram-sha-256",
                            "--pwfile", pwfile, "--no-locale", "--encoding=UTF8"])
        self.spawn("postgres", [self.pg_bin / "postgres", "-D", pgdata, "-h", "127.0.0.1",
                                "-p", str(self.pg_port), "-k", "", "-c", "log_connections=on"])
        wait("PostgreSQL readiness", lambda: subprocess.run(
            [self.pg_bin / "pg_isready", "-h", "127.0.0.1", "-p", str(self.pg_port), "-U", "drill"],
            env=self.env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=3).returncode == 0)
        self.sql("postgres", "CREATE DATABASE hub")
        self.sql("postgres", "CREATE DATABASE external")
        manager_conf = self.home / "managers/assistant/manager.json"
        manager_conf.parent.mkdir(parents=True)
        write_json(manager_conf, {"database_location": "hub_server"})
        self.hub_config = {
            "listen": f"127.0.0.1:{self.health_port}", "public_url": self.url, "token": self.token,
            "database_url": self.dsn("hub"), "update": {"url": self.source}, "auto_update_nodes": True,
            "machines": [{"id": "drill-node", "kind": "local", "name": "Drill node",
                          "herdr_autostart": False, "botmux": False, "usage_windows": False,
                          "codex_discovery": False, "claude_global_hooks": False}],
        }
        if self.scenario == "plain-packages":
            self.hub_config["node_packages"] = {"url": self.source + "/package-origin"}
        if self.scenario == "release-confirm-restart":
            self.hub_config["assistant"] = {"mode": "service"}
        write_json(self.home / "hub.json", self.hub_config)
        self.spawn("node", [self.node_bin, "node", "--attach", "--supervised"])
        wait("resident Node socket", (self.home / "node-attach.sock").exists)
        self.start_hub()
        starting_build = self.new if fresh else self.old
        wait("initial Hub", lambda: self.hub_ready(starting_build))
        if self.scenario == "release-confirm-restart":
            code = self.run("builtin-code", [self.hub_bin, "hub", "manager-code"], capture=True).splitlines()[0]
            self.run("builtin-join", [self.hub_bin, "manager", "join", "--builtin", self.url],
                     env=dict(self.env, PERSONA_MANAGER_CODE=code))
            self.builtin = self.start_builtin()
        self.api(UPDATE + "/settings", {"auto": False}, method="PUT")
        invite = self.api("/api/v1/managers", {"name": "Drill external Manager"})
        self.manager_id = invite["manager"]["id"]
        self.run("manager-join", [self.manager_bin, "manager", "join", self.url, invite["code"],
                                  "--dir", self.manager, "--database-url", self.dsn("external")], env=self.manager_env)
        self.start_manager()
        self.connected(starting_build, starting_build)
        if not fresh:
            for database in DATABASES:
                self.sql(database, "CREATE TABLE upgrade_drill_entries (id int PRIMARY KEY, body text NOT NULL)")
                self.sql(database, f"INSERT INTO upgrade_drill_entries VALUES (1, '{database}-first')")
        if self.scenario == "controlled":
            self.sql("hub", """INSERT INTO web_bundle_reviews VALUES
                ('receipt','owner','manager','install','ext','page','activation','digest','static','[]','','job',
                 'machine','session','run','PASS','ok','[]','',now());
                INSERT INTO web_bundle_grants VALUES ('active','owner','manager','install','ext','page',
                 'activation','digest','receipt','device','revision',now(),NULL);
                INSERT INTO web_bundle_consents VALUES ('owner','manager','install','ext','disabled',NULL,NULL,now())""")

    def release(self, directory, *, successor=False):
        name = self.platform
        role = "successor" if successor else self.candidate
        build = self.identity(role) if successor else self.new
        binary = self.root / role
        version = directory / build["version"]
        if self.scenario == "client-compat" or (self.scenario == "history" and role == "old"):
            staged = self.root / (role + "-release")
            version.mkdir()
            if self.scenario == "history":
                os.link(self.root / "install.sh", version / "install.sh")
            for artifact in staged.iterdir():
                os.link(artifact, version / ("manifest.json" if artifact.name == "latest.json" else artifact.name))
                os.link(artifact, directory / "next")
                (directory / "next").replace(directory / artifact.name)
            return build
        version.mkdir()
        artifacts = {}

        def add_artifact(program, source):
            filename = f"{program}-{name}.gz"
            archive = version / filename
            with source.open("rb") as inp, gzip.open(archive, "wb", compresslevel=1) as out:
                shutil.copyfileobj(inp, out)
            artifacts[filename] = source
            return {"name": filename, "size": archive.stat().st_size,
                    "sha256": digest(archive), "binary_sha256": digest(source)}

        manifest = dict(build, released=datetime.now(timezone.utc).isoformat(),
                        protocol=self.api("/api/v1/health")["protocol"], files={name: add_artifact("personad", binary)})
        exported = self.run("export", [binary, "hub", "preflight", "--export"], capture=True)
        manifest["hub_preflight"] = json.loads(exported)["hub_preflight"]
        if self.controlled:
            require(manifest["hub_preflight"] == POLICY, "controlled policy matches the compiled candidate")
        if self.companions:
            manifest["programs"] = {program: {name: add_artifact(program, self.root / f"{role}-{program}")}
                                    for program in self.companions}
        sums = []
        for filename in artifacts:
            archive = version / filename
            staged = directory / (filename + ".new")
            os.link(archive, staged)
            staged.replace(directory / filename)
            sums.append(f"{digest(archive)}  {filename}\n")
        (directory / "sums.next").write_text("".join(sums))
        (directory / "sums.next").replace(directory / "SHA256SUMS")
        write_json(version / "manifest.json", manifest)
        os.link(version / "manifest.json", directory / "latest.next")
        (directory / "latest.next").replace(directory / "latest.json")
        if self.publisher_packages and not successor:
            # The existing private publisher path retains the complete
            # release manifest, including the Manager's cutover declaration.
            self.published = self.directory / "packages/candidate"
            self.published.mkdir()
            write_json(self.published / "manifest.json", manifest)
            for filename, source in artifacts.items():
                os.link(source, self.published / filename.removesuffix(".gz"))
        return build

    def activate_packages(self):
        wait("confirmed Hub before publication", lambda: self.hub_ready(self.new))
        pending = self.packages.with_name("nodes-next")
        pending.symlink_to(self.published)
        pending.replace(self.packages)

    def check_release(self, build=None):
        response = self.api(UPDATE + "/check", {})
        latest = response.get("latest") or {}
        require(latest.get("build") == (build or self.new)["build"] and latest.get("newer"), "local release selected")
        if self.scenario == "history" and not self.controlled:
            notes = read_json(self.root / "old-release/latest.json")["notes"]
            check(notes and latest.get("notes") == notes, "old Hub exposes the bilingual bridge instructions")
        findings = (response.get("upgrade") or {}).get("checks") or []
        if self.controlled:
            check([(item["category"], item["severity"]) for item in findings] == [("config", "warning")],
                  "verified candidate preflight emitted the synthetic configuration warning")
        else:
            check(not response.get("upgrade"), "local release has no controlled declaration")

    def seed_last_rows(self):
        for database in DATABASES:
            self.sql(database, f"INSERT INTO upgrade_drill_entries VALUES (2, '{database}-last') ON CONFLICT DO NOTHING")

    def update(self):
        self.seed_last_rows()
        self.api(UPDATE, {"now": True})

    def save_program_backup(self, role, build):
        # The real snapshot helper captures a stopped, disposable installation.
        # Applying it later must consume only the program, never this database.
        runtime = self.directory / "saved-install"
        runtime.mkdir()
        self.sql("postgres", "CREATE DATABASE saved_install")
        write_json(runtime / "hub.json", {"database_url": self.dsn("saved_install")})
        store = self.home / "update/development-backups"
        result = self.directory / "saved-backup.json"
        request = {
            "operation": "backup", "result": str(result), "runtime": str(runtime),
            "config": {"backup": {"builtin": True, "directory": str(store)}},
            "candidate": {"commit": self.old["commit"]}, "platform": self.platform,
            "executables": {"personad": str(self.root / role)},
            "from_version": build["version"], "from_commit": build["commit"], "from_build": build["build"],
        }
        helper = "legacy-webdev.py" if role == "legacy" else "webdev.py"
        if role == "development":
            request["from_hub_preflight"] = POLICY
        request_path = self.directory / "snapshot-request.json"
        write_json(request_path, request)
        with request_path.open("rb") as source:
            process = start([sys.executable, self.root / helper], self.directory / "make-backup.log",
                            cwd=self.directory, env=self.env, stdin=source)
            require(finish_command(process, 30) == 0, "saved program backup creation succeeded")
        backup_id = read_json(result)["id"]
        manifest = read_json(store / backup_id / "manifest.json")
        require(manifest["programs"]["personad"]["sha256"] == digest(self.root / role),
                "saved program checksum matches the built binary")
        if role == "legacy":
            check("hub_preflight" not in manifest, "the historical snapshot helper saved a program without a declaration")
        return backup_id

    def apply_backup(self, backup_id):
        self.api(UPDATE + "/settings", {"source": "web-dev", "auto": False}, method="PUT")
        versions = self.api(UPDATE + "/backups")["backups"]
        require(any(version["id"] == backup_id for version in versions), "saved version listed by Web development")
        self.api(UPDATE + "/backups/" + backup_id + "/apply", method="POST")

    def snapshots(self, home):
        return sorted((home / "controlled-upgrade/backups").glob("snapshot-*/manifest.json"))

    def verify_archive(self, home, databases):
        manifests = self.snapshots(home)
        require(len(manifests) == 1, "one complete controlled archive per installation")
        path = manifests[0]
        require(stat.S_IMODE(path.stat().st_mode) == 0o600 and stat.S_IMODE(path.parent.stat().st_mode) == 0o700,
                "private manifest and archive directory")
        manifest = read_json(path)
        require(manifest["format"] == 1 and manifest["from_version"] == self.old["version"]
                and manifest["to_version"] == self.new["version"] and manifest["next_steps"], "archive versions and steps")
        programs = {program["target"]: program.get("path") for program in manifest["programs"]}
        expected_targets = {str(self.manager_bin): True} if home == self.manager else {
            str(self.hub_bin): True,
            **{str(self.hub_bin.with_name(name)): name in self.companions for name in COMPANIONS},
        }
        require({target: bool(member) for target, member in programs.items()} == expected_targets,
                "manifest pairs every predecessor program with its restore target")
        program_members = {member for member in programs.values() if member}
        files = set()
        for item in manifest["files"]:
            member = path.parent / item["path"]
            require(member.resolve().is_relative_to(path.parent) and member.is_file(), "archive member path")
            info = member.stat()
            mode = 0o700 if item["path"] in program_members else 0o600
            require(stat.S_IMODE(info.st_mode) == item["mode"] == mode and info.st_size == item["size"]
                    and digest(member) == item["sha256"], "private archive member and matching checksum")
            files.add(item["path"])
        require(program_members <= files and all(
            digest(path.parent / member) == digest(self.fleet_program("old", Path(target).name))
            for target, member in programs.items() if member), "snapshot programs match the bootable predecessor")
        expected = {}
        for database in databases:
            identity = self.sql(database, "SELECT system_identifier::text || '/' || current_database() FROM pg_control_system()")
            expected[identity] = DATABASES[database]
        actual = {entry["identity"]: entry["part"] for entry in manifest["databases"]}
        require(actual == expected and len(manifest["databases"]) == len(expected), "only affected database identities dumped")
        for entry in manifest["databases"]:
            require((entry["from_generation"], entry["to_generation"]) == (1, 4) and entry["connection"] in files
                    and entry["dump"] in files, "database transition and private connection and archive")
            rows = self.run("dump-data", ["pg_restore", "--data-only", "--table=upgrade_drill_entries",
                                         "--file=-", path.parent / entry["dump"]], capture=True)
            database = entry["identity"].split("/")[-1]
            require(f"1\t{database}-first\n2\t{database}-last\n" in rows, "dump contains both predecessor rows")
        return path.parent, manifest

    def verify_target_layout(self, database):
        layout = self.sql(database, """
            SELECT table_name, column_name, data_type, is_nullable FROM information_schema.columns
            WHERE table_schema = current_schema()
              AND table_name IN ('upgrade_drill_headers', 'upgrade_drill_bodies', 'upgrade_drill_entries')
            ORDER BY table_name, ordinal_position""")
        constraints = self.sql(database, """
            SELECT conrelid::regclass::text, pg_get_constraintdef(oid) FROM pg_constraint
            WHERE conrelid IN ('upgrade_drill_headers'::regclass, 'upgrade_drill_bodies'::regclass)
              AND contype IN ('p', 'f')
            ORDER BY 1, 2""")
        require(layout == "upgrade_drill_bodies|id|integer|NO\nupgrade_drill_bodies|body|text|NO\n"
                "upgrade_drill_headers|id|integer|NO" and constraints ==
                "upgrade_drill_bodies|FOREIGN KEY (id) REFERENCES upgrade_drill_headers(id)\n"
                "upgrade_drill_bodies|PRIMARY KEY (id)\nupgrade_drill_headers|PRIMARY KEY (id)",
                "target split-table layout in " + database)

    def ledger(self, database):
        return self.sql(database, """SELECT part, version, name, applied_at FROM schema_migrations
            ORDER BY part, version, name""")

    def receipts(self, database, generation, *, fresh=False):
        track = DATABASES[database]
        first = "retire-web-bundle-reviews" if track == "hub" else "prepare-drill-entries"
        units = (first, "split-drill-entries", "index-drill-bodies")[:generation - 1]
        rows = self.sql(database, """SELECT part, version, name FROM schema_migrations
            WHERE version < 0 ORDER BY version DESC""")
        require(rows.splitlines() == [f"upgrade:{track}|-{i}|upgrade:{unit}" for i, unit in enumerate(units, 2)],
                "exact committed receipt prefix in " + database)
        if generation == 4:
            transactions = self.sql(database, """SELECT count(DISTINCT xmin::text),
                (SELECT applied_at FROM schema_migrations WHERE version=-4) =
                (SELECT applied_at FROM schema_migrations WHERE version=20990101000001),
                to_regclass('drill_tail') IS NOT NULL FROM schema_migrations WHERE version<0""")
            require(transactions == ("1|t|t" if fresh else "3|t|t"),
                    "transaction boundaries and ordinary tail in " + database)

    def fresh_install(self):
        for database in DATABASES:
            self.receipts(database, 4, fresh=True)
            self.verify_target_layout(database)
            require(self.sql(database, """
                SELECT (SELECT count(*) FROM upgrade_drill_headers) + (SELECT count(*) FROM upgrade_drill_bodies)
                """) == "0", "empty fresh target tables")
        self.no_backup()
        check(True, "fresh install committed the entire catalog and ordinary tail atomically")

    def verify_data(self, database, *, migrated, partial=False):
        self.receipts(database, 4 if migrated else 2 if partial else 1)
        if database == "hub" and self.scenario == "controlled":
            retained = self.sql(database, """SELECT to_regclass('web_bundle_reviews') IS NULL,
                EXISTS (SELECT FROM web_bundle_grants WHERE id='active' AND revoked_at IS NULL),
                EXISTS (SELECT FROM web_bundle_consents WHERE page_id='disabled' AND revoked_at IS NOT NULL)""")
            check(retained == ("t|t|t" if migrated else "f|t|t"), "Web page grants and revocations survived the switch")
        table = "upgrade_drill_bodies" if migrated else "upgrade_drill_entries"
        rows = self.sql(database, f"SELECT id, body FROM {table} ORDER BY id")
        require(rows == f"1|{database}-first\n2|{database}-last", "exact seeded rows survived in " + database)
        if migrated:
            self.verify_target_layout(database)
            same = self.sql(database, """SELECT count(*) FROM upgrade_drill_bodies b
                JOIN upgrade_drill_headers h USING (id) JOIN schema_migrations m ON m.version = -3
                WHERE b.xmin = h.xmin AND h.xmin = m.xmin""")
            require(same == "2", "table split and generation receipt share a transaction")
        elif partial:
            # The first Manager hop created both empty tables. The failed
            # middle transaction must roll back the inserts and the DROP.
            require(self.sql(database, """SELECT NOT EXISTS (SELECT FROM upgrade_drill_headers)
                AND NOT EXISTS (SELECT FROM upgrade_drill_bodies) AND to_regclass('drill_tail') IS NULL""") == "t",
                    "failed split rolled back with only the first hop committed")
        else:
            require(self.sql(database, "SELECT to_regclass('upgrade_drill_headers') IS NULL") == "t",
                    "no partial table split")

    def verify_dumps(self, databases):
        observations = [line.split() for line in self.dumps.read_text().splitlines()]
        require(sorted(row[:3] for row in observations) ==
                sorted([name, edge, "0"] for name in databases for edge in ("before", "after")),
                "zero live writers at every dump boundary")
        connections = (self.directory / "postgres.log").read_bytes()
        # PostgreSQL logs a connection before it can write. Check the entire
        # Hub/built-in backup window, including the gap between their dumps.
        for affected in (("hub", "hub_manager"), ("external",)):
            offsets = [int(offset) for name, _, _, offset in observations if name in affected]
            first, last = min(offsets), max(offsets)
            for database in affected:
                app = "hub" if database == "hub" else "manager"
                login = f"database={database} application_name=persona-{app}".encode()
                require(login in connections[:first] and login not in connections[first:last],
                        "no service reconnected during the snapshot window")
        check(True,
              "all affected writers remained stopped across the real snapshot dumps")

    def events(self, label="ws"):
        return [json.loads(line) for line in (self.directory / (label + ".log")).read_text().splitlines(keepends=True)
                if line.endswith("\n") and line.strip()]

    def client(self, label, protocol, *, device=None, cursor=None, reject=False):
        query = {"client_protocol": protocol, "min_hub_protocol": 1}
        if cursor:
            query.update({key: cursor[key] for key in ("event_stream", "event_seq")})
        endpoint = self.url.replace("http:", "ws:") + "/api/v1/ws?" + urllib.parse.urlencode(query)
        hello = dict(self.wire["app.client_hello"], client_protocol=protocol, min_hub_protocol=1)
        if device:
            hello.update(platform="android", version="1.4.7", build=147, device_id=device["id"])
        process = self.spawn(label, [self.root / "watch", endpoint, "" if reject else json.dumps(hello)],
                             dict(self.env, CUTOVER_DRILL_TOKEN=device["token"] if device else self.token))
        if reject:
            require(finish_command(process, 10) == 0, "rejected socket closed")
        else:
            wait(label + " hello ack", lambda: any(event.get("type") == "client_hello_ack"
                                                   for event in self.events(label)), timeout=12)
        return process

    def device(self, label):
        device = self.api("/api/v1/auth/tokens", {"name": "Drill " + label, "kind": "phone"})
        process = self.client(label, 1, device=device)
        wait("persisted client observation", lambda: device["id"] in self.sql(
            "hub", "SELECT value FROM hub_settings WHERE key = 'hub.client_apps'"))
        return device, process

    def read_write(self):
        manual = not self.api(READ_SETTINGS)["manual"]
        changed = self.api(READ_SETTINGS, {"manual": manual}, method="PUT")
        require(changed == {"manual": manual, "can_write": True} == self.api(READ_SETTINGS), "core write/read")

    def start_bridge(self, releases):
        require(self.old["version"] == PREVIOUS, "incorrect N-1 binary version")
        app = self.client("new-on-previous", 2)
        hello = self.events("new-on-previous")[0]
        self.read_write()
        frozen = self.wire["app.hello"]
        require(hello["server_version"] == PREVIOUS and hello["protocol"] == frozen["protocol"]
                and "min_client_protocol" not in hello,
                "N-1 hello without optional admission metadata")
        require(finish_command(self.open_tab(hello), 60) == 0, "Web capability check on v0.16.0")
        check(self.api(READ_SETTINGS) == self.wire["app.read_settings"]
              and self.api(UPDATE, {"now": True}, expect=409) == self.wire["app.update_conflict"],
              "E1: protocol 2 / minimum 1 on v0.16.0, core read/write, frozen 409 and absent feature disabled")
        stop_process(app)
        self.api("/api/v1/assistant", {"notes": "N-1 notes", "timezone": "UTC"}, method="PUT")
        self.release(releases)
        self.api(UPDATE + "/check", {})
        self.api(UPDATE, {"now": True})
        self.connected(self.new, self.new)
        self.previous, self.candidate = "bridge", "compat"
        self.old, self.new = self.new, self.identity("compat")
        self.release(releases)

    def open_tab(self, hello=None):
        web = self.home / "web"
        web.mkdir(exist_ok=True)
        shutil.copyfile(self.root / "tab/tab.js", web / "tab.js")
        (web / "index.html").write_text('<textarea></textarea><script src="/tab.js"></script>')
        chrome = Path("/browser") / Path(read_json(self.root / "chrome.json")).name
        process = self.spawn("browser", [self.root / "node", self.root / "tab.mjs", chrome, self.url],
                             dict(self.env, HOME=str(self.directory), CUTOVER_DRILL_TOKEN=self.token,
                                  DRILL_HELLO=json.dumps(hello)))
        if hello is None:
            wait("old Web tab on B", lambda: (self.directory / "tab-ready").exists() or process.poll() is not None)
            require(process.poll() is None, "old Web tab failed to start")
        return process

    def automatic_pause(self):
        observer = self.client("live", 2)
        device, old = self.device("tablet")
        names = [device["name"]]

        def notices():
            return int(self.sql("hub", "SELECT count(*) FROM hub_push_sent WHERE manager = ''"))

        before = notices()
        self.api(UPDATE + "/settings", {"auto": True}, method="PUT")
        for _ in range(2):
            view = self.api(UPDATE + "/check", {})
            proof = warning(view, names)
            require(view["auto"] and view["upgrade"]["affected_clients"][0]["online"], "online client auto pause")
        wait("one client warning", lambda: notices() == before + 1, timeout=10)
        check(self.hub_ready(self.old) and not view["latest"]["bad"] and not self.pending.exists(),
              "E2: online device paused auto-update; one logical push across repeated checks, no bad build")
        self.public_replay(device, proof)
        stop_process(observer)
        stop_process(old)
        offline = self.api(UPDATE + "/check", {})
        proof = warning(offline, names)
        row = offline["upgrade"]["affected_clients"][0]
        check(not row["online"] and row["last_seen"] and self.hub_ready(self.old) and notices() == before + 1
              and not offline["latest"]["bad"] and not self.pending.exists(),
              "E3: offline device retained last-seen timestamp, version 1.4.7 and build 147; no switch or repeat push")
        self.api(UPDATE + "/settings", {"auto": False}, method="PUT")
        require(warning(self.api(UPDATE, {"now": True}, expect=409), names) == proof, "now cannot bypass confirmation")
        other, phone = self.device("phone")
        names.append(other["name"])
        next_proof = warning(self.api(UPDATE + "/check", {}), names)
        check(proof != next_proof and warning(self.api(UPDATE, {"now": True, "confirm_client_compat": proof},
                                                        expect=409), names) == next_proof,
              "E5: now cannot bypass confirmation; adding a second affected device invalidated the first proof")
        stop_process(phone)
        return names, next_proof

    def renew_confirmation(self, names):
        refused = self.api(UPDATE, {}, expect=409)
        proof = warning(refused, names)
        emit(phase="confirmation_expiry", status="WAIT", seconds=901)
        with timing("confirmation_expiry", scenario=self.scenario):
            time.sleep(15 * 60 + 1)
        renewed = self.api(UPDATE, {"now": True, "confirm_client_compat": proof}, expect=409)
        fresh = warning(renewed, names)
        check(fresh != proof and renewed["upgrade"]["candidate_id"] == refused["upgrade"]["candidate_id"]
              and self.hub_ready(self.old) and not self.pending.exists(),
              "E5: expired confirmation rejected with 409 for the same candidate and devices; new proof issued")
        return fresh

    def public_replay(self, device, proof):
        def updates(label):
            return [frame for frame in self.events(label) if frame.get("type") == "hub_update"]

        def warned(label):
            return [event for event in updates(label) if (event["update"].get("upgrade") or {}).get("risk")
                    == "client_compat_warning"]

        live = wait("live public warning", lambda: warned("live"))
        replay = self.client("replay", 2, cursor=self.events("live")[0])
        missed = wait("replayed public warning", lambda: warned("replay"))
        private = [self.token, self.password, device["token"], device["id"], device["name"], "1.4.7", proof, "affected_clients",
                   "confirm_client_compat", "credential_id"]
        check(self.events("replay")[0]["resumed"] and live[0]["event_seq"] == missed[0]["event_seq"]
              and all(public_event(event, private) for event in updates("live") + updates("replay"))
              and missed[0]["update"]["upgrade"]["newly_incompatible_count"] == 1,
              "E12: live and resumed hub_update share a cursor and count, without device details or credentials")
        stop_process(replay)

    def runtime_admission(self, tab):
        current = self.client("admitted", 2)
        hello = self.events("admitted")[0]
        require(hello["min_client_protocol"] == 2 and hello["server_version"] == self.new["version"], "C WS admission")
        self.read_write()

        def changes():
            return [event for event in self.events("admitted") if event.get("type") == "read_settings"]

        delivered = wait("replayable business event", changes)
        self.client("denied", 1, cursor=hello, reject=True)
        check(rejection(self.events("denied"), self.new),
              "E6: six-field diagnostic hello, app_too_old, close 1008; no subscription or queued replay")
        query = "SELECT xmin, value, updated_at FROM hub_settings WHERE key = 'sessions.read_settings'"
        before = self.sql("hub", query)
        attempted = not self.api(READ_SETTINGS)["manual"]
        for method, body in (("GET", None), ("PUT", {"manual": attempted})):
            refused = self.api(READ_SETTINGS, body, method=method, protocol=1, expect=409)
            require(refused["code"] == "app_too_old", "business admission refusal")
        check(before and self.sql("hub", query) == before and self.api(READ_SETTINGS)["manual"] != attempted
              and changes() == delivered,
              "E7: protocol-1 GET and PUT denied; PostgreSQL xmin, value and updated_at unchanged, no business event")
        apk = self.home / "apps/android"
        apk.mkdir(parents=True, exist_ok=True)
        payload = secrets.token_bytes(128)
        checksum = hashlib.sha256(payload).hexdigest()
        (apk / (checksum + ".apk")).write_bytes(payload)
        write_json(apk / "latest.json", {"sha256": checksum})
        download = self.api("/api/v1/app/android/latest", protocol=1)["download_url"]
        check(self.api("/api/v1/auth/tokens", {"name": "Recovery", "kind": "web"}, protocol=1)["id"]
              and self.api("/api/v1/health", protocol=1)["ok"] and self.api(UPDATE, protocol=1)["state"]
              and self.api(download, protocol=1, raw=True) == payload, "E7: auth, diagnostics and APK bytes accessible")
        (self.directory / "tab-resume").touch()
        check(finish_command(tab, 60) == 0 and b"tab.js" in self.api("/", protocol=1, raw=True)
              and before == self.sql("hub", query) and changes() == delivered,
              "E8: new socket and writes work; Chromium tab open across B -> C stopped writes, kept draft and offered reload")
        stop_process(current)

    def verify_blocks(self, releases, names, proof):
        def blocked(view, code):
            status = view["upgrade"]
            require(status["risk"] == "hard_block" and not view["can_update"] and not view.get("confirm_client_compat")
                    and any(item["code"] == code for item in status["checks"]), "expected hard block: " + code)
            require(self.hub_ready(self.old) and not self.pending.exists() and digest(self.hub_bin) == digest(self.root / "bridge"),
                    "hard block left B serving")

        for label, version, name, part, code in (
                ("database generation", -3, "'upgrade:drill'", "upgrade:hub", "database_incompatible"),
                ("oversized candidate self-check", 20990101000000, "'20990101000000_' || repeat('x', 65536) || '.sql'",
                 "hub", "check_required")):
            self.sql("hub", f"INSERT INTO schema_migrations(version,name,part) VALUES ({version},{name},'{part}')")
            try:
                self.api(UPDATE, {"now": True, "confirm_client_compat": proof})
                wait(label, lambda: self.api(UPDATE)["state"] == "failed")
                blocked(self.api(UPDATE), code)
                check(self.api(UPDATE, {"confirm_client_compat": proof}, expect=409)["state"] == "failed",
                      "E9: valid approval cannot override " + label)
            finally:
                self.sql("hub", f"DELETE FROM schema_migrations WHERE version={version} AND part='{part}'")
            proof = warning(self.api(UPDATE + "/check", {}), names)

        latest = releases / "latest.json"
        manifest = read_json(latest)
        manifest["hub_preflight"]["extensions"] = True
        write_json(releases / "mismatch", manifest)
        (releases / "mismatch").replace(latest)
        blocked(self.api(UPDATE + "/check", {}), "check_required")
        blocked(self.api(UPDATE, {"now": True, "confirm_client_compat": proof}, expect=409), "check_required")
        check(True, "E9: candidate rejected inconsistent release declaration; previous approval cannot bypass")
        shutil.copyfile(self.root / "compat-release/latest.json", latest)
        current = warning(self.api(UPDATE + "/check", {}), names)
        self.web_development(names, current)

    def web_development(self, names, release_proof):
        for tool in ("git", "go", "npm"):
            copy_program(FIXTURE / "webdev-tool", self.directory / "tools" / tool)
        self.api(UPDATE + "/settings", {"source": "web-dev", "auto": False}, method="PUT")
        preview = self.api(UPDATE + "/check", {"preview": True})
        check(preview["latest"]["notes"] == "Device compatibility will be checked after the build."
              and not (preview.get("upgrade") or {}).get("risk") and not preview.get("confirm_client_compat"),
              "E11: web-dev preview defers compatibility until after build")
        self.api(UPDATE, {"target": "latest", "now": True})

        def built():
            view = self.api(UPDATE)
            require(view["state"] != "failed", "web-dev candidate build failed")
            return view.get("confirm_client_compat")

        wait("web-dev candidate decision", built, timeout=180)
        staged = self.api(UPDATE, {"now": True, "confirm_client_compat": release_proof}, expect=409)
        proof = warning(staged, names)
        check(staged["source"] == "web-dev" and staged["latest"]["commit"] == self.builds["web-compat"]["commit"]
              and not staged["latest"].get("notes") and proof != release_proof,
              "E5 + E11: different candidate rejected stable proof; actual web-dev export produced the same warning")
        Path(str(self.dumps) + ".fail").touch()
        self.api(UPDATE, {"now": True, "confirm_client_compat": proof})
        wait("required backup failure", lambda: self.api(UPDATE)["state"] == "failed", timeout=120)
        check(self.dumps.read_text() == "required Web backup refused" and self.hub_ready(self.old)
              and not self.adopting.exists() and not self.pending.exists() and digest(self.hub_bin) == digest(self.root / "bridge"),
              "E9: required pg_dump failed after valid web-dev approval; no swap or pending adoption")
        self.api(UPDATE + "/settings", {"source": "release", "auto": False}, method="PUT")
        warning(self.api(UPDATE + "/check", {}), names)

    def profile_round_trip(self):
        path = "/api/v1/assistant"
        future = {"future_policy": {"steps": [None, False, 9007199254740993]}, "retired_choice": False}
        self.sql("hub_manager", "UPDATE settings SET value = value || '" + json.dumps(future) + "'::jsonb WHERE key='assistant'")

        def saved():
            return json.loads(self.sql("hub_manager", "SELECT value FROM settings WHERE key='assistant'"))

        require(saved()["notes"] == "N-1 notes" and saved()["timezone"] == "UTC", "upgrade preserved v0.16.0 profile")
        for label, patch in (("ordinary", {}), ("atomic", {"todos_v2_digest_window_minutes": 60})):
            self.api(path, {"notes": label, **patch}, method="PUT")
            after = saved()
            check(after["notes"] == label and after["timezone"] == "UTC" and future.items() <= after.items(),
                  f"E10: {label} profile save preserved unknown nested, null, false and large integer values")
        require(self.api(path)["todos_v2_digest_window_minutes"] == 60, "atomic digest committed")
        stop_process(self.hub_process)
        staged = self.hub_bin.with_suffix(".restore")
        copy_program(self.root / "old", staged)
        staged.replace(self.hub_bin)
        self.start_hub()
        previous = self.identity("old")
        wait("N-1 on upgraded databases", lambda: self.hub_ready(previous) and self.manager_ready("assistant", previous))
        self.read_write()
        profile = self.api(path)
        check(profile["notes"] == "atomic" and profile["todos_v2_digest_window_minutes"] == 60 and saved() == after,
              "E10 round trip: A -> B -> C -> v0.16.0, same databases, full profile and digest intact, core read/write")

    def watchdog(self):
        device, phone = self.device("watchdog")
        names = [device["name"]]
        proof = warning(self.api(UPDATE + "/check", {}), names)
        stop_process(phone)
        config = self.home / "hub.json"
        original = config.read_bytes()
        self.api(UPDATE, {"now": True, "confirm_client_compat": proof})
        wait("watchdog startup", lambda: "restarting into " + self.new["version"] in (self.directory / "hub.log").read_text())
        config.write_bytes(b"{")
        try:
            require(self.hub_process.wait(timeout=30) != 0 and self.pending.exists()
                    and read_json(self.pending)["to_build"] == self.new["build"] and proof not in self.pending.read_text(),
                    "confirmed candidate failed to start with a clean pending receipt")
        finally:
            config.write_bytes(original)
        wait("automatic update-watch restart", lambda: self.hub_ready(self.old), timeout=225)
        view = self.api(UPDATE + "/check", {})
        history = self.api(UPDATE + "/history")["history"]
        fresh = warning(self.api(UPDATE, {"now": True, "confirm_client_compat": proof}, expect=409), names)
        check(digest(self.hub_bin) == digest(self.root / "bridge") and not self.pending.exists()
              and not self.pending.with_suffix(".json.watch").exists() and not self.adopting.exists()
              and not self.attempt.exists() and view["latest"]["bad"] and fresh != proof
              and [item["result"] for item in history if item["to_build"] == self.new["build"]] == ["rolled_back"],
              "E12 Watchdog: genuine startup failure, automatic B restart, single rollback, old proof rejected, no pending state")
        self.read_write()

    def watch(self):
        self.spawn("ws", [self.root / "watch", self.url.replace("http:", "ws:") + "/api/v1/ws"],
                   dict(self.env, CUTOVER_DRILL_TOKEN=self.token))
        wait("WebSocket hello", lambda: {"type": "hello"} in self.events())

    def verify_public_status(self):
        def event_phases():
            return {((event.get("update", {}).get("upgrade") or {}).get("attempt") or {}).get("phase")
                    for event in self.events() if event["type"] == "hub_update"}

        wait("controlled WebSocket phases", lambda: {"backing_up", "may_commit", "confirming"} <= event_phases())
        events = [event for event in self.events() if event["type"] == "hub_update"]
        manager_token = read_json(self.manager / "manager.json")["token"]
        private = [str(self.root), self.token, self.password, manager_token]
        for key in (self.home / "secret.key", self.manager / "secret.key"):
            raw = key.read_bytes()
            private.extend((raw.hex(), base64.b64encode(raw).decode()))
        check(all(public_event(event, private) for event in events),
              "hub_update WebSocket phases are redacted and contain no local paths, DSNs or secrets")

    def no_backup(self):
        check(not self.snapshots(self.home) and not self.snapshots(self.manager) and not self.dumps.exists(),
              "no controlled backup was taken")

    def rollback_ready(self):
        old_digest = digest(self.root / "old")
        return digest(self.hub_bin) == old_digest and not self.pending.exists()

    def edge_status(self):
        with socket.socket(socket.AF_UNIX) as sock:
            sock.settimeout(3)
            sock.connect(str(self.home / "run/hub-edge.sock"))
            sock.sendall(b'{"t":"status"}\n')
            with sock.makefile() as stream:
                status = json.loads(stream.readline())
        require(status["t"] == "status" and status["pid"] > 0, "local serving Edge")
        return status

    def hot_upgrade(self):
        before = self.edge_status()
        self.check_release()
        self.update()
        samples = 0
        deadline = time.monotonic() + 90
        while time.monotonic() < deadline:
            health = self.api("/api/v1/health")
            require(health["build"] in (self.old["build"], self.new["build"]), "unexpected serving build")
            samples += 1
            if health["build"] == self.new["build"]:
                break
            time.sleep(0.1)
        else:
            raise DrillError("hot upgrade did not switch")
        self.connected(self.new, self.new)
        self.no_backup()
        for database in DATABASES:
            self.verify_data(database, migrated=False)
        refresh = before.get("edge_refresh", False)
        if refresh:
            wait("idle in-place Edge refresh", lambda: self.edge_status()["edge"] == self.new["version"], timeout=100)
            self.connected(self.new, self.new)
        after = self.edge_status()
        check(self.hub_process.poll() is None and before["pid"] != after["pid"]
              and after["edge"] == (self.new["version"] if refresh else before["edge"])
              and ("edge_replaced" not in after or after["edge_replaced"] == (not refresh)),
              f"hot slot switch, {samples} uninterrupted health probes, Edge refresh advertised={refresh}")
        return refresh

    def history_checks(self):
        self.sql("postgres", "CREATE DATABASE persona_test")
        env = dict(self.env, PERSONA_TEST_DATABASE_URL=self.dsn("persona_test"), PATH=f"{self.pg_bin}:/usr/bin:/bin")
        data = self.directory / "testdata"
        data.mkdir()
        for tag in HISTORY:
            name = f"release-{tag}-migrations.txt"
            os.link(self.root / name, data / name)
        for package, test, cases in (
                ("db", "TestUpgradeFromThePreviousRelease",
                 [tag + mode + "/" + part for tag in HISTORY for mode in ("", "/legacy-ledger")
                  for part in ("hub", "manager")]),
                ("managerupdate", "TestLaunchdManagerCutoverRollbackVerdict",
                 ["unacknowledged", "quiesced", "may_commit", "committed", "chain", "old_writer"])):
            out = self.run(package, [self.root / (package + ".test"), "-test.v", "-test.run", "^" + test + "$"],
                           env=env, capture=True, timeout=150)
            (self.directory / (package + ".log")).write_text(out)
            require_go_pass(out, [test, *(test + "/" + case for case in cases)])
            emit(assertion=test, passed=out.count("--- PASS:"), status="PASS")

    def compare_fresh(self, *, fresh):
        for database in DATABASES:
            env = dict(self.env, PGHOST="127.0.0.1", PGPORT=str(self.pg_port), PGUSER="drill",
                       PGPASSWORD=self.password, PGDATABASE=database)
            dump = self.run("schema", [self.pg_bin / "pg_dump", "--schema-only", "--no-owner", "--no-acl"],
                            env=env, capture=True)
            # pg_dump randomizes the psql restriction key on each invocation.
            schema = re.sub(r"^\\(?:un)?restrict .*", "", dump, flags=re.MULTILINE)
            reference = self.root / (database + ".schema")
            if fresh:
                reference.write_text(schema)
            else:
                (self.directory / reference.name).write_text(schema)
                check(schema == reference.read_text(), "full fresh schema matches upgraded " + database)

    def install_bridge(self):
        self.seed_last_rows()
        key = digest(self.home / "secret.key")
        fixture = read_json(self.root / "installer.json")
        current = "SELECT max(version) FROM schema_migrations WHERE part='manager'"
        before = int(self.sql("hub_manager", current))
        # Debian resolves awk through /etc/alternatives, outside the sandbox.
        (self.directory / "tools/awk").symlink_to(fixture["awk"])
        # The namespace has no systemd. Honor the setup restart request
        # below, then let setup perform its authenticated health check.
        systemctl = self.directory / "tools/systemctl"
        systemctl.write_text("""#!/bin/sh
case "$*" in
  *"is-active --quiet personad.socket") exit 3 ;;
  *"restart personad") touch "$HOME/restart"
      while [ -e "$HOME/restart" ]; do sleep 0.1; done ;;
esac
""")
        systemctl.chmod(0o700)
        env = dict(self.env, bridge=self.source + "/" + self.new["version"],
                   PERSONA_SKIP_HERDR="1", PERSONA_HUB_SOCKET="0")
        install = self.spawn("installer", ["sh", "-ec", INSTALL_COMMAND], env)
        marker = self.home / "restart"
        wait("installer restart request", lambda: marker.exists() or install.poll() is not None)
        require(marker.exists() and digest(self.hub_bin) == digest(self.root / "old"),
                "setup requested a restart with the verified Bridge")
        stop_process(self.hub_process)
        self.start_hub()
        marker.unlink()
        require(finish_command(install, 90) == 0, "install.sh --hub completed")
        wait("installed Bridge", lambda: self.hub_ready(self.new))
        wait("installed built-in Manager", lambda: self.manager_ready("assistant", self.new))
        for database in ("hub", "hub_manager"):
            self.verify_data(database, migrated=False)
        self.no_backup()
        check(before < int(self.sql("hub_manager", current)) == fixture["manager_version"],
              "setup applied the remaining ordinary Manager migrations")
        check(digest(self.home / "secret.key") == key and
              read_json(self.home / "hub.json")["database_url"] == self.dsn("hub"),
              "official installer retained the original database, credentials and data")

    def history(self, releases):
        refresh = self.hot_upgrade()
        # Load the installed Bridge on the old Edge and replace the durable
        # standalone launcher. Updating its package alone updates only the worker.
        stop_process(self.manager_process)
        if not refresh:
            stop_process(self.hub_process)
            self.start_hub()
        copy_program(self.root / "old", self.manager_bin)
        self.start_manager()
        self.connected(self.new, self.new)
        check(self.edge_status().get("edge_refresh"), "Bridge Edge advertises idle refresh")
        self.previous, self.candidate = "old", "controlled"
        self.old, self.new = self.new, self.identity("controlled")
        self.controlled = True
        self.release(releases)
        self.forward()
        self.compare_fresh(fresh=False)
        return refresh

    def normal(self):
        # Make the ordinary standby fail before accepting traffic. The active
        # slot retains its in-memory configuration and can report the failure.
        self.check_release()
        config = self.home / "hub.json"
        raw = config.read_bytes()
        config.write_bytes(b"{")
        try:
            self.update()
            wait("ordinary failed standby rollback", lambda: self.api(UPDATE).get("state") == "failed"
                 and self.rollback_ready())
        finally:
            config.write_bytes(raw)
        self.connected(self.old, self.old)
        self.no_backup()
        refresh = self.hot_upgrade()
        if self.builds["built_predecessor"]:
            check(refresh, "the current Edge advertises and performs idle refresh")
        emit(assertion="ordinary rollback and upgrade preserved every seeded row", status="PASS")

    def forward(self):
        if self.scenario == "plain-packages":
            self.sql("external", """CREATE SUBSCRIPTION drill_preflight CONNECTION 'host=127.0.0.1 port=1'
                PUBLICATION drill_preflight WITH (connect = false, slot_name = 'drill_preflight')""")
            self.sql("external", "ALTER SUBSCRIPTION drill_preflight ENABLE")
        self.watch()
        self.check_release()
        self.update()
        if self.publisher_packages:
            self.activate_packages()
        elif self.scenario == "plain-packages":
            wait("confirmed Hub package index", lambda: self.hub_ready(self.new))
            index = read_json(self.packages / "package-manifest.json")
            check(self.packages.is_dir() and not self.packages.is_symlink()
                  and index.get("hub_preflight") == POLICY and index["build"] == self.new["build"],
                  "PublishPackages preserved the preflight declaration in the rebuilt plain-directory index")
            wait("the candidate assigns the counted origin to the standalone Manager", lambda:
                 "drill assigned the standalone Manager its package origin" in (self.directory / "hub.log").read_text())
            wait("the running Manager rejected an enabled subscription", lambda: "has active PostgreSQL logical replication"
                 in (self.directory / "manager.log").read_text())
            check(self.manager_ready(self.manager_id, self.old)
                  and not (self.manager / "controlled-upgrade/attempt.json").exists()
                  and not (self.manager / "update/development-manager/state.json").exists(),
                  "failed online preflight kept the predecessor serving and recorded no attempt or Tried candidate")
            self.sql("external", "ALTER SUBSCRIPTION drill_preflight DISABLE")
            self.sql("external", "ALTER SUBSCRIPTION drill_preflight SET (slot_name = NONE)")
            self.sql("external", "DROP SUBSCRIPTION drill_preflight")
        self.connected(self.new, self.new)
        if not self.publisher_packages:
            index = read_json(self.packages / "package-manifest.json")
            manager_update = self.manager / "update/development-manager"
            wait("standalone Manager cutover resolved",
                 lambda: read_json(self.manager / "controlled-upgrade/attempt.json")["phase"] == "resolved")
            current = read_json(manager_update / "state.json")["current"]
            check(current["from_generation"] == POLICY["manager_from_generation"]
                  and index["build"] == current["target"]["build"] == self.new["build"]
                  and index["files"][self.platform]["binary_sha256"] == current["sha256"]
                  == digest(manager_update / self.new["version"] / "persona-manager"),
                  "standalone Manager promoted the indexed program with its declared predecessor generation")
        self.verify_archive(self.home, ("hub", "hub_manager"))
        self.verify_archive(self.manager, ("external",))
        self.verify_dumps(DATABASES)
        for database in DATABASES:
            self.verify_data(database, migrated=True)
            log = "manager.log" if database == "external" else "hub.log"
            require((self.directory / log).read_text().count(f"may_commit for {database}\n") == 3,
                    "every hop observed the commit fence in " + database)
        emit(assertion="private exact backups preceded may_commit and single-transaction splits in all three databases",
             status="PASS")
        self.verify_public_status()

    def paired_recovery(self, releases):
        previous_dumps = self.dumps.read_bytes()
        snapshots = self.snapshots(self.home)
        successor = self.release(releases, successor=True)
        self.check_release(successor)
        self.api(UPDATE, {"now": True})
        wait("same-generation Hub update confirmed", lambda: self.hub_ready(successor))
        wait("same-generation built-in Manager", lambda: self.manager_ready("assistant", successor))
        group = [self.hub_bin, *(self.hub_bin.with_name(name) for name in self.companions)]
        digests = {path: digest(self.fleet_program("controlled", path.name)) for path in group}
        check(all(digest(path.with_suffix(".prev")) == digests[path] for path in group)
              and self.snapshots(self.home) == snapshots and self.dumps.read_bytes() == previous_dumps,
              "ordinary generation-four update overwrote every Hub program preimage without a new dump")
        stop_process(self.manager_process)
        stop_process(self.hub_process)
        self.restore(self.home, ("hub", "hub_manager"))
        self.restore(self.manager, ("external",))
        self.start_hub()
        wait("restored predecessor Hub", lambda: self.hub_ready(self.old))
        self.start_manager()
        wait("restored built-in Manager", lambda: self.manager_ready("assistant", self.old))
        wait("restored standalone Manager", lambda: self.manager_ready(self.manager_id, self.old))
        check(all(digest(path) == digest(self.fleet_program("old", path.name)) for path in group)
              and all(digest(path.with_suffix(".prev")) == digests[path] for path in group),
              "paired snapshots recovered the predecessor programs and data with every newer .prev still in place")

    def fleet_program(self, role, name):
        return self.root / (f"{role}-{name}" if name in self.companions else role)

    def legacy_backup(self, *, advanced):
        if advanced:
            self.check_release()
            self.update()
            wait("resolved controlled Hub upgrade", lambda: self.hub_ready(self.new))
            resolved = read_json(self.attempt)
            require(resolved["phase"] == "resolved", "cutover resolved before the legacy restore")
            for database in ("hub", "hub_manager"):
                self.verify_data(database, migrated=True)
        else:
            self.seed_last_rows()
        legacy = self.identity("legacy")
        backup_id = self.save_program_backup("legacy", legacy)
        installed = self.hub_bin.stat()
        self.apply_backup(backup_id)
        if advanced:
            def failed():
                status = self.api(UPDATE)
                return status if status["state"] == "failed" else None

            status = wait("legacy restore rejected by the running installer", failed)
            findings = status["upgrade"]["checks"]
            affected = {part for finding in findings
                        if (finding["category"], finding["severity"], finding["code"])
                        == ("db", "blocking", "database_incompatible") for part in finding["affected"]}
            check(affected == {"hub_database", "manager_database"}
                  and os.path.samestat(installed, self.hub_bin.stat())
                  and digest(self.hub_bin) == digest(self.root / self.candidate)
                  and read_json(self.attempt) == resolved and not self.pending.exists()
                  and not self.adopting.exists() and self.hub_ready(self.new),
                  "generation 4 refused the historical backup before any program replacement")
        else:
            wait("generation 1 Web backup confirmation", lambda: self.hub_ready(legacy) and not self.adopting.exists())
            check(digest(self.hub_bin) == digest(self.root / "legacy")
                  and not self.pending.exists() and not self.attempt.exists(),
                  "generation 1 applied and served the same historical program through Web development")
        for database in ("hub", "hub_manager"):
            self.verify_data(database, migrated=advanced)

    def release_confirm_restart(self):
        self.check_release()
        stop_process(self.builtin)
        self.update()

        def awaiting_manager():
            health = self.api("/api/v1/health")
            return health["build"] == self.new["build"] and health["update"]["confirmed"] is False

        wait("release committed and awaiting its Manager", awaiting_manager)
        pid = self.slot_pid()
        committed = read_json(self.attempt)
        pending = read_json(self.pending)
        dumps = self.dumps.read_bytes()
        require(committed["phase"] == "committed" and pending["controlled_attempt"] == committed["attempt_id"]
                and pending["to_build"] == self.new["build"], "release candidate owns the committed attempt")
        os.killpg(pid, signal.SIGKILL)
        wait("restarted release still awaiting its Manager", lambda: self.slot_pid() != pid and awaiting_manager())
        check(read_json(self.attempt) == committed and read_json(self.pending) == pending
              and self.dumps.read_bytes() == dumps,
              "release restart retained the confirmation record and fence without taking another snapshot")
        self.start_builtin()
        wait("restarted release confirmed after the built-in Manager hello", lambda: self.hub_ready(self.new))
        wait("release confirmation cleaned up its receipt", lambda: not self.pending.exists() and not self.adopting.exists())
        history = self.api(UPDATE + "/history")["history"]
        resolved = read_json(self.attempt)
        check(resolved["phase"] == "resolved" and resolved["attempt_id"] == committed["attempt_id"]
              and [(record["source"], record["result"]) for record in history if record["to_build"] == self.new["build"]]
              == [("release", "updated")],
              "the restarted release confirmed the original attempt exactly once")
        for database in ("hub", "hub_manager"):
            self.verify_data(database, migrated=True)

    def dev_confirm_restart(self):
        self.seed_last_rows()
        backup_id = self.save_program_backup("development", self.new)
        blocker = self.home / "web/assets"
        blocker.mkdir(parents=True)
        (blocker / "drill").touch()
        hub_log = self.directory / "hub.log"

        def history():
            return confirmation_history(self.api(UPDATE + "/history")["history"], self.new["build"])

        with block_web_cleanup(blocker):
            self.apply_backup(backup_id)
            wait("post-Resolve Web cleanup", lambda: "update: confirmation Web cleanup:" in hub_log.read_text())
            resolved = read_json(self.attempt)
            receipt = read_json(self.adopting)
            previous_web = Path(receipt["web_prev"])
            confirmed = history()
            installed = self.hub_bin.stat()
            check(resolved["phase"] == "resolved" and resolved["attempt_id"] == receipt["controlled_attempt"]
                  and receipt["install_complete"] and not self.pending.exists()
                  and previous_web.is_dir() and digest(self.hub_bin.with_suffix(".prev")) == digest(self.root / "old")
                  and [(item["source"], item["result"]) for item in confirmed] == [("web-dev", "updated")],
                  "Web confirmation resolved the cutover and recorded success before cleanup was interrupted")
            cli = subprocess.run([self.hub_bin, "upgrade", "check"], env=self.env,
                                 cwd=self.directory, capture_output=True, text=True, timeout=20)
            check(cli.returncode == 1 and cli.stdout.startswith("recovery_blocked:"),
                  "the direct deploy check refused the unresolved Web cleanup receipt")
            pid = self.slot_pid()

        # The finalizer returned after the blocked removal. The Edge now has to
        # restart the candidate with its resolved adoption receipt still present.
        os.killpg(pid, signal.SIGKILL)
        wait("restarted candidate completed Web cleanup",
             lambda: self.slot_pid() != pid and not self.adopting.exists() and self.hub_ready(self.new))
        wait("restarted built-in Manager", lambda: self.manager_ready("assistant", self.new))
        for database in ("hub", "hub_manager"):
            self.verify_data(database, migrated=True)
        check(os.path.samestat(installed, self.hub_bin.stat())
              and digest(self.hub_bin) == digest(self.root / self.candidate)
              and read_json(self.attempt) == resolved and history() == confirmed
              and not previous_web.exists() and not (self.home / "web").exists() and not self.pending.exists(),
              "restart finished Web cleanup without reinstalling the predecessor or duplicating history")

    def precommit(self):
        before = {db: self.ledger(db) for db in DATABASES}
        self.check_release()
        self.dumps.with_suffix(".log.fail").touch()
        self.update()
        wait("automatic pre-commit rollback", lambda: self.dumps.exists() and self.rollback_ready()
             and self.hub_ready(self.old))
        self.connected(self.old, self.old)
        for database in DATABASES:
            self.verify_data(database, migrated=False)
        attempt = read_json(self.home / "controlled-upgrade/attempt.json")
        history = self.api(UPDATE + "/history")["history"]
        failed_dump = [line.split()[:3] for line in self.dumps.read_text().splitlines()]
        check(not self.snapshots(self.home) and not self.snapshots(self.manager)
              and all(self.ledger(db) == before[db] for db in DATABASES)
              and attempt["phase"] == "resolved"
              and any(item["result"] == "rolled_back" and item["to_build"] == self.new["build"] for item in history)
              and len(failed_dump) == 1 and failed_dump[0][1:] == ["before", "0"],
              "snapshot failure automatically restored the predecessor with all original data")

    def recovery(self, home):
        diagnostic = home / "controlled-upgrade/attempt.json"

        def blocked():
            return diagnostic.is_file() and read_json(diagnostic).get("phase") == "commit_unknown"

        wait("commit-unknown recovery fence", blocked)
        record = read_json(diagnostic)
        manifest = read_json(Path(record["backup"]) / "manifest.json")

        def transitions(entries):
            return sorted((e["part"], e["identity"], e["from_generation"], e["to_generation"]) for e in entries)

        check(transitions(record["cutover"]) == transitions(manifest["databases"])
              and record["block_reason"] == "commit_unknown: manager/split-drill-entries"
              and record["next_steps"] and self.snapshots(home) == [Path(record["backup"]) / "manifest.json"],
              "journal names the failing middle hop and the only recovery set")

    def assert_fenced(self, argv, env):
        log = self.directory / "fenced.log"
        process = start(argv, log, cwd=self.directory, env=env)
        code = finish_command(process, 15)
        check(code != 0 and "controlled upgrade requires local recovery" in log.read_text(),
              "real predecessor startup was fenced before serving")

    def restore(self, home, databases):
        archive, manifest = self.verify_archive(home, databases)
        for entry in manifest["databases"]:
            for step in ("park_command", "restore_command"):
                self.run(step, ["sh", "-c", entry[step]], timeout=60)
            parked = entry["parked_database"]
            require(self.sql("postgres", f"SELECT count(*) FROM pg_database WHERE datname = '{parked}'") == "1",
                    "current database was preserved under its parked name")
        for database in databases:
            self.verify_data(database, migrated=False)
        for member in manifest["files"]:
            if member["path"].startswith("runtime/"):
                target = home / member["path"].removeprefix("runtime/")
                target.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(archive / member["path"], target)
        for member in manifest.get("absent_runtime", []):
            (home / member).unlink(missing_ok=True)
        for program in manifest["programs"]:
            target = Path(program["target"])
            require(target.is_relative_to(home), "program restore stays inside the disposable installation")
            if source := program.get("path"):
                copy_program(archive / source, target)
            else:
                target.unlink(missing_ok=True)
        for name in ("controlled-upgrade/attempt.json", "controlled-upgrade/recovery.json",
                     "update/pending.json", "update/pending.json.watch", ".manager-update-active.json"):
            marker = home / name
            if marker.exists():
                marker.rename(archive / marker.name)
        emit(assertion="manifest park and pg_restore commands recovered the exact predecessor rows and ledger", status="PASS")

    def postcommit(self, *, external_fault):
        databases = ("external",) if external_fault else ("hub", "hub_manager")
        before = {db: self.ledger(db) for db in databases}
        self.check_release()
        self.update()
        if external_fault:
            self.activate_packages()
        home, process = (self.manager, self.manager_process) if external_fault else (self.home, self.hub_process)
        self.recovery(home)
        if external_fault:
            stop_process(process)
            self.verify_data("external", migrated=False, partial=True)
            self.assert_fenced([self.manager_bin, "manager", "run", "--dir", self.manager], self.manager_env)
            self.restore(self.manager, databases)
            self.start_manager()
            self.connected(self.new, self.old)
        else:
            stop_process(process)
            self.verify_data("hub", migrated=True)
            self.verify_data("hub_manager", migrated=False, partial=True)
            require(digest(self.hub_bin) == digest(self.root / "controlled"), "post-commit rollback did not replace binary")
            self.assert_fenced([Path(str(self.hub_bin) + ".prev"), "hub", "run"], dict(self.env, PERSONA_HUB_EDGE="0"))
            self.restore(self.home, databases)
            self.start_hub()
            self.connected(self.old, self.old)
        self.verify_data("external", migrated=False)
        check(all(self.ledger(db) == before[db] for db in databases),
              "restored ordinary records and receipts match the predecessor after restart")


def run_case(root, scenario, variant):
    directory = root / "-".join(filter(None, ("case", scenario, variant)))
    directory.mkdir()
    releases = directory / "release"
    releases.mkdir()
    labels = {"scenario": scenario}
    if variant:
        labels["variant"] = variant
    external_fault = variant == "external"
    refresh = None
    with publish(releases) as (url, origin), Lab(root, directory, scenario, url, external_fault=external_fault) as lab:
        if scenario == "client-compat":
            lab.wire = read_json(root / "wire.json")
            if variant == "watchdog":
                lab.previous, lab.candidate = "bridge", "compat"
                lab.env["PERSONA_HUB_EDGE"] = "0"
        fresh = scenario == "fresh-install" or variant == "fresh"
        if scenario == "history" and not fresh:
            lab.previous, lab.candidate, lab.controlled = variant.removeprefix("install-"), "old", False
        with timing("start_fleet", **labels):
            lab.boot(fresh=fresh)
            if not fresh and scenario not in ("dev-confirm-restart", "client-compat") or variant == "watchdog":
                lab.release(releases)
        with timing("cutover", **labels):
            if scenario == "client-compat":
                if variant == "watchdog":
                    lab.watchdog()
                else:
                    lab.start_bridge(releases)
                    names, proof = lab.automatic_pause()
                    lab.verify_blocks(releases, names, proof)
                    proof = lab.renew_confirmation(names)
                    tab = lab.open_tab()
                    lab.api(UPDATE, {"now": True, "confirm_client_compat": proof})
                    lab.connected(lab.new, lab.new)
                    check(not lab.pending.exists(), "E4 + E12: HTTP 409, confirmed B -> C, Managers and Node reconnected")
                    lab.runtime_admission(tab)
                    lab.profile_round_trip()
            elif scenario == "normal":
                lab.normal()
            elif fresh:
                lab.fresh_install()
                if scenario == "history":
                    lab.compare_fresh(fresh=True)
                    lab.history_checks()
            elif variant.startswith("install-"):
                lab.install_bridge()
            elif scenario == "history":
                refresh = lab.history(releases)
            elif scenario in ("controlled", "plain-packages"):
                lab.forward()
                if scenario == "controlled":
                    lab.paired_recovery(releases)
                else:
                    with origin.origin_lock:
                        requests = origin.origin_requests
                    check(requests == 0, f"plain-packages Manager origin requests: {requests}")
            elif scenario == "pre-commit-rollback":
                lab.precommit()
            elif scenario == "post-commit-restore":
                lab.postcommit(external_fault=external_fault)
            elif scenario == "legacy-backup":
                lab.legacy_backup(advanced=variant == "generation-4")
            elif scenario == "release-confirm-restart":
                lab.release_confirm_restart()
            else:
                lab.dev_confirm_restart()
    shutil.rmtree(directory)
    return refresh


def main(args):
    previous_umask = os.umask(0o077)
    root = Path(tempfile.mkdtemp(prefix="persona-up-"))
    status = 1
    try:
        with timing("drill"):
            execute(root, args)
        status = 0
    except (Exception, KeyboardInterrupt) as error:
        with (root / "driver.log").open("w") as log:
            traceback.print_exc(file=log)
        reason = str(error) if type(error) is DrillError else type(error).__name__
        emit(phase="driver", status="FAIL", reason=reason)
    finally:
        if status and args.keep_on_fail:
            emit(phase="cleanup", status="retained", evidence=str(root))
        else:
            shutil.rmtree(root)
        os.umask(previous_umask)
    print("PASS" if status == 0 else "FAIL", flush=True)
    return status


def sandbox_main():
    os.umask(0o077)
    root, scenario = Path(sys.argv[1]), sys.argv[2]
    try:
        variants = {"history": ("fresh", *HISTORY, "install-v0.17.0", "install-v0.18.0"),
                    "post-commit-restore": ("hub", "external"),
                    "legacy-backup": ("generation-1", "generation-4"),
                    "client-compat": ("cutover", "watchdog")}
        results = [run_case(root, scenario, variant) for variant in variants.get(scenario, ("",))]
        if scenario == "history":
            check(False in results, "exercised an Edge without idle refresh")
    except DrillError as failure:
        emit(phase="assertion", status="FAIL", reason=str(failure))
        raise


if __name__ == "__main__":
    def interrupt(signum, frame):
        signal.signal(signal.SIGINT, signal.SIG_IGN)
        signal.signal(signal.SIGTERM, signal.SIG_IGN)
        raise KeyboardInterrupt

    signal.signal(signal.SIGINT, interrupt)
    signal.signal(signal.SIGTERM, interrupt)
    raise SystemExit(main(parse_args(sys.argv[1:])))

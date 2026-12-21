#!/usr/bin/env python3
"""Hub-local automation notification and read-only serving-version evidence."""
import argparse
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time
import urllib.request

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
from persona_identity import data_dir, service_environment  # noqa: E402
import host_bash  # noqa: E402


def state_root():
    return Path(data_dir(environment=service_environment(role="hub")))


def api(path, payload=None):
    cfg = json.loads((state_root() / "hub.json").read_text())
    if not isinstance(cfg, dict):
        raise RuntimeError("hub.json must be a JSON object")
    listen = cfg.get("listen") if "listen" in cfg else ":18660"
    if not isinstance(listen, str) or ":" not in listen:
        raise RuntimeError("hub.json listen address must include a port")
    port = listen.rsplit(":", 1)[1]
    if not re.fullmatch(r"[0-9]{1,5}", port) or not 1 <= int(port) <= 65535:
        raise RuntimeError("hub.json listen port is out of range")
    token = cfg.get("token")
    if not isinstance(token, str) or not token or any(ord(ch) < 0x20 or ord(ch) == 0x7F for ch in token):
        raise RuntimeError("hub.json bearer token is missing or invalid")
    request = urllib.request.Request("http://127.0.0.1:" + port + "/api/v1/" + path,
                                    headers={"Authorization": "Bearer " + token,
                                             "X-Persona-Client": "hub-action/1",
                                             "X-Persona-Client-Protocol": "2", "X-Persona-Min-Hub-Protocol": "1",
                                             "Content-Type": "application/json"},
                                    data=json.dumps(payload).encode() if payload is not None else None)
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with opener.open(request, timeout=30) as response:
        value = json.load(response)
    if not isinstance(value, dict):
        raise RuntimeError("hub API response must be a JSON object")
    return value


def status():
    value = api("hub/update")
    return {k: value.get(k) for k in ("version", "build", "channel", "state", "confirmed")}


def vcs_matches(info, commit):
    settings = {}
    for line in info.splitlines():
        kind, separator, value = line.strip().partition("\t")
        if kind == "build" and separator:
            key, _, content = value.partition("=")
            settings[key] = content
    return settings.get("vcs.revision") == commit and settings.get("vcs.modified") == "false"


def tree_files(root):
    if not root.is_dir() or root.is_symlink():
        raise RuntimeError("web artifact directory is unavailable")
    files = {}
    for path in sorted(root.rglob("*")):
        if path.is_symlink():
            raise RuntimeError("web artifact contains a symlink")
        if path.is_file():
            files[path.relative_to(root).as_posix()] = hashlib.sha256(path.read_bytes()).digest()
    if not files:
        raise RuntimeError("web artifact is empty")
    return files


def tree_digest(root):
    digest = hashlib.sha256()
    for rel, file_digest in tree_files(root).items():
        digest.update(rel.encode() + b"\0")
        digest.update(file_digest)
    return digest.hexdigest()


def installed_web_matches(built, installed):
    built_files = tree_files(built)
    installed_files = tree_files(installed)
    if ".assets-own" not in installed_files or ".assets-own" in built_files:
        return built_files == installed_files
    if any(installed_files.get(rel) != digest for rel, digest in built_files.items()):
        return False
    try:
        own_lines = (installed / ".assets-own").read_text(encoding="utf-8").splitlines()
    except UnicodeDecodeError:
        return False
    expected_assets = sorted(rel for rel in built_files if rel.startswith("assets/"))
    if len(own_lines) != len(expected_assets) or sorted(own_lines) != expected_assets:
        return False
    # web-swap.sh keeps the previous build's assets/* files alongside the new build for open tabs (#20716, #20751).
    extra = set(installed_files) - set(built_files) - {".assets-own"}
    return all(rel.startswith("assets/") for rel in extra)


def bundled_web_matches(receipt, commit, built, installed):
    if (not isinstance(receipt, dict) or receipt.get("commit") != commit
            or not isinstance(receipt.get("web_sha256"), str) or not receipt["web_sha256"]):
        return False
    try:
        return receipt["web_sha256"] == tree_digest(built) and installed_web_matches(built, installed)
    except (OSError, RuntimeError):
        return False


def expected_version(worktree):
    # The same lightweight-release-tag rule as scripts/deploy/deploy.sh (#7201, #7226).
    return subprocess.check_output(
        ["git", "describe", "--tags", "--match", "v[0-9]*", "--always", "--dirty"],
        cwd=worktree, text=True).strip()


def verify(commit, worktree):
    root = state_root()
    expected_version = globals()["expected_version"](worktree)
    expected_binary = worktree / "server/bin/personad-linux-amd64"
    deadline = time.monotonic() + 180
    while time.monotonic() < deadline:
        try:
            live = status()
            slot = subprocess.check_output([str(root / "bin/personad"), "hub", "switch", "--status"], text=True)
            match = re.search(r"pid (\d+)", slot)
            if not match:
                raise RuntimeError("serving slot did not report a process ID")
            binary = Path("/proc") / match[1] / "exe"
            flags = subprocess.check_output(["go", "version", "-m", str(binary)], text=True)
            digest = lambda path: hashlib.sha256(path.read_bytes()).hexdigest()
            version = live.get("version")
            if (vcs_matches(flags, commit) and live.get("confirmed") is True
                    and isinstance(version, str) and version.startswith(expected_version + "-")
                    and digest(binary) == digest(expected_binary)):
                evidence = {"commit": commit, **live, "serving_pid": int(match[1]),
                            "serving_sha256": digest(binary), "matches_built_binary": True}
                print(json.dumps(evidence), flush=True)
                return evidence
        except (OSError, ValueError, http.client.HTTPException, subprocess.CalledProcessError, RuntimeError):
            pass
        time.sleep(5)
    raise RuntimeError("hub serving process did not confirm the requested commit within 180 seconds")


def write_json_private(path, value):
    path = Path(path)
    payload = json.dumps(value, indent=2) + "\n"
    fd, name = tempfile.mkstemp(prefix="." + path.name + ".", suffix=".tmp", dir=path.parent)
    temporary = Path(name)
    try:
        os.fchmod(fd, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8") as handle:
            fd = None
            handle.write(payload)
            handle.flush()
            os.fsync(handle.fileno())
        os.replace(temporary, path)
    finally:
        if fd is not None:
            os.close(fd)
        temporary.unlink(missing_ok=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("notify", "status", "deploy", "web"))
    parser.add_argument("--message", default="")
    parser.add_argument("--title", default="")
    parser.add_argument("--commit")
    parser.add_argument("--machine")
    parser.add_argument("--worktree", type=Path)
    parser.add_argument("--evidence", type=Path)
    parser.add_argument("--receipt", type=Path)
    args = parser.parse_args()
    if args.action == "notify":
        if not args.title:
            parser.error("notify requires a configured --title")
        message = args.message[:1000]
        value = api("notify", {"title": args.title[:120], "body": message,
                               "level": "time-sensitive",
                               "id": "autorelease-" + hashlib.sha256(message.encode()).hexdigest()[:32]})
        sent = value.get("sent") is True
        receipt = {"notification_accepted": sent, "phone_receipt_confirmed": False,
                   "timestamp": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
                   "message": message}
        print(json.dumps(receipt), flush=True)
        if args.evidence:
            write_json_private(args.evidence, receipt)
        return 0 if sent else 1
    if args.action == "status":
        print(json.dumps(status()), flush=True)
        return 0
    if not args.commit or not args.worktree or (args.action == "deploy" and not args.machine):
        parser.error("deployment requires --commit and --worktree; hub deploy also requires --machine")
    if not re.fullmatch(r"[0-9a-f]{40}|[0-9a-f]{64}", args.commit):
        parser.error("--commit must be a full lowercase commit SHA")
    if args.action == "deploy" and (args.machine.startswith("-") or not re.fullmatch(r"[A-Za-z0-9_.-]+", args.machine)):
        parser.error("--machine must be a valid machine identifier")
    if os.environ.get("PERSONA_OPERATION_DEPLOY_LOCKED") != "1":
        return subprocess.call([sys.executable, str(ROOT / "scripts/operations/operation_lock.py"), "deploy", "--",
                                sys.executable, str(Path(__file__).resolve()), *sys.argv[1:]])
    built_web = args.worktree / "web/dist"
    installed_web = state_root() / "web"
    if args.action == "web":
        receipt = json.loads(args.receipt.read_text()) if args.receipt and args.receipt.exists() else {}
        if bundled_web_matches(receipt, args.commit, built_web, installed_web):
            print("web deployment SUCCESS commit=" + args.commit + " matching bundled artifact", flush=True)
            return 0
        result = subprocess.call([host_bash.bash(), "scripts/deploy/deploy.sh", "web"], cwd=args.worktree)
        if result:
            return result
        if not installed_web_matches(built_web, installed_web):
            raise RuntimeError("installed web artifact does not match the built tree")
        print("web deployment SUCCESS commit=" + args.commit, flush=True)
        return 0
    result = subprocess.call([host_bash.bash(), "scripts/deploy/deploy.sh", args.machine], cwd=args.worktree)
    if result:
        return result
    evidence = verify(args.commit, args.worktree)
    web_sha256 = tree_digest(built_web)
    if not installed_web_matches(built_web, installed_web):
        raise RuntimeError("bundled web deployment does not match its built artifact")
    evidence["web_sha256"] = web_sha256
    evidence["verified_at"] = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    if args.evidence:
        write_json_private(args.evidence, evidence)
    print("hub deployment SUCCESS commit=" + args.commit, flush=True)
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as error:
        # Network errors can embed private URLs; retain the error class, not the request.
        print("hub automation FAILURE: " + type(error).__name__, file=sys.stderr)
        sys.exit(1)

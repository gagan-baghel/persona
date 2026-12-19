"""Retain failed hosted pairing evidence before its owned simulator is removed."""

import argparse
import json
import os
from pathlib import Path
from vision_pairing_capture import phase_name
import re
import shutil
import stat
import subprocess
import tempfile
import time
import uuid


FILES = ("hub.log", "capture.log", "device.log", "pairing.png", "paired.png",
         "restart-reconnected.png", "cold-reconnected.png")
LOG_LIMIT = 4 * 1024 * 1024


def kind(path):
    return path.lstat().st_mode


def archive_file(source, target):
    target = Path(target)
    if target.is_symlink():
        raise OSError("refusing symlink destination")
    try:
        os.link(source, target)
    except OSError:
        shutil.copy2(source, target)
    return target


def save_reports(reports, dest, device, start, end):
    saved = []
    by_bundle_and_time = []
    skipped = 0
    if not reports.is_dir() or reports.is_symlink():
        return {"saved": saved, "status": "directory unavailable"}
    for path in sorted(reports.glob("Persona*")):
        if (not stat.S_ISREG(kind(path)) or path.suffix not in {".crash", ".ips", ".diag"}
                or not start <= path.stat().st_mtime <= end):
            continue
        owned = False
        hosted_bundle = False
        has_device_reference = False
        with path.open("rb") as stream:
            header = stream.readline(65536)
            if os.environ.get("GITHUB_ACTIONS") == "true":
                try:
                    data = json.loads(header)
                    hosted_bundle = isinstance(data, dict) and data.get("bundleID") in {
                        "org.example.persona.ci", "org.example.persona.ci.visionuitests.xctrunner"}
                except (UnicodeError, ValueError):
                    pass
            stream.seek(0)
            previous = b""
            while not owned:
                block = stream.read(65536)
                if not block:
                    break
                combined = previous + block
                normalized = combined.lower()
                for match in re.finditer(rb"(?:/coresimulator/devices/|com\.apple\.coresimulator\.simdevice\.)([0-9a-f-]{36})",
                                         normalized):
                    has_device_reference = True
                    if match[1] == device.lower().encode():
                        owned = True
                        break
                previous = combined[-80:]
        if owned or (hosted_bundle and not has_device_reference):
            dest.mkdir(exist_ok=True)
            shutil.copy2(path, dest / path.name)
            saved.append(path.name)
            if not owned:
                by_bundle_and_time.append(path.name)
        else:
            skipped += 1
    return {"saved": saved, "by_hosted_bundle_and_time_only": by_bundle_and_time, "unattributed_in_window": skipped}


def simulator_log(device, dest):
    command = ["xcrun", "simctl", "spawn", device, "log", "show", "--last", "5m",
               "--style", "compact", "--predicate", 'process == "Persona"']
    with tempfile.TemporaryFile() as stream:
        try:
            result = subprocess.run(command, stdout=stream, stderr=subprocess.STDOUT, timeout=30)
            code = result.returncode
        except subprocess.TimeoutExpired:
            code = 124
        except OSError as error:
            return {"status": type(error).__name__}
        size = stream.tell()
        stream.seek(max(0, size - LOG_LIMIT))
        (dest / "persona-last-5m.log").write_bytes(stream.read(LOG_LIMIT))
        return {"exit_code": code, "bytes": size, "tail_only": size > LOG_LIMIT}


def collect(source, dest, device, started, status, *, reports=None, log_reader=simulator_log, phases=()):
    if source.is_symlink() or not source.is_dir() or dest.is_symlink():
        raise ValueError("invalid evidence directory")
    dest.mkdir(parents=True, exist_ok=True)
    manifest = {"test_exit": status, "started_at_epoch": started, "files": {}}
    def export(name, operation):
        try:
            manifest["files"][name] = operation()
        except OSError as error:
            manifest["files"][name] = {"error": type(error).__name__, "errno": error.errno}
    names = FILES if not phases else ("hub.log", "capture.log", "device.log", *(phase_name(phase) + ".png" for phase in phases))
    for name in names:
        path = source / name
        if path.is_file() and not path.is_symlink():
            export(name, lambda: str(archive_file(path, dest / name).name))
        else:
            manifest["files"][name] = "unavailable"
    bundle = source / "tests.xcresult"
    if bundle.is_dir() and not bundle.is_symlink():
        def copy_result():
            shutil.copytree(bundle, dest / bundle.name, copy_function=archive_file, dirs_exist_ok=True,
                            ignore=lambda parent, names: [name for name in names
                                if not (stat.S_ISREG(kind(Path(parent)/name)) or stat.S_ISDIR(kind(Path(parent)/name)))])
            return "present" if (dest / bundle.name / "Info.plist").is_file() else "partial"
        export(bundle.name, copy_result)
    else:
        manifest["files"][bundle.name] = "unavailable"
    try:
        owned = str(uuid.UUID(device)).upper() == device and (source / "device.log").is_file() and not (
            source / "device.log").is_symlink() and re.findall(r"(?m)^[0-9A-F-]{36}$",
            (source / "device.log").read_text()) == [device]
    except (ValueError, OSError):
        owned = False
    if owned:
        export("crashes", lambda: save_reports(reports or Path.home() / "Library/Logs/DiagnosticReports",
                                                dest / "crashes", device, started, time.time()))
        export("simulator_log", lambda: log_reader(device, dest))
    else:
        manifest["files"]["simulator_log"] = manifest["files"]["crashes"] = "unavailable: no owned device ID"
    (dest / "collection.json").write_text(json.dumps(manifest, indent=2) + "\n")
    return manifest


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("destination", type=Path)
    parser.add_argument("device")
    parser.add_argument("started", type=int)
    parser.add_argument("status", type=int)
    parser.add_argument("phases", nargs="*", type=phase_name)
    args = parser.parse_args()
    collect(args.source, args.destination, args.device, args.started, args.status, phases=args.phases)

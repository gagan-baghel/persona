#!/usr/bin/env python3
"""Check a packaged Mac app and optional DMG without signing or mounting them.

Usage: python3 scripts/release/check_macos_artifact.py path/to/Persona.app [path/to/Persona.dmg]
"""

import json
from pathlib import Path
import plistlib
import posixpath
import re
import struct
import subprocess
import sys

EXPECTED_MINIMUM = "15.0"
EXPECTED_ARCHITECTURES = ("x86_64", "arm64")


class CheckError(Exception):
    """An artifact could not be inspected or an inspection tool failed."""


def run_tool(command, run, timeout):
    runner = run or subprocess.run
    try:
        result = runner(command, capture_output=True, text=True, timeout=timeout, check=False)
    except (OSError, subprocess.SubprocessError) as error:
        raise CheckError(f"{command[0]} failed for {command[-1]}: {error}") from error
    if result.returncode != 0:
        detail = (result.stderr or result.stdout or "unknown error").strip()
        raise CheckError(f"{command[0]} failed for {command[-1]}: {detail}")
    return result.stdout or ""


def build_versions(path, run=None):
    """Return (architecture, minimum OS) for every Mach-O slice reported by vtool."""
    output = run_tool(["vtool", "-show-build", str(path)], run, 30)
    versions = []
    architecture = None
    platform = None
    for line in output.splitlines():
        if line and not line[0].isspace() and line.endswith(":"):
            match = re.search(r" \(architecture ([^)]+)\):$", line)
            architecture = match.group(1) if match else ""
            platform = None
            continue
        stripped = line.strip()
        if stripped.startswith("platform "):
            platform = stripped.split(None, 1)[1]
        elif stripped.startswith("minos ") and platform == "MACOS" and architecture is not None:
            versions.append((architecture, stripped.split(None, 1)[1]))
    if not versions:
        raise CheckError(f"vtool reported no macOS build versions for {path}")
    return versions


def _asar_parts(rel_path):
    if (not isinstance(rel_path, str) or not rel_path or rel_path.startswith("/")
            or "\\" in rel_path or "\0" in rel_path):
        return None
    parts = [part for part in posixpath.normpath(rel_path).split("/") if part and part != "."]
    if not parts or parts[0] == "..":
        return None
    return parts


def _asar_entry(header, rel_path):
    """Walk the nested ASAR `files` index for a normalized relative POSIX file path."""
    parts = _asar_parts(rel_path)
    if parts is None:
        return None
    node = header
    for part in parts:
        files = node.get("files") if isinstance(node, dict) else None
        if not isinstance(files, dict) or part not in files:
            return None
        node = files[part]
    return node if isinstance(node, dict) and "files" not in node else None


def _asar_offset(entry):
    raw = entry.get("offset")
    if type(raw) is int and raw >= 0:
        return raw
    if isinstance(raw, str) and re.fullmatch(r"[0-9]+", raw):
        return int(raw)
    return None


def check_asar(bundle, info):
    """Verify Electron app.asar is non-empty and carries package.json plus its main entrypoint."""
    asar_path = bundle / "Contents" / "Resources" / "app.asar"
    expects_asar = isinstance(info.get("ElectronAsarIntegrity"), dict)
    if not expects_asar and not asar_path.exists():
        return []
    name = bundle.name
    if not asar_path.is_file():
        return [f"{name}: missing Contents/Resources/app.asar"]
    try:
        data = asar_path.read_bytes()
    except OSError as error:
        raise CheckError(f"cannot read {asar_path}: {error}") from error
    if len(data) < 16:
        return [f"{name}: app.asar is truncated ({len(data)} bytes)"]
    _, header_size, _, header_len = struct.unpack("<IIII", data[:16])
    data_offset = 8 + header_size
    if len(data) < 16 + header_len or len(data) < data_offset:
        return [f"{name}: app.asar header exceeds archive size ({len(data)} bytes)"]
    try:
        header = json.loads(data[16 : 16 + header_len].decode("utf-8"))
    except (UnicodeDecodeError, ValueError):
        return [f"{name}: app.asar header is not valid JSON"]
    files = header.get("files") if isinstance(header, dict) else None
    if not isinstance(files, dict) or not files:
        return [f"{name}: app.asar archive is empty"]
    pkg_entry = _asar_entry(header, "package.json")
    if not pkg_entry or type(pkg_entry.get("size")) is not int or pkg_entry["size"] <= 0:
        return [f"{name}: app.asar is missing package.json"]
    if pkg_entry.get("unpacked") is True:
        unpacked_pkg = bundle / "Contents" / "Resources" / "app.asar.unpacked" / "package.json"
        if unpacked_pkg.is_symlink() or not unpacked_pkg.is_file():
            return [f"{name}: app.asar unpacked package.json is missing"]
        try:
            pkg_raw = unpacked_pkg.read_bytes()
        except OSError as error:
            raise CheckError(f"cannot read {unpacked_pkg}: {error}") from error
        if len(pkg_raw) != pkg_entry["size"]:
            return [f"{name}: app.asar unpacked package.json size mismatch"]
    else:
        pkg_off = _asar_offset(pkg_entry)
        if pkg_off is None:
            return [f"{name}: app.asar has invalid package.json offset"]
        pkg_start = data_offset + pkg_off
        pkg_end = pkg_start + pkg_entry["size"]
        if pkg_start < data_offset or pkg_end > len(data):
            return [f"{name}: app.asar package.json bytes are out of bounds"]
        pkg_raw = data[pkg_start:pkg_end]
    try:
        pkg = json.loads(pkg_raw.decode("utf-8"))
    except (UnicodeDecodeError, ValueError):
        return [f"{name}: app.asar package.json is not valid JSON"]
    main_rel = pkg.get("main") if isinstance(pkg, dict) else None
    if not isinstance(main_rel, str) or not main_rel.strip():
        return [f"{name}: app.asar package.json has no main entrypoint"]
    main_parts = _asar_parts(main_rel)
    main_entry = _asar_entry(header, main_rel) if main_parts is not None else None
    if not main_entry or type(main_entry.get("size")) is not int or main_entry["size"] <= 0:
        return [f"{name}: app.asar is missing main entrypoint {main_rel}"]
    if main_entry.get("unpacked") is True:
        unpacked_main = bundle.joinpath("Contents", "Resources", "app.asar.unpacked", *main_parts)
        try:
            valid_unpacked = (not unpacked_main.is_symlink() and unpacked_main.is_file()
                              and unpacked_main.stat().st_size == main_entry["size"])
        except OSError as error:
            raise CheckError(f"cannot inspect {unpacked_main}: {error}") from error
        if not valid_unpacked:
            return [f"{name}: app.asar unpacked main entrypoint {main_rel} is missing or truncated"]
    else:
        main_off = _asar_offset(main_entry)
        if main_off is None:
            return [f"{name}: app.asar has invalid main entrypoint {main_rel} offset"]
        main_start = data_offset + main_off
        main_end = main_start + main_entry["size"]
        if main_start < data_offset or main_end > len(data):
            return [f"{name}: app.asar main entrypoint {main_rel} bytes are out of bounds"]
    return []


def check_bundle(bundle, run):
    name = bundle.name
    info_path = bundle / "Contents" / "Info.plist"
    try:
        with info_path.open("rb") as source:
            info = plistlib.load(source)
    except (OSError, ValueError, plistlib.InvalidFileException) as error:
        raise CheckError(f"cannot read {info_path}: {error}") from error
    if not isinstance(info, dict):
        raise CheckError(f"{info_path}: Info.plist root is not a dictionary")

    failures = []
    minimum = info.get("LSMinimumSystemVersion")
    if minimum != EXPECTED_MINIMUM:
        found = minimum if minimum is not None else "missing"
        failures.append(f"{name}: LSMinimumSystemVersion is {found}; expected {EXPECTED_MINIMUM}")

    executable = info.get("CFBundleExecutable")
    if (not isinstance(executable, str) or not executable or "/" in executable
            or "\\" in executable or "\0" in executable or executable in (".", "..")
            or Path(executable).name != executable):
        raise CheckError(f"{info_path}: CFBundleExecutable is missing or invalid")
    binary = bundle / "Contents" / "MacOS" / executable
    if binary.is_symlink() or not binary.is_file():
        raise CheckError(f"{name}: executable does not exist: {binary}")

    failures.extend(check_asar(bundle, info))
    versions = build_versions(binary, run)
    for architecture in EXPECTED_ARCHITECTURES:
        slices = [minimum for actual, minimum in versions if actual == architecture]
        if not slices:
            failures.append(f"{name}: missing {architecture}; expected x86_64 and arm64")
        for actual_minimum in slices:
            if actual_minimum != EXPECTED_MINIMUM:
                failures.append(
                    f"{name}: {architecture} minimum is {actual_minimum}; expected {EXPECTED_MINIMUM}"
                )
    return failures


def check_app(path, run=None):
    """Return deployment-contract failures for an app and any bundled extensions."""
    app = Path(path)
    failures = check_bundle(app, run)
    plugins = app / "Contents" / "PlugIns"
    if plugins.is_dir():
        for extension in sorted(plugins.glob("*.appex")):
            failures.extend(check_bundle(extension, run))
    return failures


def check_dmg(path, run=None):
    run_tool(["hdiutil", "verify", str(path)], run, 120)


def main(argv=None):
    argv = argv or sys.argv
    if len(argv) not in (2, 3):
        print(f"usage: {argv[0]} <Persona.app> [Persona.dmg]", file=sys.stderr)
        return 2
    try:
        failures = check_app(argv[1])
        if failures:
            for failure in failures:
                print(f"FAIL {failure}", file=sys.stderr)
            return 1
        print(f"PASS {argv[1]}: macOS 15.0, universal x86_64 + arm64")
        if len(argv) == 3:
            check_dmg(argv[2])
            print(f"PASS {argv[2]}: DMG checksum is valid")
    except CheckError as error:
        print(f"FAIL {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())

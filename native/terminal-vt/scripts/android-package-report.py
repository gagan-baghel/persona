#!/usr/bin/env python3
"""Verify the Android JNI libraries and record their sizes and ELF metadata."""

import argparse
import hashlib
import json
import os
import re
import subprocess
import sys
from pathlib import Path


LIBRARY = "libpersona_terminal_vt.so"
MACHINES = {"arm64-v8a": "AArch64", "x86_64": "Advanced Micro Devices X86-64"}
LOAD_ALIGNMENT = 0x4000


def inspect_elf(readelf, library, abi, report):
    output = subprocess.run(
        [readelf, "--file-header", "--program-headers", "--dynamic-table", "--wide", library],
        check=True,
        env={**os.environ, "LC_ALL": "C"},
        stdout=subprocess.PIPE,
        text=True,
    ).stdout
    report.write_text(output, encoding="utf-8")
    machine = re.search(r"^\s*Machine:\s*(.+)$", output, re.MULTILINE)
    if not machine or machine.group(1) != MACHINES[abi]:
        raise ValueError(f"{library}: expected ELF machine {MACHINES[abi]}")
    if not re.search(r"^\s*Class:\s*ELF64$", output, re.MULTILINE):
        raise ValueError(f"{library}: expected ELF64")
    if not re.search(r"^\s*Type:\s*DYN\b", output, re.MULTILINE):
        raise ValueError(f"{library}: expected an ELF shared library")

    alignments = [
        int(line.split()[-1], 16)
        for line in output.splitlines()
        if line.lstrip().startswith("LOAD ")
    ]
    if not alignments or any(align != LOAD_ALIGNMENT for align in alignments):
        raise ValueError(f"{library}: expected every LOAD alignment to be 0x4000, got {alignments}")
    needed = re.findall(r"\(NEEDED\)\s+Shared library:\s*\[([^\]]+)\]", output)
    if not needed or "libc++_shared.so" in needed:
        raise ValueError(f"{library}: expected dynamic NEEDED entries without libc++_shared.so, got {needed}")
    data = library.read_bytes()
    return {
        "bytes": len(data),
        "sha256": hashlib.sha256(data).hexdigest(),
        "loadAlignments": [hex(align) for align in alignments],
        "needed": needed,
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--readelf", required=True, type=Path)
    parser.add_argument("--native", required=True, type=Path, help="stripped JNI library directory")
    parser.add_argument("--symbols", required=True, type=Path, help="unstripped library directory")
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--ndk", required=True)
    parser.add_argument("--api", required=True, type=int)
    parser.add_argument("abis", nargs="+", choices=MACHINES)
    args = parser.parse_args()

    args.output.mkdir(parents=True, exist_ok=True)
    rows = []
    for abi in args.abis:
        raw = inspect_elf(
            args.readelf, args.symbols / abi / LIBRARY, abi, args.output / f"{abi}-readelf-unstripped.txt"
        )
        stripped = inspect_elf(
            args.readelf, args.native / abi / LIBRARY, abi, args.output / f"{abi}-readelf.txt"
        )
        if raw["loadAlignments"] != stripped["loadAlignments"] or raw["needed"] != stripped["needed"]:
            raise ValueError(f"{abi}: stripping changed the LOAD alignments or NEEDED entries")
        rows.append({"abi": abi, "raw": raw, "stripped": stripped})
        print(
            f"persona-terminal-vt-android: ELF PASS ({abi}, raw {raw['bytes']} B, "
            f"stripped {stripped['bytes']} B; {len(raw['loadAlignments'])} LOAD per file, "
            f"all 0x4000; NEEDED {', '.join(raw['needed'])})"
        )

    report = {"ndk": args.ndk, "api": args.api, "elfLoadAlignmentBytes": LOAD_ALIGNMENT, "abis": rows}
    (args.output / "abi-sizes.json").write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        sys.exit(f"persona-terminal-vt-android: FAIL {error}")

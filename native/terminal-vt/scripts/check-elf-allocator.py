#!/usr/bin/env python3
"""Check that Terminal VT ELF artifacts leave allocation to the system libc."""

import argparse
import os
import re
import subprocess
import sys


ALLOCATORS = {"calloc", "free"}
LIBC_VERSIONS = {"libc.so": r"LIBC", "libc.so.6": r"GLIBC_[0-9.]+"}


def verify(readelf, path, libc=None):
    options = ["--wide", "--symbols"]
    if libc:
        options.append("-d")
    output = subprocess.check_output(
        [readelf, *options, path], env={**os.environ, "LC_ALL": "C"}, text=True,
    )
    if "Symbol table '" not in output:
        raise ValueError(f"{path}: no ELF symbol table found")

    dynamic = False
    imports = set()
    for line in output.splitlines():
        if line.startswith("Symbol table '"):
            dynamic = line.startswith("Symbol table '.dynsym'")
        fields = line.split()
        if len(fields) < 8 or not re.fullmatch(r"[0-9]+:", fields[0]):
            continue
        name, _, version = fields[7].partition("@")
        if name not in ALLOCATORS:
            continue
        if fields[6] != "UND":
            raise ValueError(f"{path}: defines {name} ({fields[4]} {fields[5]})")
        if libc and dynamic and fields[4] == "GLOBAL" and re.fullmatch(LIBC_VERSIONS[libc], version):
            imports.add(name)

    if libc:
        if not re.search(r"\(NEEDED\).*\[" + re.escape(libc) + r"\]", output):
            raise ValueError(f"{path}: missing dynamic dependency on {libc}")
        if imports != ALLOCATORS:
            raise ValueError(f"{path}: missing {libc} imports for {', '.join(sorted(ALLOCATORS - imports))}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--readelf", required=True)
    parser.add_argument("--libc", required=True, choices=LIBC_VERSIONS)
    parser.add_argument("--archive", required=True, action="append")
    parser.add_argument("--library", required=True, action="append")
    args = parser.parse_args()
    for path in args.archive:
        verify(args.readelf, path)
    for path in args.library:
        verify(args.readelf, path, args.libc)
    print(f"terminal-vt: ELF allocator PASS (calloc and free imported from {args.libc})")


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        sys.exit(f"terminal-vt: ELF allocator FAIL: {error}")

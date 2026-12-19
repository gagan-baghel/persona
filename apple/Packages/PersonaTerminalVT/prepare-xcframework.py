#!/usr/bin/env python3
"""Prepare the native archive for Xcode project builds."""

import fcntl
import os
from pathlib import Path
import plistlib
import shutil
import subprocess
import tempfile


PACKAGE = Path(__file__).resolve().parent
NAME = "PersonaTerminalVTC"
DESTINATION = PACKAGE / "build" / f"{NAME}.xcframework"
NATIVE_BUILDER = PACKAGE.parents[2] / "native/terminal-vt/scripts/build-apple.sh"


def prepare():
    if not DESTINATION.is_dir():
        subprocess.run([NATIVE_BUILDER], check=True)

    # Use the native builder's destination lock so a concurrent build cannot replace our input.
    parent = os.open(DESTINATION.parent, os.O_RDONLY)
    try:
        fcntl.flock(parent, fcntl.LOCK_EX)
        with (DESTINATION / "Info.plist").open("rb") as info:
            libraries = plistlib.load(info)["AvailableLibraries"]
        headers = [Path(library["LibraryIdentifier"]) / library["HeadersPath"] for library in libraries]
        if all((DESTINATION / path / NAME / "module.modulemap").is_file() for path in headers):
            return

        # Xcode copies static XCFramework headers into one shared include directory.
        # Keep this Clang module in a unique subdirectory to coexist with PersonaCoreC.
        with tempfile.TemporaryDirectory(prefix=".persona-terminal-vt-", dir=DESTINATION.parent) as tmp:
            stage = Path(tmp)
            output = stage / DESTINATION.name
            shutil.copytree(DESTINATION, output)
            for path in headers:
                include = output / path
                if (include / NAME).is_dir():
                    continue
                (include / NAME).mkdir()
                for file in ("module.modulemap", "persona_terminal_vt.h"):
                    (include / file).rename(include / NAME / file)

            previous = stage / "previous.xcframework"
            DESTINATION.rename(previous)
            try:
                output.rename(DESTINATION)
            except OSError:
                previous.rename(DESTINATION)
                raise
        print(f"Prepared {DESTINATION.name} headers for Xcode")
    finally:
        os.close(parent)


if __name__ == "__main__":
    prepare()

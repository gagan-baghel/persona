#!/usr/bin/env python3
"""Install the Persona RDP viewer with the pinned Apache Guacamole browser library."""

import argparse
import hashlib
import io
import os
import shutil
import subprocess
import tempfile
import zipfile
from pathlib import Path

VERSION = "1.6.0"
ARCHIVE_URL = (
    "https://repo.maven.apache.org/maven2/org/apache/guacamole/"
    f"guacamole-common-js/{VERSION}/guacamole-common-js-{VERSION}.zip"
)
ARCHIVE_SHA256 = "718cde229cfa601c52ddc201afe3f3ed951b8b756957387776d0c460786f0448"
MAX_ARCHIVE_BYTES = 4_000_000
VIEWER_FILES = ("index.html", "messages.js", "viewer.css", "viewer.js")


def install(destination: Path, archive: bytes) -> None:
    if hashlib.sha256(archive).hexdigest() != ARCHIVE_SHA256:
        raise ValueError(f"Guacamole Common JS {VERSION} archive checksum mismatch")
    with zipfile.ZipFile(io.BytesIO(archive)) as release:
        library = release.read("guacamole-common-js/all.min.js")

    deploy = Path(__file__).resolve().parent
    destination.mkdir(mode=0o755, parents=True, exist_ok=True)
    (destination / "vendor").mkdir(mode=0o755, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix=".viewer-", dir=destination) as temporary:
        staged = Path(temporary)
        for name in VIEWER_FILES:
            shutil.copyfile(deploy.parent / "viewer" / name, staged / name)
        shutil.copyfile(deploy / "APACHE-2.0.txt", staged / "LICENSE.txt")
        shutil.copyfile(deploy / "GUACAMOLE-NOTICE.txt", staged / "NOTICE.txt")
        (staged / "guacamole.min.js").write_bytes(library)
        for name in ("LICENSE.txt", "NOTICE.txt", "guacamole.min.js"):
            source = staged / name
            source.chmod(0o644)
            os.replace(source, destination / "vendor" / name)
        for name in VIEWER_FILES:
            source = staged / name
            source.chmod(0o644)
            os.replace(source, destination / name)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("destination", type=Path, help="Nginx viewer directory")
    parser.add_argument("--archive", type=Path, help="Use a local release ZIP without fetching it")
    options = parser.parse_args()
    try:
        if options.archive is not None:
            with options.archive.open("rb") as source:
                archive = source.read(MAX_ARCHIVE_BYTES + 1)
        else:
            command = [
                "curl", "--fail", "--silent", "--show-error", "--location",
                "--proto", "=https", "--proto-redir", "=https", "--max-time", "30",
                "--max-filesize", str(MAX_ARCHIVE_BYTES), ARCHIVE_URL,
            ]
            archive = subprocess.run(command, check=True, stdout=subprocess.PIPE).stdout
        if len(archive) > MAX_ARCHIVE_BYTES:
            raise ValueError("Guacamole release archive is too large")
        install(options.destination, archive)
    except (KeyError, OSError, ValueError, subprocess.CalledProcessError, zipfile.BadZipFile) as error:
        parser.exit(1, f"{error}\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

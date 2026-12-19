#!/usr/bin/env python3
"""Sign darwin command-line release artifacts with a stable Developer ID.

Requires an existing signing certificate in the runner keychain. Never prints
its private key, identity, or any notarization credential. Fixed identifiers
keep macOS privacy grants across updates; hashes are generated afterward.
"""
import argparse
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys
import tempfile
import zipfile

PROGRAMS = ("personad", "persona-node", "persona-link", "persona-hub", "persona-manager")
NAME = re.compile(r"^(personad|persona-node|persona-link|persona-hub|persona-manager)-darwin-(?:amd64|arm64)$")


def run(args, secret=False, timeout=600):
    try:
        result = subprocess.run(args, capture_output=True, text=True, timeout=timeout)
    except subprocess.TimeoutExpired as exc:
        if secret:
            raise RuntimeError("the signing command timed out (its certificate or private-key output is not logged)") from None
        raise RuntimeError(f"{args[0]} timed out after {exc.timeout}s") from None
    if result.returncode:
        detail = result.stdout + result.stderr
        if secret:
            detail = "the signing command failed (its certificate or private-key output is not logged)"
        raise RuntimeError(detail.strip())
    return result.stdout + result.stderr


def sign_one(path, identity, verify=True):
    identity = (identity or "").strip() if isinstance(identity, str) else ""
    if not identity or identity.startswith("-") or any(ord(ch) < 0x20 or ord(ch) == 0x7F for ch in identity):
        raise RuntimeError("signing identity must be a non-empty Developer ID name or SHA-1")
    path = Path(path)
    if path.is_symlink() or not path.is_file():
        raise RuntimeError(f"{path.name}: binary must be a regular non-symlink file")
    identifier = "com.nwverse." + path.name.rsplit("-darwin-", 1)[0]
    signing = ["codesign", "--force", "--sign", identity, "--identifier", identifier,
               "--timestamp", "--options", "runtime"]
    keychain = os.environ.get("PERSONA_SIGNING_KEYCHAIN", "").strip()
    if keychain:
        if keychain.startswith("-") or any(ord(ch) < 0x20 or ord(ch) == 0x7F for ch in keychain):
            raise RuntimeError("invalid PERSONA_SIGNING_KEYCHAIN path")
        signing += ["--keychain", keychain]
    run(signing + [str(path)], secret=True)
    if verify:
        run(["codesign", "--verify", "--strict", str(path)])
        requirement = run(["codesign", "-d", "-r-", str(path)])
        if "designated => identifier " not in requirement or "cdhash" in requirement:
            raise RuntimeError(f"{path.name}: signature is still an ad-hoc cdhash")
        if f'identifier "{identifier}"' not in requirement:
            raise RuntimeError(f"{path.name}: unexpected designated requirement")


NOTARY_STATUS = re.compile(r"^[A-Za-z ]{1,32}$")
NOTARY_ID = re.compile(r"^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$")


def verify_notary_output(output, issuer=""):
    text = (output or "").lstrip()
    if not text.startswith("{"):
        raise RuntimeError("Apple notarization did not return a valid JSON status")
    try:
        payload, _ = json.JSONDecoder().raw_decode(text)
    except json.JSONDecodeError:
        raise RuntimeError("Apple notarization did not return a valid JSON status") from None
    if not isinstance(payload, dict):
        raise RuntimeError("Apple notarization did not return a valid JSON status")
    status = payload.get("status")
    if status == "Accepted":
        return
    safe_status = status if isinstance(status, str) and NOTARY_STATUS.fullmatch(status) else "unknown"
    submission_id = payload.get("id")
    if isinstance(submission_id, str) and NOTARY_ID.fullmatch(submission_id) and submission_id != issuer:
        raise RuntimeError(f"Apple notarization was not accepted (status={safe_status}, id={submission_id})")
    raise RuntimeError(f"Apple notarization was not accepted (status={safe_status})")


def notarize_files(files, key_id, issuer, key_text="", key_path=None):
    if not files:
        raise RuntimeError("no darwin command-line binaries to notarize")
    key_id = (key_id or "").strip()
    issuer = (issuer or "").strip()
    key_text = (key_text or "").strip()
    if not key_id or not issuer or (not key_text and key_path is None):
        raise RuntimeError("notarization requires APPLE_API_KEY_ID, APPLE_API_ISSUER, and APPLE_API_KEY or --api-key-path")
    for label, token in (("APPLE_API_KEY_ID", key_id), ("APPLE_API_ISSUER", issuer)):
        if token.startswith("-") or any(ch.isspace() or ord(ch) < 0x20 or ord(ch) == 0x7F for ch in token):
            raise RuntimeError(f"invalid {label}")
    if not key_text:
        key_path = Path(key_path)
        if str(key_path).startswith("-") or key_path.is_symlink() or not key_path.is_file():
            raise RuntimeError("--api-key-path must be an existing regular non-symlink file")

    with tempfile.TemporaryDirectory() as directory:
        root = Path(directory)
        archive = root / "darwin-cli-notarize.zip"
        with zipfile.ZipFile(archive, "w", compression=zipfile.ZIP_DEFLATED) as zf:
            for item in files:
                zinfo = zipfile.ZipInfo(item.name)
                zinfo.create_system = 3
                zinfo.external_attr = (stat.S_IFREG | 0o755) << 16
                zf.writestr(zinfo, item.read_bytes())

        temp_key = None
        submit_key = key_path
        if key_text:
            temp_key = root / "AuthKey.p8"
            fd = os.open(temp_key, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
            try:
                os.write(fd, (key_text + "\n").encode("utf-8"))
            finally:
                os.close(fd)
            submit_key = temp_key

        try:
            output = run(
                [
                    "xcrun",
                    "notarytool",
                    "submit",
                    str(archive),
                    "--key",
                    str(submit_key),
                    "--key-id",
                    key_id,
                    "--issuer",
                    issuer,
                    "--output-format",
                    "json",
                    "--wait",
                ],
                secret=True,
            )
            verify_notary_output(output, issuer=issuer)
        finally:
            if temp_key is not None and temp_key.exists():
                temp_key.unlink()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    parser.add_argument("--identity", required=True, help="certificate name or SHA-1, supplied via the environment")
    parser.add_argument("--notarize", action="store_true", help="submit signed binaries in a temporary zip to Apple notarytool")
    parser.add_argument("--api-key-path", type=Path, help="optional path to App Store Connect .p8 key when APPLE_API_KEY is unset")
    args = parser.parse_args()
    if not args.directory.is_dir() or args.directory.is_symlink():
        raise RuntimeError("release binary directory must be a real directory")
    files = []
    for path in sorted(args.directory.iterdir()):
        if not NAME.fullmatch(path.name):
            continue
        if path.is_symlink() or not path.is_file():
            raise RuntimeError(f"{path.name}: release binary must be a regular non-symlink file")
        files.append(path)
    if not files:
        raise RuntimeError("no darwin command-line binaries to sign")
    for path in files:
        sign_one(path, args.identity)
    if args.notarize:
        notarize_files(
            files,
            key_id=os.environ.get("APPLE_API_KEY_ID", ""),
            issuer=os.environ.get("APPLE_API_ISSUER", ""),
            key_text=os.environ.get("APPLE_API_KEY", ""),
            key_path=args.api_key_path,
        )
        print(f"Signed, verified, and notarized {len(files)} darwin command-line binaries with fixed identifiers")
    else:
        print(f"Signed and verified {len(files)} darwin command-line binaries with fixed identifiers")


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, ValueError) as error:
        print(f"Darwin release signing failed: {error}", file=sys.stderr)
        raise SystemExit(1)

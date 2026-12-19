#!/usr/bin/env python3
"""Prepare private CI release configuration from protected environment values.

Only an explicitly authorized release job calls this. Ordinary release-PR builds
use public configuration and never receive private key material. Files stay in a
private temporary directory and are not included in release artifacts or logs.
"""
from __future__ import annotations

import argparse
import base64
import errno
import json
import os
from pathlib import Path
import re
import stat
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "release"))
import check_push_relay  # noqa: E402  (the one rule for a release's push relay address)

SHA256 = re.compile(r"[0-9a-f]{64}\Z")
REPOSITORY = re.compile(r"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+\Z")


class ConfigurationError(ValueError):
    pass


def required(name, env):
    value = env.get(name, "")
    if not isinstance(value, str) or not value.strip():
        raise ConfigurationError("protected release environment is missing " + name)
    return value


def validate_repository(value):
    if not isinstance(value, str) or not REPOSITORY.fullmatch(value):
        raise ConfigurationError("release repository must be owner/name")
    owner, name = value.split("/", 1)
    if owner in (".", "..") or name in (".", ".."):
        raise ConfigurationError("release repository must be owner/name")
    return value


def write_private(path, data, mode=0o600):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    if path.is_symlink():
        raise ConfigurationError("private release configuration file must not be a symlink")
    flags = os.O_WRONLY | os.O_CREAT | os.O_TRUNC | getattr(os, "O_NOFOLLOW", 0)
    try:
        fd = os.open(path, flags, mode)
    except OSError as error:
        if error.errno == errno.ELOOP:
            raise ConfigurationError("private release configuration file must not be a symlink") from error
        raise
    try:
        if not stat.S_ISREG(os.fstat(fd).st_mode):
            raise ConfigurationError("private release configuration file must be a regular file")
        os.fchmod(fd, mode)
        stream = os.fdopen(fd, "wb")
        fd = None
    finally:
        if fd is not None:
            os.close(fd)
    with stream:
        stream.write(data)
        stream.flush()


def prepare_android(directory, env):
    certificate = required("PERSONA_ANDROID_CERTIFICATE_SHA256", env).lower()
    if not SHA256.fullmatch(certificate):
        raise ConfigurationError("Android certificate digest is invalid")
    raw = base64.b64decode(required("PERSONA_ANDROID_KEYSTORE_BASE64", env), validate=True)
    if not raw:
        raise ConfigurationError("Android keystore must not be empty")
    repository = validate_repository(required("GITHUB_REPOSITORY", env))
    workspace = env.get("GITHUB_WORKSPACE", "")
    if not workspace or not Path(workspace).is_dir():
        raise ConfigurationError("Android release must use the checked-out fixed-source workspace")
    android_home = (env.get("ANDROID_HOME") or "").strip() or (env.get("ANDROID_SDK_ROOT") or "").strip()
    if not android_home:
        raise ConfigurationError("Android SDK path is missing")
    keystore = directory / "android-release.jks"
    write_private(keystore, raw)
    config = {
        "repository": repository,
        "git_url": "https://github.com/" + repository + ".git",
        "checkout": workspace,
        "branch": "main",
        "application_id": required("PERSONA_ANDROID_APPLICATION_ID", env),
        "certificate_sha256": certificate,
        "state_directory": str(directory / "state"),
        "build_environment": {"ANDROID_HOME": android_home},
        "local_signing": {
            "keystore": str(keystore), "alias": required("PERSONA_ANDROID_KEY_ALIAS", env),
            "password_command": ["/bin/sh", "-c", 'printf %s "$PERSONA_ANDROID_KEYSTORE_PASSWORD"'],
            "key_password_command": ["/bin/sh", "-c", 'printf %s "$PERSONA_ANDROID_KEY_PASSWORD"'],
        },
    }
    path = directory / "android.json"
    write_private(path, (json.dumps(config, indent=2) + "\n").encode())
    return path


def prepare_apple(directory, env):
    api_key = required("PERSONA_APPLE_API_KEY", env).encode()
    bundle_id = required("PERSONA_APP_BUNDLE_ID", env)
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9.-]+", bundle_id):
        raise ConfigurationError("Apple bundle ID is invalid")
    repository = validate_repository(required("GITHUB_REPOSITORY", env))
    # A TestFlight build without the relay stops every hub without its own APNs key from pushing to the phones that
    # install it (#25892). Public in the shipped Info.plist, but kept out of the repository like the other values.
    relay = required("PERSONA_PUSH_RELAY", env).strip().rstrip("/")
    why = check_push_relay.problem(relay)
    if why:
        raise ConfigurationError("protected release environment PERSONA_PUSH_RELAY " + why)
    external = json.loads(required("PERSONA_TESTFLIGHT_EXTERNAL_JSON", env))
    if not isinstance(external, dict):
        raise ConfigurationError("TestFlight external configuration must be a JSON object")
    key = directory / "AuthKey.p8"
    write_private(key, api_key)
    config = {
        "app": {"bundle_id": bundle_id, "team_id": required("PERSONA_APPLE_TEAM_ID", env), "push_relay": relay},
        "app_store": {
            "key_id": required("PERSONA_APPLE_API_KEY_ID", env),
            "issuer_id": required("PERSONA_APPLE_API_ISSUER", env),
            "key_path": str(key), "app_id": required("PERSONA_APPLE_APP_ID", env),
            "testers": [],
            "feedback_email": required("PERSONA_TESTFLIGHT_FEEDBACK_EMAIL", env),
            "external": external,
        },
        "publish": {"update_url": "https://github.com/" + repository + "/releases/latest/download"},
        "xcode": env.get("PERSONA_XCODE_PATH", ""),
    }
    for field, target in (("PERSONA_APP_GROUP", "app_group"), ("PERSONA_WATCH_WIDGET_BUNDLE_ID", "watch_widget_bundle_id"),
                          ("PERSONA_WATCH_APP_GROUP", "watch_app_group")):
        if env.get(field):
            config["app"][target] = env[field]
    path = directory / "config.json"
    write_private(path, (json.dumps(config, indent=2) + "\n").encode())
    return path


def prepare_public(directory, env):
    repository = validate_repository(required("GITHUB_REPOSITORY", env))
    config = {
        "publish": {
            "site_url": "https://github.com/" + repository,
            "update_url": "https://github.com/" + repository + "/releases/latest/download",
        },
    }
    path = directory / "public-config.json"
    write_private(path, (json.dumps(config, indent=2) + "\n").encode())
    return path


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("platform", choices=("android", "apple", "public"))
    parser.add_argument("--directory", type=Path, required=True)
    args = parser.parse_args(argv)
    raw_directory = args.directory.expanduser()
    if raw_directory.is_symlink():
        raise ConfigurationError("private release configuration directory must not be a symlink")
    if raw_directory.exists() and not raw_directory.is_dir():
        raise ConfigurationError("private release configuration directory must be a directory")
    raw_directory.mkdir(parents=True, exist_ok=True, mode=0o700)
    if raw_directory.is_symlink() or not stat.S_ISDIR(raw_directory.lstat().st_mode):
        raise ConfigurationError("private release configuration directory must not be a symlink")
    directory = raw_directory.resolve()
    directory.chmod(0o700)
    if directory.stat().st_mode & 0o077:
        raise ConfigurationError("private release configuration directory must not be accessible by others")
    if args.platform == "android":
        print(prepare_android(directory, os.environ))
    elif args.platform == "apple":
        print(prepare_apple(directory, os.environ))
    elif args.platform == "public":
        print(prepare_public(directory, os.environ))
    else:
        raise ConfigurationError("unknown release configuration platform")


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (ConfigurationError, OSError, ValueError) as error:
        print("Protected release configuration failed: " + str(error), file=sys.stderr)
        sys.exit(1)

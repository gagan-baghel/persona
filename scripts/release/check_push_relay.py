#!/usr/bin/env python3
"""A TestFlight or App Store build must name the push relay (docs/operations/push-relay.md, "App").

A build without one never registers with the relay. Its first registration with a hub then reports no relay, the hub
replaces the phone's push registration with that, and every hub without its own APNs key stops pushing to the phone
(#25892: the hosted release config left app.push_relay out, and the build uploaded and processed like any other).

  python3 scripts/release/check_push_relay.py config            # before the archive: the config's app.push_relay
  python3 scripts/release/check_push_relay.py bundle <App.app>  # after it: the archived Info.plist's PersonaPushRelay

Only release.sh runs it; development, simulator and test builds keep building without a relay. A self-published App
whose hubs all push with their own APNs key (apns.json) can be released without one by setting
PERSONA_RELEASE_WITHOUT_PUSH_RELAY=1. A passing check says so in one line (PASSED), so a hosted release log shows the
archive carries the relay (#26216). No message prints the address or its host: CI reads it from a protected secret.
"""
import os
import plistlib
import sys
from urllib.parse import urlsplit

sys.path.insert(0, os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))))
import persona_config  # noqa: E402

OPT_OUT = "PERSONA_RELEASE_WITHOUT_PUSH_RELAY"
INFO_KEY = "PersonaPushRelay"
PASSED = {"config": "push relay: configured in the release config",
          "bundle": f"push relay: configured, Info.plist {INFO_KEY} matches the release config"}


def problem(value) -> str:
    """Why value is not a relay address a release can ship, or "" when it is. The App registers only with https
    (apple/Persona/App/PushRelay.swift) and the hub ignores a relay with a query (server/internal/hub/push.go)."""
    if not isinstance(value, str) or not value.strip():
        return "is empty"
    if any(ch.isspace() or ord(ch) < 0x20 or ord(ch) == 0x7F for ch in value) or "$(" in value:
        return "is not a plain URL"
    try:
        parts = urlsplit(value)
        _ = parts.port  # a malformed port raises here
    except ValueError:
        return "is not a URL"
    if parts.scheme != "https":
        return "is not an https URL"
    if not parts.hostname:
        return "has no host"
    if parts.username is not None or parts.password is not None:
        return "carries credentials"
    if parts.query or parts.fragment or value.endswith(("?", "#")):
        return "has a query or fragment"
    return ""


def opted_out(env) -> bool:
    return env.get(OPT_OUT, "") == "1"


def check_config(cfg, env) -> list[str]:
    if opted_out(env):
        return []
    why = problem(persona_config.get(cfg, "app.push_relay", ""))
    if not why:
        return []
    return [f"app.push_relay in the release config {why}.",
            "A TestFlight / App Store build without the push relay stops background pushes from every hub without its own"
            " APNs key (docs/operations/push-relay.md). CI: set the persona-release environment's PERSONA_PUSH_RELAY;"
            f" a self-published App whose hubs all have apns.json: {OPT_OUT}=1."]


def check_bundle(app, cfg, env) -> list[str]:
    if opted_out(env):
        return []
    app_path = os.fspath(app).rstrip("/\\") or os.fspath(app)
    app_name = os.path.basename(app_path)
    mac_info = os.path.join(app_path, "Contents", "Info.plist")
    info = mac_info if os.path.isfile(mac_info) else os.path.join(app_path, "Info.plist")
    try:
        with open(info, "rb") as source:
            plist = plistlib.load(source)
    except (OSError, plistlib.InvalidFileException, ValueError) as error:
        return [f"cannot read {info}: {type(error).__name__}"]
    if not isinstance(plist, dict):
        return [f"{info} is not a dictionary"]
    shipped = plist.get(INFO_KEY, "")
    why = problem(shipped)
    if why:
        return [f"{INFO_KEY} in the archived {app_name} {why}: the App would never register with the push"
                " relay (docs/operations/push-relay.md)."]
    configured = persona_config.get(cfg, "app.push_relay", "")
    if isinstance(configured, str) and configured.rstrip("/") != shipped.rstrip("/"):
        return [f"{INFO_KEY} in the archived {app_name} is not the release config's app.push_relay"
                " (written to apple/Config.xcconfig as PERSONA_PUSH_RELAY)."]
    return []


def main(argv=None, env=None) -> int:
    args = sys.argv[1:] if argv is None else argv
    env = os.environ if env is None else env
    if args == ["config"]:
        errors = check_config(persona_config.load(), env)
    elif len(args) == 2 and args[0] == "bundle":
        errors = check_bundle(args[1], persona_config.load(), env)
    else:
        print(__doc__, file=sys.stderr)
        return 2
    if opted_out(env):
        print(f"{OPT_OUT}=1: releasing without the push relay; only hubs with their own APNs key can push to it.",
              file=sys.stderr)
        return 0
    for line in errors:
        print(line, file=sys.stderr)
    if errors:
        return 1
    print(PASSED[args[0]])
    return 0


if __name__ == "__main__":
    sys.exit(main())

#!/usr/bin/env python3
"""Each bundle's entitlements in a release build: sign an unsigned archive with them, check a built one has them.

The app shares keychain items with PersonaNotify (the push key) and files with PersonaWidgets (the Live Activity's
persona, in an App Group; docs/operations/release.md "entitlements"), which only works when every bundle is signed with its
target's keychain groups and App Groups. An archive built unsigned (CODE_SIGNING_ALLOWED=NO, for a cloud-signed export on a Mac without an
Apple Distribution certificate) carries none, and the export signs each bundle with what it finds in it: build 92
shipped the widget extension without any (the island drew the default persona whatever was chosen) and the app with
groups whose bundle id was empty (2026-11-02).

  scripts/release/entitlements.py sign <unsigned .xcarchive>      # ad hoc, inside out, each bundle with its target's file
  scripts/release/entitlements.py check <.ipa | .pkg | .xcarchive | .app>  # every target's groups are in its signature

In an exported .ipa / .pkg the push entitlement (`aps-environment`, on a Mac
`com.apple.developer.aps-environment`) must also say production: the archive says development, and only the App Store
export changes it. `check` also fails when any binary in the app links CallKit (check_no_callkit.py; App Review rejects
that for China, docs/operations/release.md "No CallKit").

Both read the targets from the Xcode project (`xcodebuild -showBuildSettings`, after xcodegen) and expand the build
settings in each entitlements file; `$(AppIdentifierPrefix)` is the team's (the signature's own, when checking). A
setting that is not there stops it rather than turning into nothing.
"""
import json
import os
from pathlib import PurePath
import plistlib
import re
import shutil
import subprocess
import sys
import tempfile
import zipfile

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import check_no_callkit  # noqa: E402

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
PROJECT = os.path.join(ROOT, "apple", "Persona.xcodeproj")
VAR = re.compile(r"\$[({](\w+)[)}]")
APP_GROUPS = "com.apple.security.application-groups"
APS = ("aps-environment", "com.apple.developer.aps-environment")  # iOS, macOS
# Signed in only when the App ID has the capability: without a profile that allows it the export either fails or (a
# cloud-signed export of an unsigned archive) silently drops it, and every push the hub marks time-sensitive then shows
# as active (#1572).
TIME_SENSITIVE = "com.apple.developer.usernotifications.time-sensitive"
# CarPlay voice and HomeKit are also opt-ins whose target entitlements must reach the exported signature (#9526).
CARPLAY_VOICE = "com.apple.developer.carplay-voice-based-conversation"
HOMEKIT = "com.apple.developer.homekit"
# The same for HealthKit background delivery (config.json app.health_background_delivery): without it a workout report
# waits for Persona to open, while Settings says it comes right after the workout (#2526).
HEALTH_BACKGROUND = "com.apple.developer.healthkit.background-delivery"
# The same for Siri (config.json app.siri_calls, docs/operations/release.md "Siri calls"): without it Siri never hands
# "call Persona using Persona" to the app's extension. Asked only of a target whose entitlements have it, so a build
# with the switch off is checked as before.
SIRI = "com.apple.developer.siri"
# The same for Meta glasses (config.json app.meta_wearables.enabled, docs/apple/meta-glasses.md): without the hotspot
# and Wi-Fi information entitlements the glasses' camera cannot stream over Wi-Fi; without Associated Domains an https
# callback_url never brings the Meta AI app back to Persona. Asked only of a target whose entitlements have them.
HOTSPOT = "com.apple.developer.networking.HotspotConfiguration"
WIFI_INFO = "com.apple.developer.networking.wifi-info"
ASSOCIATED_DOMAINS = "com.apple.developer.associated-domains"


def targets():
    """(bundle id, platform) → that target's build settings, Release."""
    out = subprocess.run(["xcodebuild", "-project", PROJECT, "-alltargets", "-configuration", "Release",
                          "-disableAutomaticPackageResolution", "-showBuildSettings", "-json"], capture_output=True, text=True, check=True).stdout
    found = {}
    for t in json.loads(out):
        s = t["buildSettings"]
        if s.get("PRODUCT_BUNDLE_IDENTIFIER"):
            found.setdefault((s["PRODUCT_BUNDLE_IDENTIFIER"], s.get("PLATFORM_NAME", "")), s)
    return found


def expand(text, settings, prefix):
    def one(m):
        name = m.group(1)
        value = prefix if name in ("AppIdentifierPrefix", "TeamIdentifierPrefix") else settings.get(name, "")
        if not value:
            sys.exit("entitlements: $(%s) has no value for %s" % (name, settings.get("TARGET_NAME", "?")))
        return value
    return VAR.sub(one, text)


def wanted(settings, prefix):
    """The target's entitlements, expanded; None when it has none."""
    path = settings.get("CODE_SIGN_ENTITLEMENTS")
    if not path:
        return None
    with open(os.path.join(settings["PROJECT_DIR"], path)) as f:
        return plistlib.loads(expand(f.read(), settings, prefix).encode())


def contents(bundle):
    """Where a bundle keeps its Info.plist and what it contains: Contents/ in a Mac bundle, the bundle itself on iOS."""
    mac = os.path.join(bundle, "Contents")
    return mac if os.path.isdir(mac) else bundle


def bundles(app):
    """The app and every app / extension inside it, innermost first (a bundle is signed after what it contains)."""
    found = []
    for sub in ("PlugIns", "Watch", "Extensions"):
        d = os.path.join(contents(app), sub)
        if os.path.isdir(d):
            for name in sorted(os.listdir(d)):
                if name.endswith((".app", ".appex")):
                    found += bundles(os.path.join(d, name))
    return found + [app]


def identity(bundle):
    with open(os.path.join(contents(bundle), "Info.plist"), "rb") as f:
        info = plistlib.load(f)
    return info, (info.get("CFBundleIdentifier", ""), info.get("DTPlatformName", ""))


def team_prefix(settings):
    team = settings.get("DEVELOPMENT_TEAM", "")
    if not team:
        sys.exit("entitlements: no DEVELOPMENT_TEAM (python3 scripts/persona_config.py xcconfig, then xcodegen)")
    return team + "."


def app_bundle(directory):
    """Find the renamed product or a legacy archive without guessing when both are present."""
    found = [os.path.join(directory, name) for name in ("Persona.app",)
             if os.path.isdir(os.path.join(directory, name))]
    if len(found) != 1:
        sys.exit("entitlements: expected one Persona.app or Persona.app in %s" % directory)
    return found[0]


def sign(archive):
    app = app_bundle(os.path.join(archive, "Products", "Applications"))
    known = targets()
    for b in bundles(app):
        _, key = identity(b)
        settings = known.get(key)
        if settings is None:
            sys.exit("entitlements: no target builds %s (%s)" % key)
        ents = wanted(settings, team_prefix(settings))
        cmd = ["codesign", "-f", "-s", "-"]
        with tempfile.NamedTemporaryFile(suffix=".entitlements") as tmp:
            if ents is not None:
                tmp.write(plistlib.dumps(ents))
                tmp.flush()
                cmd += ["--entitlements", tmp.name]
            subprocess.run(cmd + [b], check=True, capture_output=True)
        print("signed %s%s" % (PurePath(os.path.relpath(b, os.path.dirname(app))).as_posix(),
                                "" if ents is None else " with its entitlements"))


def signed(bundle):
    result = subprocess.run(
        ["codesign", "-d", "--entitlements", "-", "--xml", bundle],
        capture_output=True,
        timeout=120,
    )
    if result.returncode != 0:
        detail = (result.stderr or result.stdout or b"").decode("utf-8", "replace").strip()
        sys.exit("entitlements: codesign failed for %s (%d): %s" % (bundle, result.returncode, detail))
    return plistlib.loads(result.stdout) if result.stdout.strip() else {}


def _safe_extract_ipa(archive, tmp):
    root = os.path.realpath(tmp)
    for member in archive.infolist():
        if ((member.external_attr >> 16) & 0o170000) == 0o120000:
            sys.exit("entitlements: unsafe symlink member in archive: %s" % member.filename)
        parts = os.path.normpath(member.filename).split(os.sep)
        if member.filename.startswith(("/", "\\")) or ".." in parts or "\\" in member.filename:
            sys.exit("entitlements: unsafe archive path: %s" % member.filename)
        dest = os.path.realpath(os.path.join(root, member.filename))
        if dest != root and not dest.startswith(root + os.sep):
            sys.exit("entitlements: unsafe archive path: %s" % member.filename)
        if member.is_dir():
            os.makedirs(dest, exist_ok=True)
            continue
        os.makedirs(os.path.dirname(dest), exist_ok=True)
        with archive.open(member) as src, open(dest, "wb") as dst:
            shutil.copyfileobj(src, dst)


def check(path):
    clean_path = path.rstrip("/") or path
    exported = clean_path.endswith((".ipa", ".pkg"))
    with tempfile.TemporaryDirectory() as tmp:
        if clean_path.endswith(".ipa"):
            with zipfile.ZipFile(clean_path) as z:
                _safe_extract_ipa(z, tmp)
            subprocess.run(["chmod", "-R", "u+rwX", tmp], check=True)  # zipfile drops the modes codesign reads
            app = app_bundle(os.path.join(tmp, "Payload"))
        elif clean_path.endswith(".pkg"):
            subprocess.run(["pkgutil", "--expand-full", clean_path, os.path.join(tmp, "x")], check=True, capture_output=True)
            found = [os.path.join(r, d) for r, ds, _ in os.walk(os.path.join(tmp, "x"))
                     for d in ds if d in ("Persona.app",)]
            if len(found) != 1:
                sys.exit("entitlements: expected one Persona.app or Persona.app in %s" % path)
            app = found[0]
        elif clean_path.endswith(".xcarchive"):
            app = app_bundle(os.path.join(clean_path, "Products", "Applications"))
        else:
            app = clean_path
        known = targets()
        problems = []
        for b in bundles(app):
            info, key = identity(b)
            name = os.path.basename(b)
            settings = known.get(key)
            if settings is None:
                problems.append("%s: no target builds %s" % (name, key[0]))
                continue
            have = signed(b)
            appid = have.get("application-identifier") or have.get("com.apple.application-identifier") or ""
            prefix = appid[:appid.index(".") + 1] if isinstance(appid, str) and "." in appid else team_prefix(settings)
            ents = wanted(settings, prefix) or {}
            groups = have.get("keychain-access-groups", [])
            for g in ents.get("keychain-access-groups", []):
                if g not in groups:
                    problems.append("%s: keychain group %s missing (signed with %s)" % (name, g, groups or "none"))
            app_groups = have.get(APP_GROUPS, [])
            for g in ents.get(APP_GROUPS, []):
                if g not in app_groups:
                    problems.append("%s: App Group %s missing (signed with %s)" % (name, g, app_groups or "none"))
            if ents.get(TIME_SENSITIVE) and not have.get(TIME_SENSITIVE):
                problems.append("%s: %s missing (time-sensitive pushes show as active; rerun asc_signing.py)"
                                % (name, TIME_SENSITIVE))
            if ents.get(CARPLAY_VOICE) and not have.get(CARPLAY_VOICE):
                problems.append("%s: %s missing (CarPlay voice conversations are unavailable; request Apple's approval "
                                "and allow it on the App ID's profile)" % (name, CARPLAY_VOICE))
            if ents.get(HOMEKIT) and not have.get(HOMEKIT):
                problems.append("%s: %s missing (Home tools are unavailable; enable HomeKit on the App ID's profile)"
                                % (name, HOMEKIT))
            if ents.get(HEALTH_BACKGROUND) and not have.get(HEALTH_BACKGROUND):
                problems.append("%s: %s missing (workout reports wait for Persona to open; allow it on the App ID's profile)"
                                % (name, HEALTH_BACKGROUND))
            if ents.get(SIRI) and not have.get(SIRI):
                problems.append("%s: %s missing (Siri can't call Persona; enable SIRIKIT with asc_signing.py --only, "
                                "docs/operations/release.md \"Siri calls\")" % (name, SIRI))
            for k in (HOTSPOT, WIFI_INFO):
                if ents.get(k) and not have.get(k):
                    problems.append("%s: %s missing (the Meta glasses cannot stream; enable it on the App ID with "
                                    "asc_signing.py, docs/apple/meta-glasses.md)" % (name, k))
            for d in ents.get(ASSOCIATED_DOMAINS, []):
                if d not in have.get(ASSOCIATED_DOMAINS, []):
                    problems.append("%s: associated domain %s missing (the Meta AI app cannot call back; "
                                    "docs/apple/meta-glasses.md)" % (name, d))
            for k in (k for k in APS if k in ents):
                if k not in have:
                    problems.append("%s: %s missing (no push)" % (name, k))
                elif exported and have[k] != "production":
                    problems.append("%s: %s is %s, not production" % (name, k, have[k]))
            # The groups the code is told to use (Info.plist: PersonaPushKeychainGroup, PersonaAppGroup) must be ones it has.
            for k, v in sorted(info.items()):
                if k.endswith("KeychainGroup") and v not in groups:
                    problems.append("%s: Info.plist %s = %s is not one of its keychain groups" % (name, k, v))
                if k.endswith("AppGroup") and v not in app_groups:
                    problems.append("%s: Info.plist %s = %s is not one of its App Groups" % (name, k, v))
        # No binary in the app links CallKit, the extensions' and the Watch app's included (#9290).
        try:
            macho, linked = check_no_callkit.scan(app)
        except check_no_callkit.CheckError as error:
            sys.exit("entitlements: CallKit check: %s" % error)
        problems += ["links CallKit (App Review rejects it for China): %s" % line for line in linked]
        for p in problems:
            print(p)
        if problems:
            sys.exit("entitlements: %d problem(s) in %s" % (len(problems), path))
        print("entitlements ok: %d bundles in %s" % (len(bundles(app)), os.path.basename(clean_path)))
        print("no CallKit: %d Mach-O files checked" % macho)


def main():
    if len(sys.argv) != 3 or sys.argv[1] not in ("sign", "check"):
        sys.exit(__doc__)
    (sign if sys.argv[1] == "sign" else check)(sys.argv[2])


if __name__ == "__main__":
    main()

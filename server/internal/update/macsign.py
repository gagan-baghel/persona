"""Keep the signing identity of locally built Mac programs across updates."""
import json
import os
from pathlib import Path
import plistlib
import re
import subprocess
import sys
from xml.parsers.expat import ExpatError


CODESIGN = "/usr/bin/codesign"
SECURITY = "/usr/bin/security"
SHA1_RE = re.compile(r"^[0-9A-Fa-f]{40}$")
IDENTIFIER_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9.-]{0,127}$")
DESIGNATED_RE = re.compile(r"^(?:# )?designated => (.+)$", re.M)
ANCHOR_OR_CERT_RE = re.compile(r"\b(?:anchor|certificate)\b")
CDHASH_RE = re.compile(r"\bcdhash\b")
# What codesign -d says when there is no signature to keep: an unsigned file, or a directory it cannot read as a bundle.
NOTHING_INSTALLED = ("not signed at all", "bundle format unrecognized")


def signing_keychain():
    raw = os.environ.get("PERSONA_SIGNING_KEYCHAIN", "").strip()
    if not raw:
        return None
    if raw.startswith("-") or any(ord(ch) < 0x20 or ord(ch) == 0x7F for ch in raw):
        raise ValueError("invalid PERSONA_SIGNING_KEYCHAIN path")
    path = Path(raw)
    if path.is_symlink() or not path.is_file():
        raise ValueError("PERSONA_SIGNING_KEYCHAIN must point to an existing regular non-symlink file")
    return str(path.resolve())


def parse_designated(info):
    match = DESIGNATED_RE.search(info)
    return match[1].strip() if match else ""


def is_certificate_requirement(requirement, info="", identifier=None):
    if not requirement or "Signature=adhoc" in info or CDHASH_RE.search(requirement):
        return False
    if not ANCHOR_OR_CERT_RE.search(requirement):
        return False
    if identifier and f'identifier "{identifier}"' not in requirement:
        return False
    return True


def validate_identity(identity):
    if not isinstance(identity, str):
        raise ValueError("a certificate is required to retain macOS privacy permissions")
    value = identity.strip()
    if (not value or value.startswith("-") or len(value) > 256 or '"' in value or "\\" in value
            or any(ord(ch) < 0x20 or ord(ch) == 0x7F for ch in value)):
        raise ValueError("a certificate is required to retain macOS privacy permissions")
    return value.upper() if SHA1_RE.fullmatch(value) else value


def validate_identifier(identifier):
    if not isinstance(identifier, str) or not IDENTIFIER_RE.fullmatch(identifier.strip()):
        raise ValueError(f"invalid code-signing identifier: {identifier!r}")
    return identifier.strip()


def incomplete_bundle(path):
    """A directory without the Info.plist and main executable a bundle's signature is read from, such as a leftover
    Contents/Helpers from an interrupted install."""
    if not path.is_dir():
        return False
    try:
        info = plistlib.loads((path / "Contents/Info.plist").read_bytes())
    except (OSError, ValueError, ExpatError):  # missing or not a property list: codesign cannot read it either
        return True
    executable = info.get("CFBundleExecutable") if isinstance(info, dict) else None
    return not isinstance(executable, str) or not (path / "Contents/MacOS" / executable).is_file()


def installed_signature(path):
    """The installed program's identifier and certificate requirement; ("", "") when there is nothing to keep: no
    program, an incomplete bundle, or no certificate signature."""
    if not path or not path.exists() or incomplete_bundle(path):
        return "", ""
    display = subprocess.run([CODESIGN, "-d", "-r-", "--verbose=2", str(path)],
                             capture_output=True, text=True, timeout=30)
    info = display.stderr + "\n" + display.stdout
    if display.returncode:
        if any(reason in info for reason in NOTHING_INSTALLED):
            return "", ""
        display.check_returncode()
    prior = parse_designated(info)
    if not is_certificate_requirement(prior, info):
        return "", ""
    identifier = re.search(r"^Identifier=(.+)$", info, re.M)
    return identifier[1].strip() if identifier else "", prior


def _list_identities(keychain=None, valid_only=True):
    cmd = [SECURITY, "find-identity"]
    if valid_only:
        cmd.append("-v")
    cmd += ["-p", "codesigning"]
    if keychain:
        cmd.append(keychain)
    listed = subprocess.check_output(cmd, text=True, timeout=15)
    return re.findall(r'^\s*\d+\) ([0-9A-Fa-f]{40}) "', listed, re.M)


def _match_installed_identity(installed, candidates):
    for candidate in candidates:
        match = subprocess.run([CODESIGN, "--verify", "-R", '=certificate leaf = H"' + candidate + '"',
                                str(installed)], capture_output=True, timeout=30)
        if match.returncode == 0:
            return candidate
    return None


def local_identity(installed, config, requirement, *, fallback_installed=None, keychain=None):
    identity = os.environ.get("PERSONA_LINK_SIGNING_IDENTITY") or config.get("identity")
    if identity == "-":
        fb_req = ""
        if not requirement and fallback_installed and fallback_installed != installed:
            _, fb_req = installed_signature(fallback_installed)
        if not requirement and not fb_req:
            return None
    if identity is not None and identity != "":
        return validate_identity(identity)
    identities = _list_identities(keychain=keychain, valid_only=True)
    if requirement:
        matched = _match_installed_identity(installed, identities)
        if not matched and keychain:
            all_ids = [cid for cid in _list_identities(keychain=keychain, valid_only=False) if cid not in identities]
            matched = _match_installed_identity(installed, all_ids)
        if matched:
            return matched
        raise ValueError("the installed Mac signing identity is unavailable; the current build was kept")
    if fallback_installed and fallback_installed != installed:
        _, fb_req = installed_signature(fallback_installed)
        if fb_req:
            matched = _match_installed_identity(fallback_installed, identities)
            if not matched and keychain:
                all_ids = [cid for cid in _list_identities(keychain=keychain, valid_only=False)
                           if cid not in identities]
                matched = _match_installed_identity(fallback_installed, all_ids)
            if matched:
                return matched
            raise ValueError("the installed Hub Mac signing identity is unavailable; the current build was kept")
    return identities[0] if len(identities) == 1 else None


def settings(runtime):
    setting = runtime / "node-signing.json"
    if not setting.exists():
        return {}
    data = json.loads(setting.read_text())
    if not isinstance(data, dict):
        raise ValueError(f"{setting}: expected a JSON object")
    return data


def target_constraint(identifier, identity, requirement):
    if requirement:
        return requirement
    if SHA1_RE.fullmatch(identity):
        return f'identifier "{identifier}" and certificate leaf = H"{identity.lower()}"'
    return f'identifier "{identifier}" and certificate leaf[subject.CN] = "{identity}"'


def _satisfies_certificate(binary, identifier, constraint):
    display = subprocess.run([CODESIGN, "-d", "-r-", "--verbose=2", str(binary)],
                             capture_output=True, text=True, timeout=30)
    if display.returncode != 0:
        return False
    info = display.stderr + "\n" + display.stdout
    dr = parse_designated(info)
    if not is_certificate_requirement(dr, info, identifier=identifier):
        return False
    verify = subprocess.run([CODESIGN, "--verify", "--strict", "-R", "=" + constraint, str(binary)],
                            capture_output=True, text=True, timeout=30)
    return verify.returncode == 0


def _explain_codesign_failure(program, proc):
    detail = " ".join((proc.stderr or proc.stdout or "").split())
    if "errSecInternalComponent" in detail or "User interaction is not allowed" in detail:
        return (f"codesign failed for {program}: {detail} "
                "(SSH sessions cannot access login.keychain-db; run from the macOS login session "
                "or set PERSONA_SIGNING_KEYCHAIN to an unlocked signing keychain)")
    return f"codesign failed for {program}: {detail or f'exit status {proc.returncode}'}"


def sign_binary(binary, installed, runtime, program, *, fallback_installed=None, skip_if_signed=False):
    keychain = signing_keychain()
    identifier, requirement = installed_signature(installed)
    config = settings(runtime)
    identity = local_identity(installed, config, requirement,
                              fallback_installed=fallback_installed, keychain=keychain)
    if not identity:
        return
    if not identifier:
        node_id = config.get("identifier") if program in ("personad", "persona-node") else None
        identifier = validate_identifier(node_id) if node_id else "com.nwverse." + program
    constraint = target_constraint(identifier, identity, requirement)
    if skip_if_signed and _satisfies_certificate(binary, identifier, constraint):
        return
    cmd = [CODESIGN, "--force", "--sign", identity]
    if keychain:
        cmd += ["--keychain", keychain]
    cmd += ["--identifier", identifier, "--timestamp=none", str(binary)]
    signed = subprocess.run(cmd, capture_output=True, text=True, timeout=30)
    if signed.returncode != 0:
        raise RuntimeError(_explain_codesign_failure(program, signed))
    if not requirement:
        display = subprocess.run([CODESIGN, "-d", "-r-", "--verbose=2", str(binary)],
                                 capture_output=True, text=True, timeout=30)
        info = display.stderr + "\n" + display.stdout
        if display.returncode != 0:
            raise RuntimeError(_explain_codesign_failure(program, display))
        dr = parse_designated(info)
        if not is_certificate_requirement(dr, info, identifier=identifier):
            raise ValueError(f"{program}: signature did not produce a certificate-backed designated requirement")
    verify = [CODESIGN, "--verify", "--strict", "-R", "=" + constraint, str(binary)]
    verified = subprocess.run(verify, capture_output=True, text=True, timeout=30)
    if verified.returncode != 0:
        raise RuntimeError(_explain_codesign_failure(program, verified))


def _parse_binary_args(argv):
    if len(argv) < 6:
        return None
    positional = argv[2:6]
    rest = argv[6:]
    fallback = None
    skip_if_signed = False
    i = 0
    while i < len(rest):
        if rest[i] == "--if-needed":
            skip_if_signed = True
            i += 1
        elif rest[i] == "--fallback" and i + 1 < len(rest):
            fallback = Path(rest[i + 1])
            i += 2
        else:
            return None
    return (*map(Path, positional[:3]), positional[3], fallback, skip_if_signed)


if __name__ == "__main__":
    try:
        if len(sys.argv) == 4 and sys.argv[1] == "identity":
            installed, runtime = map(Path, sys.argv[2:])
            kc = signing_keychain()
            print(local_identity(installed, settings(runtime), installed_signature(installed)[1], keychain=kc) or "-")
        elif len(sys.argv) >= 6 and sys.argv[1] == "binary":
            parsed = _parse_binary_args(sys.argv)
            if parsed is None:
                sys.exit("expected binary STAGED INSTALLED RUNTIME PROGRAM [--fallback HUB] [--if-needed]")
            binary, installed, runtime, program, fallback, skip_if_signed = parsed
            sign_binary(binary, installed, runtime, program,
                        fallback_installed=fallback, skip_if_signed=skip_if_signed)
        else:
            sys.exit("expected identity INSTALLED RUNTIME or binary STAGED INSTALLED RUNTIME PROGRAM")
    except (OSError, RuntimeError, ValueError, subprocess.SubprocessError) as exc:
        sys.exit(f"macsign: {exc}")

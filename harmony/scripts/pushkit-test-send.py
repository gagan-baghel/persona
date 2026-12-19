#!/usr/bin/env python3
"""Send or dry-run an AGC Push Kit v3 test message for Persona HarmonyOS.

All credentials and target tokens come strictly from external environment variables
or CLI flags; zero secrets are stored in the repository and --dry-run never leaks
raw tokens or client secrets and makes zero network requests.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import sys
import urllib.error
import urllib.parse
import urllib.request
from typing import Any, Dict, List, Mapping, Optional, Sequence

DEFAULT_OAUTH_URL = "https://oauth-login.cloud.huawei.com/oauth2/v3/token"
DEFAULT_PUSH_BASE_URL = "https://push-api.cloud.huawei.com"
VALID_CHANNELS = ("IM", "VoIP", "BACKGROUND", "DEFAULT")
CHANNEL_PUSH_TYPE: Dict[str, int] = {
    "DEFAULT": 0,
    "BACKGROUND": 1,
    "IM": 2,
    "VoIP": 10,
}
PROJECT_ID_RE = re.compile(r"^[A-Za-z0-9._-]{1,128}$")


def mask_token(value: str) -> str:
    trimmed = value.strip()
    if not trimmed:
        return ""
    if len(trimmed) <= 10:
        return "***"
    return f"{trimmed[:6]}...{trimmed[-4:]}"


def resolve_config(
    args: argparse.Namespace,
    env: Mapping[str, str],
) -> Dict[str, str]:
    values = {
        "AGC_CLIENT_ID": (args.client_id if args.client_id is not None else env.get("AGC_CLIENT_ID", "")).strip(),
        "AGC_CLIENT_SECRET": (
            args.client_secret if args.client_secret is not None else env.get("AGC_CLIENT_SECRET", "")
        ).strip(),
        "AGC_PROJECT_ID": (args.project_id if args.project_id is not None else env.get("AGC_PROJECT_ID", "")).strip(),
        "PUSHKIT_DEVICE_TOKEN": (
            args.token if args.token is not None else env.get("PUSHKIT_DEVICE_TOKEN", "")
        ).strip(),
    }
    missing = [key for key, val in values.items() if not val]
    if missing:
        raise ValueError(f"Missing required PushKit configuration: {', '.join(missing)}")
    if not PROJECT_ID_RE.fullmatch(values["AGC_PROJECT_ID"]):
        raise ValueError("Invalid AGC_PROJECT_ID format")
    oauth_url = (args.oauth_url or env.get("AGC_OAUTH_URL") or DEFAULT_OAUTH_URL).strip()
    push_base_url = (args.push_base_url or env.get("AGC_PUSH_BASE_URL") or DEFAULT_PUSH_BASE_URL).strip()
    for name, url in (("AGC_OAUTH_URL", oauth_url), ("AGC_PUSH_BASE_URL", push_base_url)):
        parsed = urllib.parse.urlsplit(url)
        if parsed.scheme != "https" or not parsed.netloc or parsed.username is not None or parsed.password is not None:
            raise ValueError(f"{name} must be an https URL without embedded credentials")
    values["AGC_OAUTH_URL"] = oauth_url
    values["AGC_PUSH_BASE_URL"] = push_base_url.rstrip("/")
    return values


def build_extra_data(args: argparse.Namespace) -> Dict[str, str]:
    payload: Dict[str, str] = {
        "channel": args.channel,
        "type": "pushkit_test",
        "title": args.title,
        "body": args.body,
    }
    for field in ("profile", "manager", "machine", "session"):
        val = getattr(args, field, "") or ""
        if val.strip():
            payload[field] = val.strip()
    return payload


def build_oauth_request(config: Mapping[str, str], mask_sensitive: bool) -> Dict[str, Any]:
    return {
        "method": "POST",
        "url": config["AGC_OAUTH_URL"],
        "headers": {
            "Content-Type": "application/x-www-form-urlencoded",
        },
        "body": {
            "grant_type": "client_credentials",
            "client_id": mask_token(config["AGC_CLIENT_ID"]) if mask_sensitive else config["AGC_CLIENT_ID"],
            "client_secret": "***" if mask_sensitive else config["AGC_CLIENT_SECRET"],
        },
    }


def build_push_request(
    config: Mapping[str, str],
    args: argparse.Namespace,
    mask_sensitive: bool,
    access_token: str = "***",
) -> Dict[str, Any]:
    extra_data = build_extra_data(args)
    payload_section: Dict[str, Any] = {
        "extraData": json.dumps(extra_data, separators=(",", ":"), ensure_ascii=True),
    }
    if args.channel == "DEFAULT":
        click_params = {
            k: extra_data[k]
            for k in ("profile", "manager", "machine", "session")
            if k in extra_data
        }
        payload_section["notification"] = {
            "category": "IM",
            "title": args.title,
            "body": args.body,
            "clickAction": {
                "actionType": 0,
                "data": click_params,
            },
        }
    token_value = mask_token(config["PUSHKIT_DEVICE_TOKEN"]) if mask_sensitive else config["PUSHKIT_DEVICE_TOKEN"]
    auth_value = "Bearer ***" if mask_sensitive else f"Bearer {access_token}"
    return {
        "method": "POST",
        "url": f"{config['AGC_PUSH_BASE_URL']}/v3/{config['AGC_PROJECT_ID']}/messages:send",
        "headers": {
            "Content-Type": "application/json; charset=UTF-8",
            "Authorization": auth_value,
            "push-type": str(CHANNEL_PUSH_TYPE[args.channel]),
        },
        "body": {
            "payload": payload_section,
            "target": {
                "token": [token_value],
            },
            "pushOptions": {
                "testMessage": True,
            },
        },
    }


def build_dry_run_output(config: Mapping[str, str], args: argparse.Namespace) -> Dict[str, Any]:
    return {
        "dry_run": True,
        "channel": args.channel,
        "push_type": CHANNEL_PUSH_TYPE[args.channel],
        "masked_token": mask_token(config["PUSHKIT_DEVICE_TOKEN"]),
        "oauth_request": build_oauth_request(config, mask_sensitive=True),
        "push_request": build_push_request(config, args, mask_sensitive=True),
    }


def send_live(config: Mapping[str, str], args: argparse.Namespace) -> Dict[str, Any]:
    oauth_req = build_oauth_request(config, mask_sensitive=False)
    form_bytes = urllib.parse.urlencode(oauth_req["body"]).encode("utf-8")
    req1 = urllib.request.Request(
        oauth_req["url"],
        data=form_bytes,
        headers=oauth_req["headers"],
        method="POST",
    )
    with urllib.request.urlopen(req1, timeout=15) as resp:
        oauth_resp = json.loads(resp.read().decode("utf-8"))
    access_token = str(oauth_resp.get("access_token", "")).strip()
    if not access_token:
        raise RuntimeError("AGC OAuth response did not include access_token")

    push_req = build_push_request(config, args, mask_sensitive=False, access_token=access_token)
    body_bytes = json.dumps(push_req["body"], separators=(",", ":"), ensure_ascii=True).encode("utf-8")
    req2 = urllib.request.Request(
        push_req["url"],
        data=body_bytes,
        headers=push_req["headers"],
        method="POST",
    )
    with urllib.request.urlopen(req2, timeout=15) as resp:
        push_resp = json.loads(resp.read().decode("utf-8"))
    return {
        "dry_run": False,
        "channel": args.channel,
        "masked_token": mask_token(config["PUSHKIT_DEVICE_TOKEN"]),
        "response": push_resp,
    }


def parse_args(argv: Optional[Sequence[str]] = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Send or dry-run an AGC Push Kit v3 test message using external env credentials."
    )
    parser.add_argument("--channel", choices=VALID_CHANNELS, default="DEFAULT", help="PushKit channel")
    parser.add_argument("--title", default="Persona PushKit Test", help="Notification/message title")
    parser.add_argument("--body", default="Test notification from Persona diagnostics", help="Notification/message body")
    parser.add_argument("--profile", default="", help="Optional Hub profile id")
    parser.add_argument("--manager", default="", help="Optional manager id")
    parser.add_argument("--machine", default="", help="Optional machine id")
    parser.add_argument("--session", default="", help="Optional session id")
    parser.add_argument("--token", default=None, help="Override PUSHKIT_DEVICE_TOKEN env var")
    parser.add_argument("--client-id", default=None, help="Override AGC_CLIENT_ID env var")
    parser.add_argument("--client-secret", default=None, help="Override AGC_CLIENT_SECRET env var")
    parser.add_argument("--project-id", default=None, help="Override AGC_PROJECT_ID env var")
    parser.add_argument("--oauth-url", default=None, help="Override AGC_OAUTH_URL env var")
    parser.add_argument("--push-base-url", default=None, help="Override AGC_PUSH_BASE_URL env var")
    parser.add_argument("--dry-run", action="store_true", help="Validate env and print masked request JSON without sending")
    return parser.parse_args(argv)


def main(argv: Optional[Sequence[str]] = None, env: Optional[Mapping[str, str]] = None) -> int:
    args = parse_args(argv)
    effective_env = os.environ if env is None else env
    try:
        config = resolve_config(args, effective_env)
    except ValueError as err:
        print(f"error: {err}", file=sys.stderr)
        return 2

    if args.dry_run:
        report = build_dry_run_output(config, args)
        print(json.dumps(report, indent=2, ensure_ascii=True))
        return 0

    try:
        result = send_live(config, args)
    except (urllib.error.URLError, RuntimeError, ValueError, json.JSONDecodeError) as err:
        print(f"error: PushKit send failed: {err}", file=sys.stderr)
        return 1
    print(json.dumps(result, indent=2, ensure_ascii=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

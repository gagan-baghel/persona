"""Shared Playwright and mock-hub helpers for web E2E scripts under scripts/test/."""
import argparse
import json
import os
import sys
import time
import urllib.request

TODO_SIZES = {"wide": {"width": 1280, "height": 860}, "narrow": {"width": 390, "height": 844}}


def ok(msg):
    """Print one passing E2E check line immediately."""
    print("ok  " + msg, flush=True)


def hub_json(base, path):
    """GET a JSON endpoint on the fake hub without auth."""
    with urllib.request.urlopen(base + path) as response:
        return json.load(response)


def call(hub, token, method, path, body=None):
    """Send an authenticated JSON request to the fake hub and decode its response."""
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(
        hub + path,
        data=data,
        method=method,
        headers={"Authorization": f"Bearer {token}", "Content-Type": "application/json"},
    )
    with urllib.request.urlopen(req, timeout=10) as response:
        return json.load(response)


def until(check, what, seconds=10, interval=0.2):
    """Poll `check()` until truthy or raise AssertionError after `seconds`."""
    deadline = time.time() + seconds
    while time.time() < deadline:
        got = check()
        if got:
            return got
        time.sleep(interval)
    raise AssertionError("timed out: " + what)


def fresh(browser, token, viewport, scheme="light", timeout_ms=10000):
    """Open a fresh zh-CN Playwright context with token and theme initialized before navigation."""
    ctx = browser.new_context(viewport=viewport, color_scheme=scheme, device_scale_factor=2, locale="zh-CN")
    ctx.add_init_script(
        f"localStorage.setItem('persona.token', {token!r}); localStorage.setItem('persona.theme', {scheme!r})"
    )
    page = ctx.new_page()
    page.set_default_timeout(timeout_ms)
    return ctx, page


def parse_args(with_channel=False):
    """Parse standard base URL, --hub, --token, --shots, and optional --channel CLI options."""
    parser = argparse.ArgumentParser()
    parser.add_argument("base")
    parser.add_argument("--hub", required=True)
    parser.add_argument("--token", default="mock")
    parser.add_argument("--shots")
    if with_channel:
        parser.add_argument("--channel", default="")
    args = parser.parse_args()
    if args.shots:
        os.makedirs(args.shots, exist_ok=True)
    return args


def run_todo_suite(run_fn, sizes=None):
    """Run a to-do Playwright check across viewport sizes and light/dark themes."""
    from playwright.sync_api import sync_playwright

    args = parse_args(with_channel=True)
    target_sizes = TODO_SIZES if sizes is None else sizes
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(channel=args.channel or None)
        try:
            for size in target_sizes:
                for theme in ("light", "dark"):
                    run_fn(browser, args.base, args.hub, args.token, size, theme, args.shots)
        except Exception as exc:  # noqa: BLE001 — print a single summary line and exit non-zero
            print(f"FAIL {exc}", flush=True)
            sys.exit(1)
        finally:
            browser.close()
    print("PASS", flush=True)
